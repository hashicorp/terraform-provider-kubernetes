// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/base64"
	"fmt"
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

// secretEventsLookupTimeout bounds the lookup of warning events after a failed token wait.
const secretEventsLookupTimeout = 10 * time.Second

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
			// The Secret exists: keep it in state (Terraform marks it tainted), so it is not
			// orphaned. It was not read back, so an omitted data stays null.
			if plan.Data.IsUnknown() {
				plan.Data = types.MapNull(types.StringType)
			}
			r.setCreateState(ctx, resp, plan)
			// The create context has expired by now: look up the Secret's last warning events
			// with a short context of their own, and report the wait error either way.
			eventsCtx, cancelEvents := context.WithTimeout(context.WithoutCancel(ctx), secretEventsLookupTimeout)
			defer cancelEvents()
			lastWarnings, wErr := kubernetes.GetLastWarningsForObject(eventsCtx, conn, out.ObjectMeta, secretKind, 3)
			if wErr != nil {
				tflog.Warn(ctx, "Could not read the Secret's warning events", map[string]any{"error": wErr.Error()})
			}
			// The messages are the summary, as for the POST error above.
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

	namespace, name, diags := parseSecretID(state.ID.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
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

	// The Secret does not hold wait_for_service_account_token (it only applies to Create), so
	// an import, or SDKv2 state from one, has null: store the schema default, as namespace_v1
	// does for wait_for_default_service_account.
	if state.WaitForServiceAccountToken.IsNull() {
		state.WaitForServiceAccountToken = types.BoolValue(true)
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

	namespace, name, diags := parseSecretID(state.ID.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	// The schema validator skips values that were unknown at plan time.
	resp.Diagnostics.Append(secretValidateBase64(plan.BinaryData, "binary_data")...)
	resp.Diagnostics.Append(secretValidateBase64(config.BinaryDataWO, "binary_data_wo")...)
	if resp.Diagnostics.HasError() {
		return
	}

	ops := secretV1PatchOps(secretV1PatchInput{
		State:        state,
		Plan:         plan,
		DataWO:       config.DataWO,
		BinaryDataWO: config.BinaryDataWO,
	})

	var out *v1.Secret
	if len(ops) == 0 {
		// Nothing changes in the Secret (timeouts, wait_for_service_account_token, null against
		// {}, generate_name "" against null, or data cleared from state while a write-only
		// revision is set): read it instead of patching.
		out, err = conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			resp.Diagnostics.AddError(err.Error(), "Failed to read the Secret.")
			return
		}
	} else {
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
		// data omitted and planned unknown (secretDataPlanModifier): read it back from the
		// PATCH response.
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

	namespace, name, diags := parseSecretID(state.ID.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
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

// parseSecretID splits a resource ID namespace/name. kubernetes.IdParts checks the separator but
// allows an empty namespace or name, which no Secret has.
func parseSecretID(id string) (string, string, diag.Diagnostics) {
	var diags diag.Diagnostics
	namespace, name, err := kubernetes.IdParts(id)
	if err != nil || namespace == "" || name == "" {
		diags.AddError("invalid resource ID",
			fmt.Sprintf("Expected format: namespace/name with a non-empty namespace and name, got: %s", id))
	}
	return namespace, name, diags
}

// secretValidateBase64 reports the keys of m whose value is not base64. Values are not echoed:
// they can be sensitive.
func secretValidateBase64(m types.Map, attribute string) diag.Diagnostics {
	var diags diag.Diagnostics
	for k, v := range secretStringMap(m) {
		if _, err := base64.StdEncoding.DecodeString(v); err != nil {
			diags.AddAttributeError(path.Root(attribute).AtMapKey(k), "Invalid Attribute Value",
				fmt.Sprintf("Attribute %s[%q] must be a base64-encoded string.", attribute, k))
		}
	}
	return diags
}

// secretRevisionChanged reports whether a write-only revision changed, treating null and 0
// as equal so leftover SDKv2 0 revisions do not trigger a data patch or immutable replacement.
func secretRevisionChanged(state, plan types.Int64) bool {
	return state.ValueInt64() != plan.ValueInt64()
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
//   - binary_data_wo_revision >= 1 sends binary_data_wo; otherwise binary_data is sent. Both are
//     base64, checked by the schema validator.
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

	binary := secretStringMap(plan.BinaryData)
	if plan.BinaryDataWORevision.ValueInt64() >= 1 {
		binary, _ = secretWriteOnlyMap(binaryDataWO)
	}
	if len(binary) > 0 {
		// The schema validator rejects values that are not base64 at plan time.
		decoded, err := secretDecodeBase64(binary)
		if err != nil {
			diags.AddError(err.Error(), "A binary_data or binary_data_wo value is not valid base64.")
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
//     Secret's value, base64 encoded, and is removed from data; a key the Secret no longer
//     holds is left out.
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
			if raw, ok := secret.Data[k]; ok {
				binary[k] = types.StringValue(base64.StdEncoding.EncodeToString(raw))
				delete(data, k)
			}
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

// secretV1PatchOps builds the JSON Patch operations for Update in order: metadata, /data,
// /immutable.
//
// /data is replaced as a whole when a write-only revision changes or data / binary_data
// changes. Validation keeps write-only and normal maps apart, so each side has one source:
//
//   - Text keys: data_wo from the configuration while data_wo_revision is set, otherwise the
//     planned data (the prior data when data is planned unknown because a key moves into
//     binary_data; none when a write-only revision is being removed).
//   - Binary keys: binary_data_wo from the configuration while binary_data_wo_revision is set,
//     otherwise the planned binary_data. They are merged over the text keys.
//
// A write-only map is sent as configured whenever /data is rebuilt, so rotating one of
// data_wo and binary_data_wo keeps the other's keys in the Secret.
//
// Revisions compare null and 0 as equal, and maps compare null, {} and null elements as
// equal, so a state-only update (for example data cleared from state while a write-only
// revision is set) sends no /data operation.
func secretV1PatchOps(in secretV1PatchInput) kubernetes.PatchOperations {
	ops := common.MetadataPatchOps("/metadata/", in.State.Metadata[0].MetadataModel, in.Plan.Metadata[0].MetadataModel)

	dataWOActive := in.Plan.DataWORevision.ValueInt64() >= 1
	dataWORevChanged := secretRevisionChanged(in.State.DataWORevision, in.Plan.DataWORevision)
	binaryWOActive := in.Plan.BinaryDataWORevision.ValueInt64() >= 1
	// While either revision is set, data is planned null and kept out of state, so a change of
	// data there only clears state and writes nothing.
	dataChanged := !dataWOActive && !binaryWOActive && !in.Plan.Data.IsUnknown() && !secretStringMapsEqual(in.State.Data, in.Plan.Data)

	binaryWORevChanged := secretRevisionChanged(in.State.BinaryDataWORevision, in.Plan.BinaryDataWORevision)
	binaryChanged := !binaryWOActive && !secretStringMapsEqual(in.State.BinaryData, in.Plan.BinaryData)

	if dataWORevChanged || dataChanged || binaryWORevChanged || binaryChanged {
		newData := map[string]any{}

		if dataWOActive {
			if values, ok := secretWriteOnlyMap(in.DataWO); ok {
				for k, v := range values {
					newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
				}
			}
		} else {
			text := in.Plan.Data
			if text.IsUnknown() {
				// data is planned unknown when a stored write-only revision is removed (the
				// text keys are cleared; data in state is stale there) or when a key moves into
				// binary_data (the other keys are kept).
				text = in.State.Data
				if secretV1RevisionSet(in.State) {
					text = types.MapNull(types.StringType)
				}
			}
			for k, v := range secretStringMap(text) {
				newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
		}

		// Binary values are sent as configured: the schema validator has checked they are
		// base64.
		binary := secretStringMap(in.Plan.BinaryData)
		if binaryWOActive {
			binary, _ = secretWriteOnlyMap(in.BinaryDataWO)
		}
		for k, v := range binary {
			newData[k] = v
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
