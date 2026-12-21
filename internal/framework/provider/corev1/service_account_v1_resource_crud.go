// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	clientset "k8s.io/client-go/kubernetes"
)

const serviceAccountCreateTimeout = 30 * time.Second

func (r *ServiceAccountV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	plan, diags := serviceAccountReadModel(ctx, req.Plan, r.defaultAccount)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid service account metadata", "Exactly one metadata block is required.")
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, serviceAccountCreateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// As in SDKv2, the timeout bounds the whole Create: every API call and wait
	// shares one deadline.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}
	metadata, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	secretNames, diags := serviceAccountReferenceNames(ctx, plan.Secret)
	resp.Diagnostics.Append(diags...)
	imageNames, diags := serviceAccountReferenceNames(ctx, plan.ImagePullSecret)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	automount := plan.AutomountServiceAccountToken.ValueBool()
	config := corev1.ServiceAccount{
		ObjectMeta: metadata, AutomountServiceAccountToken: &automount,
		Secrets:          serviceAccountSecrets(secretNames, "", nil),
		ImagePullSecrets: serviceAccountImageSecrets(imageNames),
	}
	var out *corev1.ServiceAccount
	if r.defaultAccount {
		if metadata.Name != "default" {
			resp.Diagnostics.AddError("Invalid default service account", "The default service account must be named \"default\".")
			return
		}
		err = retry.RetryContext(ctx, timeout, func() *retry.RetryError {
			out, err = conn.CoreV1().ServiceAccounts(metadata.Namespace).Get(ctx, metadata.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return retry.RetryableError(err)
			}
			if err != nil {
				return retry.NonRetryableError(err)
			}
			return nil
		})
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error waiting for default service account", "wait for", serviceAccountRef(metadata), err)
			return
		}
		// SDKv2 looks for the controller token relative to an empty secrets list
		// during adoption, not relative to the user's desired list.
		secret, err := serviceAccountWaitForDefaultSecret(ctx, conn, metadata.Name, corev1.ServiceAccount{ObjectMeta: metadata}, timeout)
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error discovering default service account token", "discover the default token of", serviceAccountRef(metadata), err)
			return
		}
		plan.DefaultSecretName = types.StringValue(secret)
		// Token discovery can wait for a controller write. Read the latest object
		// so the adoption patch is computed against current references and metadata.
		out, err = conn.CoreV1().ServiceAccounts(metadata.Namespace).Get(ctx, metadata.Name, metav1.GetOptions{})
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error reading default service account before adoption", "read", serviceAccountRef(metadata), err)
			return
		}
		ops, d := serviceAccountAdoptionPatch(ctx, plan, out)
		resp.Diagnostics.Append(d...)
		if resp.Diagnostics.HasError() {
			return
		}
		payload, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("Error encoding service account patch", err.Error())
			return
		}
		out, err = conn.CoreV1().ServiceAccounts(metadata.Namespace).Patch(ctx, metadata.Name, k8stypes.JSONPatchType, payload, metav1.PatchOptions{})
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error adopting default service account", "adopt", serviceAccountRef(metadata), err)
			return
		}
	} else {
		out, err = conn.CoreV1().ServiceAccounts(metadata.Namespace).Create(ctx, &config, metav1.CreateOptions{})
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error creating service account", "create", serviceAccountRef(metadata), err)
			return
		}
		// A failed discovery remains distinguishable from a successful >=1.24
		// empty result, allowing Read to retry discovery after partial creation.
		plan.DefaultSecretName = types.StringNull()
	}

	serviceAccountSetComputed(&plan, out)
	// Persist the remote identity before discovery can fail or time out.
	resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.State, plan, r.defaultAccount)...)
	if resp.Identity != nil {
		resp.Diagnostics.Append(resp.Identity.Set(ctx, serviceAccountIdentity(out.ObjectMeta))...)
	}
	if resp.Diagnostics.HasError() || r.defaultAccount {
		return
	}
	secret, err := serviceAccountWaitForDefaultSecret(ctx, conn, out.Name, config, timeout)
	if err != nil {
		resp.Diagnostics.AddError("Error discovering default service account token", fmt.Sprintf("Service account %q was created, but its default token could not be discovered: %s", plan.ID.ValueString(), err))
		return
	}
	plan.DefaultSecretName = types.StringValue(secret)
	resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.State, plan, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Token generation may have changed resource_version after the POST. A failed GET
	// returns an empty object, so the error names the account from the create response.
	latest, err := conn.CoreV1().ServiceAccounts(out.Namespace).Get(ctx, out.Name, metav1.GetOptions{})
	if err != nil {
		serviceAccountAPIError(&resp.Diagnostics, "Error reading service account after creation", "read", serviceAccountRef(out.ObjectMeta), err)
		return
	}
	serviceAccountSetComputed(&plan, latest)
	resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.State, plan, false)...)
}

func (r *ServiceAccountV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	state, diags := serviceAccountReadModel(ctx, req.State, r.defaultAccount)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := serviceAccountIDParts(state.ID.ValueString(), false)
	if err != nil {
		resp.Diagnostics.AddError("Invalid service account identifier", err.Error())
		return
	}
	// Pre-identity SDK state needs identity even when this first refresh finds
	// the object missing: Framework validates identity after RemoveResource.
	if resp.Identity != nil && resp.Identity.Raw.IsFullyNull() {
		resp.Diagnostics.Append(resp.Identity.Set(ctx, serviceAccountIdentity(metav1.ObjectMeta{Namespace: namespace, Name: name}))...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}
	out, err := conn.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		serviceAccountAPIError(&resp.Diagnostics, "Error reading service account", "read", namespace+"/"+name, err)
		return
	}
	filters := r.SDKv2Meta().(kubernetes.MetadataFilters)
	// A recorded legacy token remains the excluded/default reference even after
	// the cluster upgrades past 1.24. Only undiscovered state needs discovery.
	if state.DefaultSecretName.IsNull() || state.DefaultSecretName.IsUnknown() {
		secret, d := serviceAccountDiscoverDefaultSecret(ctx, conn, out)
		resp.Diagnostics.Append(d...)
		if resp.Diagnostics.HasError() {
			return
		}
		state.DefaultSecretName = types.StringValue(secret)
	}
	resp.Diagnostics.Append(serviceAccountFlatten(ctx, &state, out, filters)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.State, state, r.defaultAccount)...)
	if resp.Identity != nil {
		resp.Diagnostics.Append(resp.Identity.Set(ctx, serviceAccountIdentity(out.ObjectMeta))...)
	}
}

func (r *ServiceAccountV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	plan, diags := serviceAccountReadModel(ctx, req.Plan, r.defaultAccount)
	resp.Diagnostics.Append(diags...)
	state, diags := serviceAccountReadModel(ctx, req.State, r.defaultAccount)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid service account metadata", "Exactly one metadata block is required in plan and state.")
		return
	}
	namespace, name, err := serviceAccountIDParts(state.ID.ValueString(), false)
	if err != nil {
		resp.Diagnostics.AddError("Invalid service account identifier", err.Error())
		return
	}
	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}
	out, err := conn.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		serviceAccountAPIError(&resp.Diagnostics, "Error reading service account during update", "read", namespace+"/"+name, err)
		return
	}
	plan.DefaultSecretName = state.DefaultSecretName
	ops, diags := serviceAccountPatch(ctx, state, plan, out)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(ops) != 0 {
		payload, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("Error encoding service account patch", err.Error())
			return
		}
		out, err = conn.CoreV1().ServiceAccounts(namespace).Patch(ctx, name, k8stypes.JSONPatchType, payload, metav1.PatchOptions{})
		if err != nil {
			serviceAccountAPIError(&resp.Diagnostics, "Error updating service account", "update", namespace+"/"+name, err)
			return
		}
	}
	serviceAccountSetComputed(&plan, out)
	resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.State, plan, r.defaultAccount)...)
	if resp.Identity != nil {
		resp.Diagnostics.Append(resp.Identity.Set(ctx, serviceAccountIdentity(out.ObjectMeta))...)
	}
}

func (r *ServiceAccountV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	state, diags := serviceAccountReadModel(ctx, req.State, r.defaultAccount)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := serviceAccountIDParts(state.ID.ValueString(), false)
	if err != nil {
		resp.Diagnostics.AddError("Invalid service account identifier", err.Error())
		return
	}
	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}
	err = conn.CoreV1().ServiceAccounts(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		serviceAccountAPIError(&resp.Diagnostics, "Error deleting service account", "delete", namespace+"/"+name, err)
	}
}

// serviceAccountAPIError names the object because transport errors, unlike most
// Kubernetes API errors, do not.
func serviceAccountAPIError(diags *diag.Diagnostics, summary, verb, ref string, err error) {
	diags.AddError(summary, fmt.Sprintf("Failed to %s ServiceAccount %q: %s", verb, ref, err.Error()))
}

// serviceAccountRef returns namespace/name. Before creation, a generated name is
// known only by its prefix.
func serviceAccountRef(meta metav1.ObjectMeta) string {
	if meta.Name == "" && meta.GenerateName != "" {
		return meta.Namespace + "/" + meta.GenerateName + "<generated>"
	}
	return meta.Namespace + "/" + meta.Name
}

func serviceAccountAdoptionPatch(ctx context.Context, plan ServiceAccountV1Model, current *corev1.ServiceAccount) (kubernetes.PatchOperations, diag.Diagnostics) {
	// Adoption has no managed prior values. As in SDKv2, a configured label or
	// annotation map replaces the live map, and omitted collections are left alone.
	empty := ServiceAccountV1Model{
		Metadata: []common.NamespacedMetadataModel{{MetadataModel: common.MetadataModel{MetadataBase: common.MetadataBase{
			Annotations: types.MapNull(types.StringType),
			Labels:      types.MapNull(types.StringType),
		}}}},
		Secret:                       types.SetNull(serviceAccountReferenceType),
		ImagePullSecret:              types.SetNull(serviceAccountReferenceType),
		AutomountServiceAccountToken: types.BoolNull(),
	}
	return serviceAccountPatch(ctx, empty, plan, current)
}

func serviceAccountPatch(ctx context.Context, state, plan ServiceAccountV1Model, current *corev1.ServiceAccount) (kubernetes.PatchOperations, diag.Diagnostics) {
	var diags diag.Diagnostics
	ops := make(kubernetes.PatchOperations, 0)
	if len(state.Metadata) != 1 || len(plan.Metadata) != 1 {
		diags.AddError("Invalid service account metadata", "Exactly one metadata block is required in plan and state.")
		return ops, diags
	}
	ops = append(ops, common.MetadataPatchOps("/metadata/", state.Metadata[0].MetadataModel, plan.Metadata[0].MetadataModel)...)
	oldSecrets, d := serviceAccountReferenceNames(ctx, state.Secret)
	diags.Append(d...)
	newSecrets, d := serviceAccountReferenceNames(ctx, plan.Secret)
	diags.Append(d...)
	oldImages, d := serviceAccountReferenceNames(ctx, state.ImagePullSecret)
	diags.Append(d...)
	newImages, d := serviceAccountReferenceNames(ctx, plan.ImagePullSecret)
	diags.Append(d...)
	slices.Sort(oldSecrets)
	slices.Sort(newSecrets)
	slices.Sort(oldImages)
	slices.Sort(newImages)
	if !slices.Equal(oldSecrets, newSecrets) {
		ops = append(ops, &kubernetes.AddOperation{Path: "/secrets", Value: serviceAccountSecrets(newSecrets, plan.DefaultSecretName.ValueString(), current.Secrets)})
	}
	if !slices.Equal(oldImages, newImages) {
		ops = append(ops, &kubernetes.AddOperation{Path: "/imagePullSecrets", Value: serviceAccountImageSecrets(newImages)})
	}
	if !state.AutomountServiceAccountToken.Equal(plan.AutomountServiceAccountToken) {
		ops = append(ops, &kubernetes.AddOperation{Path: "/automountServiceAccountToken", Value: plan.AutomountServiceAccountToken.ValueBool()})
	}
	return ops, diags
}

func serviceAccountSecrets(names []string, defaultName string, current []corev1.ObjectReference) []corev1.ObjectReference {
	references := make(map[string]corev1.ObjectReference, len(current))
	for _, reference := range current {
		references[reference.Name] = reference
	}
	allNames := slices.Clone(names)
	if defaultName != "" && !slices.Contains(allNames, defaultName) {
		allNames = append(allNames, defaultName)
	}
	result := make([]corev1.ObjectReference, 0, len(allNames))
	for _, name := range allNames {
		reference, exists := references[name]
		if !exists {
			reference = corev1.ObjectReference{Name: name}
		}
		result = append(result, reference)
	}
	return result
}

func serviceAccountImageSecrets(names []string) []corev1.LocalObjectReference {
	result := make([]corev1.LocalObjectReference, 0, len(names))
	for _, name := range names {
		result = append(result, corev1.LocalObjectReference{Name: name})
	}
	return result
}

func (r *ServiceAccountV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" {
		if req.Identity == nil {
			resp.Diagnostics.AddError("Missing service account identifier", "Supply a namespace/name identifier or a resource identity.")
			return
		}
		var identity common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identity.APIVersion.ValueString() != serviceAccountAPIVersion || identity.Kind.ValueString() != serviceAccountKind {
			resp.Diagnostics.AddError("Invalid service account identity", "Expected api_version \"v1\" and kind \"ServiceAccount\".")
			return
		}
		namespace := identity.Namespace.ValueString()
		if identity.Namespace.IsNull() {
			namespace = "default"
		}
		id = namespace + "/" + identity.Name.ValueString()
	}
	// Import validates the identifier only; Read fetches the object, discovers
	// default_secret_name and sets identity, as for the other migrated resources.
	if _, _, err := serviceAccountIDParts(id, r.defaultAccount); err != nil {
		resp.Diagnostics.AddError("Invalid service account identifier", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func serviceAccountAutomaticTokens(conn *clientset.Clientset) (bool, error) {
	server, err := conn.ServerVersion()
	if err != nil {
		return false, err
	}
	actual, err := version.NewVersion(server.String())
	if err != nil {
		return false, err
	}
	return actual.LessThan(version.Must(version.NewVersion("1.24.0"))), nil
}

func serviceAccountWaitForDefaultSecret(ctx context.Context, conn *clientset.Clientset, name string, config corev1.ServiceAccount, timeout time.Duration) (string, error) {
	automatic, err := serviceAccountAutomaticTokens(conn)
	if err != nil || !automatic {
		return "", err
	}
	configured := make(map[string]bool, len(config.Secrets))
	for _, reference := range config.Secrets {
		configured[reference.Name] = true
	}
	var tokenName string
	err = retry.RetryContext(ctx, timeout, func() *retry.RetryError {
		account, err := conn.CoreV1().ServiceAccounts(config.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return retry.NonRetryableError(err)
		}
		if len(account.Secrets) == len(config.Secrets) {
			return retry.RetryableError(fmt.Errorf("waiting for default secret of %q to appear", config.Namespace+"/"+name))
		}
		candidates := make(map[string]bool)
		for _, reference := range account.Secrets {
			if !configured[reference.Name] {
				candidates[reference.Name] = true
			}
		}
		secrets, err := conn.CoreV1().Secrets(config.Namespace).List(ctx, metav1.ListOptions{FieldSelector: fmt.Sprintf("type=%s", corev1.SecretTypeServiceAccountToken)})
		if err != nil {
			return retry.NonRetryableError(err)
		}
		var matches []string
		for _, secret := range secrets.Items {
			if candidates[secret.Name] && secret.Type == corev1.SecretTypeServiceAccountToken {
				matches = append(matches, secret.Name)
			}
		}
		switch len(matches) {
		case 0:
			return retry.RetryableError(fmt.Errorf("expected 1 generated service account token, 0 found"))
		case 1:
			tokenName = matches[0]
			return nil
		default:
			return retry.NonRetryableError(fmt.Errorf("expected 1 generated service account token, %d found", len(matches)))
		}
	})
	return tokenName, err
}

func serviceAccountDiscoverDefaultSecret(ctx context.Context, conn *clientset.Clientset, account *corev1.ServiceAccount) (string, diag.Diagnostics) {
	var diags diag.Diagnostics
	// Disabling automatic token creation does not remove tokens retained from
	// older clusters. Import must discover those references regardless of version.
	var matches []string
	for _, reference := range account.Secrets {
		if !strings.HasPrefix(reference.Name, account.Name+"-token-") {
			continue
		}
		secret, err := conn.CoreV1().Secrets(account.Namespace).Get(ctx, reference.Name, metav1.GetOptions{})
		if err != nil {
			diags.AddWarning("Unable to discover default service account token", fmt.Sprintf("Unable to fetch secret %s/%s: %s", account.Namespace, reference.Name, err))
			return "", diags
		}
		if secret.Type == corev1.SecretTypeServiceAccountToken &&
			secret.Annotations[corev1.ServiceAccountNameKey] == account.Name &&
			secret.Annotations[corev1.ServiceAccountUIDKey] == string(account.UID) {
			matches = append(matches, reference.Name)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], diags
	case 0:
		// Token Secrets are not created automatically on modern Kubernetes clusters.
	default:
		diags.AddWarning("Unable to discover default secret name.", "There is more than one service account token associated to the service account.")
	}
	return "", diags
}
