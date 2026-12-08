// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package rbacv1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	api "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	pkgApi "k8s.io/apimachinery/pkg/types"
)

const (
	clusterRoleBindingAPIVersion = "rbac.authorization.k8s.io/v1"
	clusterRoleBindingKind       = "ClusterRoleBinding"
)

func (r *ClusterRoleBindingV1) conn() (kubernetes.KubeClientsets, error) {
	if r.SDKv2Meta == nil {
		return nil, fmt.Errorf("provider meta is not configured")
	}
	meta := r.SDKv2Meta()
	if meta == nil {
		return nil, fmt.Errorf("provider meta is not configured")
	}
	clientsets, ok := meta.(kubernetes.KubeClientsets)
	if !ok {
		return nil, fmt.Errorf("provider meta does not implement kubernetes.KubeClientsets")
	}
	return clientsets, nil
}

func (r *ClusterRoleBindingV1) identity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(clusterRoleBindingAPIVersion),
		Kind:       types.StringValue(clusterRoleBindingKind),
		Name:       types.StringValue(name),
	}
}

// applyPlanResult preserves configured values and resolves server-computed fields.
func applyPlanResult(
	plan *ClusterRoleBindingModel,
	out *api.ClusterRoleBinding,
) {
	plan.ID = types.StringValue(out.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	// Terraform requires the applied block count to match the plan, so extra API
	// subjects are ignored here and surface as drift on the next Read.
	for i := range plan.Subject {
		if i >= len(out.Subjects) {
			break
		}
		if plan.Subject[i].APIGroup.IsUnknown() {
			plan.Subject[i].APIGroup = types.StringValue(out.Subjects[i].APIGroup)
		}
		if plan.Subject[i].Namespace.IsUnknown() {
			plan.Subject[i].Namespace = types.StringValue(out.Subjects[i].Namespace)
		}
	}
}

func (r *ClusterRoleBindingV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClusterRoleBindingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientset, err := r.conn()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	conn, err := clientset.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	metadata, d := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	binding := &api.ClusterRoleBinding{
		ObjectMeta: metadata,
		RoleRef:    expandRoleRef(plan.RoleRef),
		Subjects:   expandSubjects(plan.Subject),
	}

	tflog.Info(ctx, "Creating new ClusterRoleBinding", map[string]any{"cluster_role_binding": fmt.Sprintf("%#v", binding)})
	out, err := conn.RbacV1().ClusterRoleBindings().Create(ctx, binding, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error creating ClusterRoleBinding",
			fmt.Sprintf("Failed to create ClusterRoleBinding %q: %s", binding.Name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "Submitted new ClusterRoleBinding", map[string]any{"cluster_role_binding": fmt.Sprintf("%#v", out)})

	applyPlanResult(&plan, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, r.identity(out.Name))...)
}

func (r *ClusterRoleBindingV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClusterRoleBindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientset, err := r.conn()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	conn, err := clientset.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.ID.ValueString()
	tflog.Info(ctx, "Reading ClusterRoleBinding", map[string]any{"name": name})
	out, err := conn.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// Terraform before 1.12 does not send identity on refresh, but the
		// framework still requires it when Read removes a missing resource.
		if resp.Identity.Raw.IsNull() {
			resp.Diagnostics.Append(resp.Identity.Set(ctx, r.identity(name))...)
			if resp.Diagnostics.HasError() {
				return
			}
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		tflog.Debug(ctx, "Received error", map[string]any{"error": fmt.Sprintf("%#v", err)})
		resp.Diagnostics.AddError(
			"error reading ClusterRoleBinding",
			fmt.Sprintf("Failed to read ClusterRoleBinding %q: %s", name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "Received ClusterRoleBinding", map[string]any{"cluster_role_binding": fmt.Sprintf("%#v", out)})

	filters, ok := r.SDKv2Meta().(kubernetes.MetadataFilters)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider metadata", "Provider metadata does not implement kubernetes.MetadataFilters.")
		return
	}
	metadata, diags := common.FlattenMetadata(ctx, out.ObjectMeta, state.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.ID = types.StringValue(out.Name)
	state.Metadata = metadata
	state.RoleRef = flattenRoleRef(out.RoleRef)
	tflog.Debug(ctx, "Flattened ClusterRoleBinding roleRef", map[string]any{"role_ref": fmt.Sprintf("%#v", state.RoleRef)})
	state.Subject = flattenSubjects(out.Subjects, state.Subject)
	tflog.Debug(ctx, "Flattened ClusterRoleBinding subjects", map[string]any{"subjects": fmt.Sprintf("%#v", state.Subject)})
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, r.identity(out.Name))...)
}

func (r *ClusterRoleBindingV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ClusterRoleBindingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientset, err := r.conn()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	conn, err := clientset.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := plan.ID.ValueString()

	// Guard metadata access — schema requires one block but avoids a panic on
	// incomplete state.
	var stateMetadata, planMetadata common.MetadataModel
	if len(state.Metadata) > 0 {
		stateMetadata = state.Metadata[0]
	}
	if len(plan.Metadata) > 0 {
		planMetadata = plan.Metadata[0]
	}

	// Build the patch from prior Terraform state → plan so that only
	// Terraform-managed keys are modified. Externally added and
	// provider-ignored keys are absent from Terraform state (filtered during
	// Read) and therefore never appear in the diff.
	ops := common.MetadataPatchOps("/metadata/", stateMetadata, planMetadata)

	// role_ref is immutable (RequiresReplace), so only subjects can change here.
	// SDKv2's patchRbacSubject patches index by index (remove, replace, add) and
	// also ends with the planned list. Replacing /subjects in one operation is a
	// simplification that produces the same result.
	if !subjectsEqual(state.Subject, plan.Subject) {
		ops = append(ops, &kubernetes.ReplaceOperation{
			Path:  "/subjects",
			Value: expandSubjects(plan.Subject),
		})
	}

	// No-op update: nothing changed — fetch current state to refresh computed
	// fields without sending an empty patch (which the API rejects).
	if len(ops) == 0 {
		out, err := conn.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			resp.Diagnostics.AddError(
				"error reading ClusterRoleBinding",
				fmt.Sprintf("Failed to read ClusterRoleBinding %q: %s", name, err.Error()),
			)
			return
		}
		applyPlanResult(&plan, out)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.Append(resp.Identity.Set(ctx, r.identity(out.Name))...)
		return
	}

	patchBytes, err := ops.MarshalJSON()
	if err != nil {
		resp.Diagnostics.AddError("failed to marshal patch", err.Error())
		return
	}
	tflog.Info(ctx, "Updating ClusterRoleBinding", map[string]any{"name": name, "patch": string(patchBytes)})

	out, err := conn.RbacV1().ClusterRoleBindings().Patch(
		ctx,
		name,
		pkgApi.JSONPatchType,
		patchBytes,
		metav1.PatchOptions{},
	)
	if err != nil {
		resp.Diagnostics.AddError(
			"error updating ClusterRoleBinding",
			fmt.Sprintf("Failed to patch ClusterRoleBinding %q: %s", name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "Submitted updated ClusterRoleBinding", map[string]any{"cluster_role_binding": fmt.Sprintf("%#v", out)})

	applyPlanResult(&plan, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, r.identity(out.Name))...)
}

func (r *ClusterRoleBindingV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ClusterRoleBindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientset, err := r.conn()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	conn, err := clientset.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.ID.ValueString()
	tflog.Info(ctx, "Deleting ClusterRoleBinding", map[string]any{"name": name})
	err = conn.RbacV1().ClusterRoleBindings().Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		resp.Diagnostics.AddError(
			"error deleting ClusterRoleBinding",
			fmt.Sprintf("Failed to delete ClusterRoleBinding %q: %s", name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "ClusterRoleBinding deleted", map[string]any{"name": name})
}

func (r *ClusterRoleBindingV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := req.ID
	if name == "" {
		var identityData common.ResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identityData.Kind.ValueString() != clusterRoleBindingKind || identityData.APIVersion.ValueString() != clusterRoleBindingAPIVersion {
			resp.Diagnostics.AddError("invalid identity import",
				fmt.Sprintf("Expected kind %q and api_version %q, got kind %q and api_version %q.",
					clusterRoleBindingKind, clusterRoleBindingAPIVersion, identityData.Kind.ValueString(), identityData.APIVersion.ValueString()))
			return
		}
		name = identityData.Name.ValueString()
		if name == "" {
			resp.Diagnostics.AddError("invalid identity import", "Identity attribute \"name\" must not be empty.")
			return
		}
	}

	// Read fetches the object and populates state and identity.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), name)...)
}
