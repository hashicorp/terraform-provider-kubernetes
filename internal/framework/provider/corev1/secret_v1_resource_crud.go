// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

// secretDefaultCreateTimeout is SDKv2's `Create: schema.DefaultTimeout(1 * time.Minute)`.
const secretDefaultCreateTimeout = time.Minute

// Create implements [resource.Resource].
//
// State is the plan with the server-assigned values filled in (guide §2.3). The one
// user-facing exception is an omitted data (unknown in the plan): it takes what SDKv2's Read
// stored, from the Secret after the service-account token wait.
func (r *SecretV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config SecretV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	// The write-only maps are only in the configuration.
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 {
		resp.Diagnostics.AddError("invalid metadata", fmt.Sprintf("Expected exactly 1 metadata block, got %d.", len(plan.Metadata)))
		return
	}

	createTimeout, diags := plan.Timeouts.Create(ctx, secretDefaultCreateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// SDKv2 runs the whole Create, the POST included, under the create timeout.
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	secret, diags := expandSecretV1(ctx, plan, config.DataWO, config.BinaryDataWO)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "Creating new secret", map[string]any{"namespace": secret.Namespace, "name": secret.Name, "generate_name": secret.GenerateName})
	out, err := conn.CoreV1().Secrets(secret.Namespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		// The API's message is the summary, as in SDKv2 (diag.FromErr): Terraform prints a
		// summary as it is and word-wraps the detail, so messages stay searchable.
		resp.Diagnostics.AddError(err.Error(), "Failed to create the Secret.")
		return
	}

	plan.ID = types.StringValue(kubernetes.BuildId(out.ObjectMeta))
	common.PopulateNamespacedMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)

	latest := out
	if out.Type == v1.SecretTypeServiceAccountToken && plan.WaitForServiceAccountToken.ValueBool() {
		tflog.Debug(ctx, "Waiting for secret service account token to be created")

		// The SDKv2 retry helper is reused on purpose, so the token wait polls, backs off and
		// times out exactly as SDKv2's Create did.
		err = retry.RetryContext(ctx, createTimeout, func() *retry.RetryError {
			got, err := conn.CoreV1().Secrets(out.Namespace).Get(ctx, out.Name, metav1.GetOptions{})
			if err != nil {
				return retry.NonRetryableError(err)
			}
			if _, ok := got.Data["token"]; ok {
				tflog.Info(ctx, "Secret service account token created")
				latest = got
				return nil
			}
			return retry.RetryableError(fmt.Errorf("Waiting for secret %q to create service account token", plan.ID.ValueString()))
		})
		if err != nil {
			// The Secret exists: keep it in state, as SDKv2 did (Terraform marks it
			// tainted), so it is not orphaned. SDKv2 never read it, so data stays null
			// where it was not configured.
			if plan.Data.IsUnknown() {
				plan.Data = types.MapNull(types.StringType)
			}
			// SDKv2 returned before its Read, so its state kept the server-assigned uid and
			// resource_version empty, as they were planned (unknown).
			plan.Metadata[0].UID = types.StringValue("")
			plan.Metadata[0].ResourceVersion = types.StringValue("")
			r.setCreateState(ctx, resp, plan)
			// SDKv2 appends the Secret's last warning events. Its context has expired by
			// now, so in practice the lookup fails and SDKv2 reported that error instead.
			lastWarnings, wErr := kubernetes.GetLastWarningsForObject(ctx, conn, out.ObjectMeta, secretKind, 3)
			// The messages are the summary, as in SDKv2 (see the POST error above).
			if wErr != nil {
				resp.Diagnostics.AddError(wErr.Error(), "Failed to wait for the service account token.")
				return
			}
			resp.Diagnostics.AddError(fmt.Sprintf("%s%s", err, kubernetes.StringifyEvents(lastWarnings)), "Failed to wait for the service account token.")
			return
		}
	}

	if plan.Data.IsUnknown() {
		// data omitted: what SDKv2's Read stored (the Secret's keys that are not in
		// binary_data, or null while a write-only revision is set).
		read := plan
		metaFilters := meta.(kubernetes.MetadataFilters)
		resp.Diagnostics.Append(flattenSecretV1(ctx, latest, &read, metaFilters.GetIgnoreAnnotations(), metaFilters.GetIgnoreLabels())...)
		plan.Data = read.Data
		if resp.Diagnostics.HasError() {
			// Keep the Secret in state; data cannot stay unknown there.
			plan.Data = types.MapNull(types.StringType)
		}
	}
	// After the token wait the token controller has written the Secret, so its metadata is
	// newer than the POST response's.
	common.PopulateNamespacedMetadataFromResponse(&plan.Metadata[0], latest.ObjectMeta)

	r.setCreateState(ctx, resp, plan)
}

// setCreateState stores the state and identity of a Secret that Create has made.
func (r *SecretV1) setCreateState(ctx context.Context, resp *resource.CreateResponse, plan SecretV1Model) {
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	namespace, name := plan.Metadata[0].Namespace.ValueString(), plan.Metadata[0].Name.ValueString()
	resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(namespace, name))...)
}

// Read implements [resource.Resource].
func (r *SecretV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state SecretV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// IdParts checks separators, but permits an empty namespace or name.
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil || namespace == "" || name == "" {
		resp.Diagnostics.AddError("invalid resource ID",
			fmt.Sprintf("Expected format: namespace/name with a non-empty namespace and name, got: %s", state.ID.ValueString()))
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	tflog.Info(ctx, "Reading secret", map[string]any{"namespace": namespace, "name": name})
	secret, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The framework requires an identity even when Read removes the resource.
			// Terraform before 1.12 sends none (null), and state upgraded from a release
			// without identity carries an all-null one; the framework rejects both.
			if resp.Identity != nil && resp.Identity.Raw.IsFullyNull() {
				resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(namespace, name))...)
				if resp.Diagnostics.HasError() {
					return
				}
			}
			resp.State.RemoveResource(ctx)
			return
		}
		// SDKv2's message, as the summary (see Create).
		resp.Diagnostics.AddError(err.Error(), "Failed to read the Secret.")
		return
	}

	metaFilters := meta.(kubernetes.MetadataFilters)
	resp.Diagnostics.Append(flattenSecretV1(ctx, secret, &state, metaFilters.GetIgnoreAnnotations(), metaFilters.GetIgnoreLabels())...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.ID = types.StringValue(kubernetes.BuildId(secret.ObjectMeta))

	// SDKv2's Read never sets wait_for_service_account_token, so an import (here, or SDKv2
	// state from one) holds null. SDKv2's diff saw no change between that null and a
	// configured false: an import whose only difference is wait_for_service_account_token =
	// false planned nothing (TestAccKubernetesSecretV1_importBlock passes on SDKv2). A
	// framework plan must equal a non-null configuration, so with null kept here that import
	// would plan an update. Storing false keeps it a no-op; an omitted argument still plans
	// the default true, as with SDKv2. Only when the import plan changes something else did
	// SDKv2 also list null -> false (recorded); the framework does not (allowlist request).
	if state.WaitForServiceAccountToken.IsNull() {
		state.WaitForServiceAccountToken = types.BoolValue(false)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(secret.Namespace, secret.Name))...)
}

// Update implements [resource.Resource].
//
// When no API fields change, no PATCH is sent and the Secret is read instead. State is the
// plan with server-assigned values filled in.
func (r *SecretV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config SecretV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	// The write-only maps are only in the configuration.
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		resp.Diagnostics.AddError("invalid metadata",
			fmt.Sprintf("Expected exactly 1 metadata block in the plan and in state, got %d and %d.", len(plan.Metadata), len(state.Metadata)))
		return
	}

	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("invalid resource ID", err.Error())
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	patchIn := secretV1PatchInput{
		State:        state,
		Plan:         plan,
		DataWO:       config.DataWO,
		BinaryDataWO: config.BinaryDataWO,
	}

	var existingData map[string][]byte
	if secretNeedsExistingDataForPartialPatch(patchIn) {
		existing, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			resp.Diagnostics.AddError(err.Error(), "Failed to read the Secret.")
			return
		}
		existingData = existing.Data
	}

	ops := secretV1PatchOps(patchIn, existingData)

	var out *v1.Secret
	if len(ops) == 0 && !secretWaitForTokenChanged(state, plan) {
		// Nothing changes in the Secret (timeouts, null against {}, generate_name "" against
		// null, or state-only scrub of stale data / 0 revision): read instead of patching.
		out, err = conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			resp.Diagnostics.AddError(err.Error(), "Failed to read the Secret.")
			return
		}
	} else {
		// A change of wait_for_service_account_token alone sends an empty PATCH ("[]"),
		// matching SDKv2.
		patch, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("failed to marshal patch", fmt.Sprintf("Failed to marshal update operations: %s", err))
			return
		}
		tflog.Info(ctx, "Updating secret", map[string]any{"namespace": namespace, "name": name})
		out, err = conn.CoreV1().Secrets(namespace).Patch(ctx, name, k8stypes.JSONPatchType, patch, metav1.PatchOptions{})
		if err != nil {
			resp.Diagnostics.AddError(fmt.Sprintf("Failed to update secret: %s", err), "Failed to update the Secret.")
			return
		}
	}

	plan.ID = types.StringValue(kubernetes.BuildId(out.ObjectMeta))
	common.PopulateNamespacedMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	if plan.Data.IsUnknown() {
		// data omitted, and Update changed keys that Read refreshes from the Secret
		// (secretOmittedDataRefreshedByApply): refresh from the PATCH response.
		read := plan
		metaFilters := meta.(kubernetes.MetadataFilters)
		resp.Diagnostics.Append(flattenSecretV1(ctx, out, &read, metaFilters.GetIgnoreAnnotations(), metaFilters.GetIgnoreLabels())...)
		if resp.Diagnostics.HasError() {
			return
		}
		plan.Data = read.Data
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(out.Namespace, out.Name))...)
}

// Delete implements [resource.Resource]. SDKv2 does not wait for the Secret to be gone.
func (r *SecretV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state SecretV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("invalid resource ID", err.Error())
		return
	}

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	tflog.Info(ctx, "Deleting secret", map[string]any{"namespace": namespace, "name": name})
	err = conn.CoreV1().Secrets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		// SDKv2's message, as the summary (see Create).
		resp.Diagnostics.AddError(err.Error(), "Failed to delete the Secret.")
	}
}

// ImportState implements [resource.ResourceWithImportState].
//
// By ID ("<namespace>/<name>", as SDKv2's importer took it) or by identity. Either way only id
// is set here; Read checks the ID format, does the GET and fills state and identity.
//
// On the identity path a wrong kind or api_version is refused rather than imported (SDKv2
// built the ID from the identity without comparing them), an empty name is refused, and an
// omitted namespace means "default", as in the released namespaced migrations.
func (r *SecretV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" {
		var identityData common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identityData.Kind.ValueString() != secretKind || identityData.APIVersion.ValueString() != secretAPIVersion {
			resp.Diagnostics.AddError("invalid identity import",
				fmt.Sprintf("Expected kind %q and api_version %q, got kind %q and api_version %q.",
					secretKind, secretAPIVersion, identityData.Kind.ValueString(), identityData.APIVersion.ValueString()))
			return
		}
		name := identityData.Name.ValueString()
		if name == "" {
			resp.Diagnostics.AddError("invalid identity import", "Identity attribute \"name\" must not be empty.")
			return
		}
		namespace := identityData.Namespace.ValueString()
		if namespace == "" {
			namespace = metav1.NamespaceDefault
		}
		id = kubernetes.BuildId(metav1.ObjectMeta{Namespace: namespace, Name: name})
	}

	// Read validates the namespaced ID and populates state and identity.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// secretV1RevisionSet reports whether data_wo_revision or binary_data_wo_revision is above 0
// in m. A null revision counts as 0.
func secretV1RevisionSet(m SecretV1Model) bool {
	return m.DataWORevision.ValueInt64() > 0 || m.BinaryDataWORevision.ValueInt64() > 0
}

// secretRevisionChanged reports whether a write-only revision changed, treating null and 0
// as equal so leftover SDKv2 0 revisions do not trigger a data patch or immutable replacement.
func secretRevisionChanged(state, plan types.Int64) bool {
	return state.ValueInt64() != plan.ValueInt64()
}

// secretWaitForTokenChanged is SDKv2's d.HasChange("wait_for_service_account_token"): SDKv2
// reads a null (an SDKv2 import never sets it) as false. SDKv2 planned an update for such a
// change and its Update always sent a PATCH, even one with no operations.
func secretWaitForTokenChanged(state, plan SecretV1Model) bool {
	return state.WaitForServiceAccountToken.ValueBool() != plan.WaitForServiceAccountToken.ValueBool()
}

// secretV1Identity is the resource identity of the Secret namespace/name.
func secretV1Identity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			APIVersion: types.StringValue(secretAPIVersion),
			Kind:       types.StringValue(secretKind),
			Name:       types.StringValue(name),
		},
		Namespace: types.StringValue(namespace),
	}
}

// expandSecretV1 builds the Kubernetes Secret for Create from the plan and the write-only
// maps in the configuration (dataWO, binaryDataWO).
//
//   - data_wo_revision >= 1 sends data_wo as stringData; otherwise data is sent.
//   - binary_data_wo_revision >= 1 sends binary_data_wo, leaving out values that are not valid
//     base64 (matching SDKv2); otherwise binary_data is sent, and an invalid base64 value fails
//     the create before any request.
//   - type is sent only when not "" (the API then defaults it), immutable only when true.
func expandSecretV1(ctx context.Context, plan SecretV1Model, dataWO, binaryDataWO types.Map) (*v1.Secret, diag.Diagnostics) {
	objectMeta, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	if diags.HasError() {
		return nil, diags
	}
	secret := &v1.Secret{ObjectMeta: objectMeta}

	if plan.DataWORevision.ValueInt64() >= 1 {
		if values, ok := secretWriteOnlyMap(dataWO); ok {
			secret.StringData = values
		}
	} else if values := secretStringMap(plan.Data); len(values) > 0 {
		secret.StringData = values
	}

	if plan.BinaryDataWORevision.ValueInt64() >= 1 {
		if values, ok := secretWriteOnlyMap(binaryDataWO); ok {
			secret.Data = secretDecodeValidBase64(values)
		}
	} else if values := secretStringMap(plan.BinaryData); len(values) > 0 {
		decoded, err := secretDecodeBase64(values)
		if err != nil {
			diags.AddError(err.Error(), "A binary_data value is not valid base64.")
			return nil, diags
		}
		secret.Data = decoded
	}

	if secretType := plan.Type.ValueString(); secretType != "" {
		secret.Type = v1.SecretType(secretType)
	}
	if plan.Immutable.ValueBool() {
		secret.Immutable = ptr.To(true)
	}

	return secret, diags
}

// flattenSecretV1 populates m from the live Secret: metadata (filtered by ignore lists),
// type, immutable, and — unless a write-only revision is above 0 — data and binary_data.
//
//   - Leftover SDKv2 0 revisions are normalized to null.
//   - While a revision is above 0, data and binary_data are not refreshed from secret.Data so
//     write-only values never leak into state. An unknown data becomes null.
//   - binary_data is refreshed only when m already holds binary_data keys: each key takes the
//     Secret's value, base64 encoded ("" when missing), and is removed from data.
//   - data holds every remaining key of the Secret, {} when there is none.
//   - Null values inside data or binary_data are preserved when absent from the Secret so
//     configs with null map elements keep an empty plan.
//
// The Secret is not modified.
func flattenSecretV1(ctx context.Context, secret *v1.Secret, m *SecretV1Model, ignoreAnnotations, ignoreLabels []string) diag.Diagnostics {
	metadata, diags := common.FlattenNamespacedMetadata(ctx, secret.ObjectMeta, m.Metadata, ignoreAnnotations, ignoreLabels)
	if diags.HasError() {
		return diags
	}
	m.Metadata = metadata
	m.Type = types.StringValue(string(secret.Type))
	m.Immutable = types.BoolValue(ptr.Deref(secret.Immutable, false))

	if !m.DataWORevision.IsNull() && m.DataWORevision.ValueInt64() == 0 {
		m.DataWORevision = types.Int64Null()
	}
	if !m.BinaryDataWORevision.IsNull() && m.BinaryDataWORevision.ValueInt64() == 0 {
		m.BinaryDataWORevision = types.Int64Null()
	}

	if secretV1RevisionSet(*m) {
		if m.Data.IsUnknown() {
			m.Data = types.MapNull(types.StringType)
		}
		return diags
	}

	data := make(map[string]attr.Value, len(secret.Data))
	for k, v := range secret.Data {
		data[k] = types.StringValue(string(v))
	}

	if len(secretStringMap(m.BinaryData)) > 0 {
		priorBinary := m.BinaryData.Elements()
		binary := make(map[string]attr.Value, len(priorBinary))
		for k, v := range priorBinary {
			if secretNullElement(v) {
				binary[k] = v
				continue
			}
			binary[k] = types.StringValue(base64.StdEncoding.EncodeToString(secret.Data[k]))
			delete(data, k)
		}
		m.BinaryData = types.MapValueMust(types.StringType, binary)
	}

	if !m.Data.IsNull() && !m.Data.IsUnknown() {
		for k, v := range m.Data.Elements() {
			if _, live := data[k]; !live && secretNullElement(v) {
				data[k] = v
			}
		}
	}
	m.Data = types.MapValueMust(types.StringType, data)

	return diags
}

// secretV1PatchInput carries the state, plan, and configured write-only maps for Update.
type secretV1PatchInput struct {
	State        SecretV1Model
	Plan         SecretV1Model
	DataWO       types.Map
	BinaryDataWO types.Map
}

// secretNeedsExistingDataForPartialPatch reports whether Update is modifying only a non-WO
// side (data or binary_data) while the opposite write-only revision is active and unchanged.
// In that mixed-mode case we patch individual /data/<key> entries instead of replacing /data
// wholesale, so the untouched write-only keys on the Secret are preserved.
func secretNeedsExistingDataForPartialPatch(in secretV1PatchInput) bool {
	dataWOActive := in.Plan.DataWORevision.ValueInt64() >= 1
	dataWORevChanged := secretRevisionChanged(in.State.DataWORevision, in.Plan.DataWORevision)
	dataChanged := !dataWOActive && !in.Plan.Data.IsUnknown() && !secretStringMapsEqual(in.State.Data, in.Plan.Data)

	binaryWOActive := in.Plan.BinaryDataWORevision.ValueInt64() >= 1
	binaryWORevChanged := secretRevisionChanged(in.State.BinaryDataWORevision, in.Plan.BinaryDataWORevision)
	binaryChanged := !binaryWOActive && !secretStringMapsEqual(in.State.BinaryData, in.Plan.BinaryData)

	return (dataWOActive && !dataWORevChanged && binaryChanged) ||
		(binaryWOActive && !binaryWORevChanged && dataChanged)
}

// secretV1PatchOps builds the JSON Patch operations for Update in order: metadata, /data,
// /immutable.
//
//   - If one side has an active, unchanged write-only revision and only the other non-WO side
//     changed, key-level /data/<key> operations are emitted using existingData so untouched
//     write-only keys on Kubernetes are preserved without reading them into state.
//   - Otherwise, whenever a write-only revision, data, or binary_data changes, /data is
//     replaced as a whole from the active text and binary sources (binary merged over text).
//   - Revisions compare null and 0 as equal, and maps compare null, {}, and null values as
//     equal, so state-only updates emit no /data operations.
func secretV1PatchOps(in secretV1PatchInput, existingData map[string][]byte) kubernetes.PatchOperations {
	ops := common.MetadataPatchOps("/metadata/", in.State.Metadata[0].MetadataModel, in.Plan.Metadata[0].MetadataModel)

	dataWOActive := in.Plan.DataWORevision.ValueInt64() >= 1
	dataWORevChanged := secretRevisionChanged(in.State.DataWORevision, in.Plan.DataWORevision)
	dataChanged := !dataWOActive && !in.Plan.Data.IsUnknown() && !secretStringMapsEqual(in.State.Data, in.Plan.Data)

	binaryWOActive := in.Plan.BinaryDataWORevision.ValueInt64() >= 1
	binaryWORevChanged := secretRevisionChanged(in.State.BinaryDataWORevision, in.Plan.BinaryDataWORevision)
	binaryChanged := !binaryWOActive && !secretStringMapsEqual(in.State.BinaryData, in.Plan.BinaryData)

	switch {
	case dataWOActive && !dataWORevChanged && binaryChanged:
		ops = append(ops, secretPartialDataPatchOps(
			secretStringMap(in.State.BinaryData),
			secretStringMap(in.Plan.BinaryData),
			existingData,
		)...)
	case binaryWOActive && !binaryWORevChanged && dataChanged:
		newEncoded := make(map[string]string)
		for k, v := range secretStringMap(in.Plan.Data) {
			newEncoded[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
		ops = append(ops, secretPartialDataPatchOps(
			secretStringMap(in.State.Data),
			newEncoded,
			existingData,
		)...)
	case dataWORevChanged || dataChanged || binaryWORevChanged || binaryChanged:
		newData := map[string]any{}

		// Text side.
		switch {
		case dataWOActive && dataWORevChanged:
			if values, ok := secretWriteOnlyMap(in.DataWO); ok {
				for k, v := range values {
					newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
				}
			}
		case !dataWOActive:
			textSrc := in.Plan.Data
			if textSrc.IsUnknown() {
				if dataWORevChanged {
					textSrc = types.MapNull(types.StringType)
				} else {
					textSrc = in.State.Data
				}
			}
			for k, v := range secretStringMap(textSrc) {
				newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
		}

		// Binary side (merged over text side).
		switch {
		case binaryWOActive && binaryWORevChanged:
			if values, ok := secretWriteOnlyMap(in.BinaryDataWO); ok {
				for k, v := range secretDecodeValidBase64(values) {
					newData[k] = base64.StdEncoding.EncodeToString(v)
				}
			}
		case !binaryWOActive:
			for k, v := range secretStringMap(in.Plan.BinaryData) {
				newData[k] = v
			}
		}

		ops = append(ops, &kubernetes.AddOperation{
			Path:  "/data",
			Value: newData,
		})
	}

	// SDKv2 sent replace /immutable. immutable is omitempty in the API and a Secret created
	// with immutable = false does not hold it, so this uses add, which sets the member
	// whether or not it exists; the resulting Secret is the same.
	if in.State.Immutable.ValueBool() != in.Plan.Immutable.ValueBool() {
		ops = append(ops, &kubernetes.AddOperation{
			Path:  "/immutable",
			Value: in.Plan.Immutable.ValueBool(),
		})
	}

	return ops
}

// secretPartialDataPatchOps builds key-level JSON Patch operations on /data for keys moving
// from oldKeys to newValues (base64-encoded strings), preserving all other keys in existingData.
func secretPartialDataPatchOps(oldKeys, newValues map[string]string, existingData map[string][]byte) kubernetes.PatchOperations {
	if existingData == nil {
		if len(newValues) == 0 {
			return nil
		}
		m := make(map[string]any, len(newValues))
		for k, v := range newValues {
			m[k] = v
		}
		return kubernetes.PatchOperations{
			&kubernetes.AddOperation{
				Path:  "/data",
				Value: m,
			},
		}
	}

	var ops kubernetes.PatchOperations

	var removed []string
	for k := range oldKeys {
		if _, kept := newValues[k]; !kept {
			if _, live := existingData[k]; live {
				removed = append(removed, k)
			}
		}
	}
	sort.Strings(removed)
	for _, k := range removed {
		ops = append(ops, &kubernetes.RemoveOperation{
			Path: "/data/" + secretEscapeJSONPointer(k),
		})
	}

	var added []string
	for k := range newValues {
		added = append(added, k)
	}
	sort.Strings(added)
	for _, k := range added {
		ops = append(ops, &kubernetes.AddOperation{
			Path:  "/data/" + secretEscapeJSONPointer(k),
			Value: newValues[k],
		})
	}

	return ops
}

func secretEscapeJSONPointer(key string) string {
	key = strings.ReplaceAll(key, "~", "~0")
	return strings.ReplaceAll(key, "/", "~1")
}

// secretStringMap returns the elements of m that SDKv2 saw: none for a null or unknown map,
// and no null or unknown element (SDKv2's shim drops a null map value). nil when empty.
func secretStringMap(m types.Map) map[string]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	var out map[string]string
	for k, v := range m.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = s.ValueString()
	}
	return out
}

// secretStringMapsEqual is SDKv2's d.HasChange for a map, negated: null and {} are equal, and
// null values are ignored.
func secretStringMapsEqual(a, b types.Map) bool {
	am, bm := secretStringMap(a), secretStringMap(b)
	if len(am) != len(bm) {
		return false
	}
	for k, v := range am {
		if w, ok := bm[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// secretWriteOnlyMap returns a write-only map from the configuration as SDKv2 read it with
// GetRawConfigAt: ok is false when the map is null or not wholly known, and then nothing is
// sent. A null value is left out.
func secretWriteOnlyMap(m types.Map) (map[string]string, bool) {
	if m.IsNull() || m.IsUnknown() {
		return nil, false
	}
	elements := m.Elements()
	out := make(map[string]string, len(elements))
	for k, v := range elements {
		s, ok := v.(types.String)
		if !ok || s.IsUnknown() {
			return nil, false
		}
		if s.IsNull() {
			continue
		}
		out[k] = s.ValueString()
	}
	return out, true
}

// secretNullElement reports whether a map element is null.
func secretNullElement(v attr.Value) bool {
	return v != nil && v.IsNull()
}

// secretDecodeBase64 decodes every value; the first value that is not valid base64 is an
// error (SDKv2's base64DecodeStringMap, used for binary_data on Create).
func secretDecodeBase64(m map[string]string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		decoded, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, err
		}
		out[k] = decoded
	}
	return out, nil
}

// secretDecodeValidBase64 decodes the values that are valid base64 and leaves out the others
// without an error (SDKv2's expandCtyBase64MapToByteMap, used for binary_data_wo).
func secretDecodeValidBase64(m map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		if decoded, err := base64.StdEncoding.DecodeString(v); err == nil {
			out[k] = decoded
		}
	}
	return out
}
