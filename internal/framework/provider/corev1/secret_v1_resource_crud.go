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

// setCreateState stores the state and identity of a Secret that Create has made, and records
// in private state whether data in state was never written (see secretDataUnwrittenKey).
func (r *SecretV1) setCreateState(ctx context.Context, resp *resource.CreateResponse, plan SecretV1Model) {
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	namespace, name := plan.Metadata[0].Namespace.ValueString(), plan.Metadata[0].Name.ValueString()
	resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(namespace, name))...)
	unwritten := secretDataUnwrittenAfterApply(false, types.MapNull(types.StringType), plan, secretDataFromPlan, true)
	resp.Diagnostics.Append(secretSetDataUnwritten(ctx, resp.Private, unwritten)...)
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

	// With no write-only revision above 0, data was just refreshed from the Secret, so it
	// is no longer data that was never written.
	if !secretV1RevisionSet(state) {
		unwritten, diags := secretDataUnwritten(ctx, req.Private)
		resp.Diagnostics.Append(diags...)
		if unwritten {
			resp.Diagnostics.Append(secretSetDataUnwritten(ctx, resp.Private, false)...)
		}
	}
}

// Update implements [resource.Resource].
//
// The JSON Patch holds what SDKv2's Update sent (secretV1PatchOps). When that is nothing and
// SDKv2 would not have run its Update at all, no PATCH is sent and the Secret is read instead.
// State is the plan with the server-assigned values filled in.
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

	dataSuppressed, diags := secretWriteOnlyRevisionSet(ctx, req.Config, req.State)
	resp.Diagnostics.Append(diags...)
	stateDataUnwritten, diags := secretDataUnwritten(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ops, dataSource := secretV1PatchOps(secretV1PatchInput{
		State:              state,
		Plan:               plan,
		DataWO:             config.DataWO,
		BinaryDataWO:       config.BinaryDataWO,
		DataSuppressed:     dataSuppressed,
		StateDataUnwritten: stateDataUnwritten,
	})

	var out *v1.Secret
	if len(ops) == 0 && !secretWaitForTokenChanged(state, plan) {
		// Nothing changes in the Secret, and SDKv2 planned no update either (timeouts, null
		// against {}, generate_name "" against null): read it instead of sending a PATCH that
		// SDKv2 never sent.
		out, err = conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			// SDKv2 reads the Secret after its Update too; its message is the summary.
			resp.Diagnostics.AddError(err.Error(), "Failed to read the Secret.")
			return
		}
	} else {
		// A change of wait_for_service_account_token alone is an update SDKv2 planned too: its
		// Update then sent a PATCH with no operations ("[]"), which changes nothing in the
		// Secret. It is sent the same way here.
		patch, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("failed to marshal patch", fmt.Sprintf("Failed to marshal update operations: %s", err))
			return
		}
		tflog.Info(ctx, "Updating secret", map[string]any{"namespace": namespace, "name": name})
		out, err = conn.CoreV1().Secrets(namespace).Patch(ctx, name, k8stypes.JSONPatchType, patch, metav1.PatchOptions{})
		if err != nil {
			// SDKv2's message, as the summary (see Create).
			resp.Diagnostics.AddError(fmt.Sprintf("Failed to update secret: %s", err), "Failed to update the Secret.")
			// SDKv2 keeps the planned values in state when its Update fails (it is not
			// partial), so the same configuration plans nothing more, for example a
			// write-only revision whose write an immutable Secret refused. The values only
			// the API knows stay as they were.
			failed := plan
			failed.Metadata = []common.NamespacedMetadataModel{plan.Metadata[0]}
			secretKeepPriorWhereUnknown(&failed, state)
			resp.Diagnostics.Append(resp.State.Set(ctx, &failed)...)
			unwritten := secretDataUnwrittenAfterApply(stateDataUnwritten, state.Data, failed, dataSource, false)
			resp.Diagnostics.Append(secretSetDataUnwritten(ctx, resp.Private, unwritten)...)
			return
		}
	}

	plan.ID = types.StringValue(kubernetes.BuildId(out.ObjectMeta))
	common.PopulateNamespacedMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	dataRead := plan.Data.IsUnknown()
	if dataRead {
		// data omitted, and SDKv2's Read stored the Secret's keys after this update
		// (secretOmittedDataRefreshedByApply): the same refresh, from the PATCH response.
		read := plan
		metaFilters := meta.(kubernetes.MetadataFilters)
		resp.Diagnostics.Append(flattenSecretV1(ctx, out, &read, metaFilters.GetIgnoreAnnotations(), metaFilters.GetIgnoreLabels())...)
		if resp.Diagnostics.HasError() {
			return
		}
		plan.Data = read.Data
		// SDKv2 planned the prior data here, and its apply kept a planned null in place of
		// an empty result (normalizeNullValues), so a Secret left with no data keys stores
		// null when the prior data was null, as SDKv2 did.
		if state.Data.IsNull() && len(plan.Data.Elements()) == 0 {
			plan.Data = types.MapNull(types.StringType)
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, secretV1Identity(out.Namespace, out.Name))...)
	// A data read from the Secret is what SDKv2's Read stored.
	unwritten := !dataRead && secretDataUnwrittenAfterApply(stateDataUnwritten, state.Data, plan, dataSource, true)
	resp.Diagnostics.Append(secretSetDataUnwritten(ctx, resp.Private, unwritten)...)
}

// secretKeepPriorWhereUnknown sets the values of m that are unknown (the API would have set
// them) to their prior value from state. m.Metadata must not share its array with the plan.
func secretKeepPriorWhereUnknown(m *SecretV1Model, prior SecretV1Model) {
	if m.ID.IsUnknown() {
		m.ID = prior.ID
	}
	if m.Data.IsUnknown() {
		m.Data = prior.Data
	}
	if len(m.Metadata) != 1 || len(prior.Metadata) != 1 {
		return
	}
	metadata, priorMetadata := &m.Metadata[0], prior.Metadata[0]
	if metadata.Name.IsUnknown() {
		metadata.Name = priorMetadata.Name
	}
	if metadata.Namespace.IsUnknown() {
		metadata.Namespace = priorMetadata.Namespace
	}
	if metadata.UID.IsUnknown() {
		metadata.UID = priorMetadata.UID
	}
	if metadata.ResourceVersion.IsUnknown() {
		metadata.ResourceVersion = priorMetadata.ResourceVersion
	}
	if metadata.Generation.IsUnknown() {
		metadata.Generation = priorMetadata.Generation
	}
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

// secretDataUnwrittenKey is the private state key that records that data in state was never
// written to the Secret.
//
// SDKv2's DiffSuppressFunc hides data while a write-only revision is above 0, so SDKv2 neither
// wrote a data configured next to a revision nor stored it: its state kept the data it had
// before (null on a Secret created that way). Terraform makes a framework provider plan and
// store a configured data when the prior value is null, so framework state holds that data
// although the Secret does not. While a revision stays above 0, Read does not refresh data,
// so state alone cannot tell this data from data that SDKv2 did write; this key does.
// secretV1PatchOps uses it to rebuild /data from what SDKv2 had in state, so a write-only
// rotation does not write the never-written data.
//
// The same holds after switching from data_wo back to data in one apply: SDKv2 hid the data
// diff (the stored revision still counted), emptied the text keys and its Read stored none,
// while the framework stores the configured (or prior) data. The key then stays set until a
// data is written or Read refreshes data, so an apply that does not refresh (-refresh=false)
// does not send that data again where SDKv2 had none to send.
const secretDataUnwrittenKey = "data_unwritten"

// secretPrivateStateReader is the part of req.Private the helpers read.
type secretPrivateStateReader interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

// secretPrivateStateWriter is the part of resp.Private the helpers write.
type secretPrivateStateWriter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// secretDataUnwritten reports whether private state records that data in state was never
// written to the Secret (see secretDataUnwrittenKey).
func secretDataUnwritten(ctx context.Context, private secretPrivateStateReader) (bool, diag.Diagnostics) {
	value, diags := private.GetKey(ctx, secretDataUnwrittenKey)
	return string(value) == "true", diags
}

// secretSetDataUnwritten records (or clears) secretDataUnwrittenKey.
func secretSetDataUnwritten(ctx context.Context, private secretPrivateStateWriter, unwritten bool) diag.Diagnostics {
	if !unwritten {
		// A nil value removes the key.
		return private.SetKey(ctx, secretDataUnwrittenKey, nil)
	}
	return private.SetKey(ctx, secretDataUnwrittenKey, []byte("true"))
}

// secretDataUnwrittenAfterApply says whether the data stored by this Create or Update is data
// SDKv2 would not have in state, where SDKv2 had none (see secretDataUnwrittenKey).
// priorUnwritten and prior are the key and data before the apply (false and null on Create);
// stored is what the apply stores, with a data read from the Secret already filled in (the
// caller passes false for that case itself); source is the branch that built the text keys of
// /data (secretDataFromPlan on Create, which sends the planned data); applied is false when
// the PATCH failed.
//
//   - With a write-only revision above 0 after the apply, SDKv2 keeps the data it had before
//     the apply, while the framework stores the planned data. The plan keeps a non-null prior
//     data (secretDataPlanModifier), so the two differ only when the prior data was already
//     unwritten, or was empty and the plan holds the configured data.
//   - Otherwise, when this apply wrote the planned data (or, on a failed PATCH, SDKv2 stored
//     the configured data it planned), SDKv2 holds the same data.
//   - On a failed PATCH SDKv2 kept the data it planned, which is its prior data here.
//   - Otherwise SDKv2's Read stored the Secret's text keys after the PATCH. A changed
//     data_wo_revision going to 0 (switching from data_wo to data) wrote no text keys, since
//     data_wo cannot be configured next to data; with the key set, the data SDKv2 had and
//     sent again was none. Either way SDKv2 stored no data, so the key stays set until a data
//     is written or Read refreshes data.
func secretDataUnwrittenAfterApply(priorUnwritten bool, prior types.Map, stored SecretV1Model, source secretDataSource, applied bool) bool {
	if len(secretStringMap(stored.Data)) == 0 {
		return false
	}
	switch {
	case secretV1RevisionSet(stored):
		return priorUnwritten || len(secretStringMap(prior)) == 0
	case source == secretDataFromPlan:
		return false
	case !applied:
		return priorUnwritten || len(secretStringMap(prior)) == 0
	default:
		return priorUnwritten || source == secretDataFromWriteOnly
	}
}

// secretV1RevisionSet reports whether data_wo_revision or binary_data_wo_revision is above 0
// in m. SDKv2's Read returns before data and binary_data then, and its Create ignores data.
// A null revision counts as 0, as d.Get returned it.
func secretV1RevisionSet(m SecretV1Model) bool {
	return m.DataWORevision.ValueInt64() > 0 || m.BinaryDataWORevision.ValueInt64() > 0
}

// secretRevisionChanged is SDKv2's d.HasChange for a write-only revision. SDKv2 reads a null
// revision as 0, so null and 0 are the same revision (the plan stores 0 once a revision is
// removed).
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

// expandSecretV1 builds the Secret that SDKv2's Create sent, from the plan and the write-only
// maps in the configuration (dataWO, binaryDataWO).
//
//   - data_wo_revision >= 1 sends data_wo as stringData; otherwise data is sent, unless
//     binary_data_wo_revision is above 0: SDKv2's DiffSuppressFunc then hid data, so its
//     Create read no data and the configured data never reached the Secret.
//   - binary_data_wo_revision >= 1 sends binary_data_wo, leaving out values that are not valid
//     base64 (SDKv2 skipped them without an error); otherwise binary_data is sent, and a value
//     that is not valid base64 fails the create before any request, as in SDKv2.
//   - A write-only map is sent only when it is known and not null; a write-only map without
//     its revision is never sent.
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
	} else if plan.BinaryDataWORevision.ValueInt64() <= 0 {
		if values := secretStringMap(plan.Data); len(values) > 0 {
			secret.StringData = values
		}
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

// flattenSecretV1 sets in m what SDKv2's Read set from the Secret: metadata (filtered as
// SDKv2 filtered it), type, immutable, and, unless a write-only revision is above 0 in m,
// data and binary_data.
//
//   - While a revision is above 0 SDKv2 returned before data and binary_data, so both keep
//     the value in m. An unknown data (created with data omitted) becomes null: SDKv2 never
//     set it.
//   - binary_data is refreshed only when m already holds a binary_data value (d.GetOk): each
//     of its keys takes the Secret's value, base64 encoded ("" when the key is missing from the
//     Secret), and those keys are left out of data. A binary_data that is null or {} is kept.
//   - data holds every other key of the Secret, {} when there is none; it is never null after
//     a refresh, as in SDKv2.
//   - A null value inside data or binary_data was never seen by SDKv2 (its shim drops the
//     key) and never reaches the Secret, so it is kept as null, which keeps the plan for such a
//     configuration empty. If the Secret does hold that key, data takes the Secret's value,
//     as SDKv2's data did, and binary_data keeps the null.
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
				// Not one of SDKv2's binary_data keys: kept null, and a live value
				// under this key stays in data.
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

// secretV1PatchInput is what SDKv2's Update looked at, in framework terms.
type secretV1PatchInput struct {
	State SecretV1Model
	Plan  SecretV1Model
	// DataWO and BinaryDataWO are the write-only maps from the configuration.
	DataWO       types.Map
	BinaryDataWO types.Map
	// DataSuppressed is true when SDKv2's DiffSuppressFunc hid data in this plan
	// (secretWriteOnlyRevisionSet on the configuration and the prior state).
	DataSuppressed bool
	// StateDataUnwritten is secretDataUnwritten from the prior private state.
	StateDataUnwritten bool
}

// secretDataSource says which of SDKv2's Update branches built the text keys of /data
// (secretV1PatchOps). It is reported even when /data is not sent.
type secretDataSource int

const (
	// secretDataFromWriteOnly: a changed data_wo_revision; the text keys are data_wo's.
	secretDataFromWriteOnly secretDataSource = iota
	// secretDataFromPlan: SDKv2's d.HasChange("data"); the text keys are the planned data.
	secretDataFromPlan
	// secretDataFromState: the data SDKv2 had in state, sent again.
	secretDataFromState
)

// secretV1PatchOps builds the JSON Patch operations SDKv2's Update sent, in the same order:
// metadata, /data, /immutable. Each part is sent only when SDKv2's d.HasChange saw a change,
// so an update that changes nothing in the Secret (timeouts, wait_for_service_account_token,
// null against {}, generate_name "" against null) returns no operations. It also returns the
// branch that built the text keys of /data.
//
// /data is replaced as a whole whenever a write-only revision, data or binary_data changed:
//
//   - data part: a changed data_wo_revision sends data_wo alone (nothing when data_wo is not
//     configured, which empties the text keys); else a changed data sends the planned data;
//     else the data SDKv2 had in state is sent again. data changed only when SDKv2 saw it:
//     not while DiffSuppressFunc hid it, not between null and {}, and not when the plan holds
//     an unknown data (data omitted, so SDKv2's HasChange saw none; see
//     secretOmittedDataRefreshedByApply). The data SDKv2 had in state is none when
//     StateDataUnwritten is set: then a configured data that is not empty is a change, as it
//     was for SDKv2, even when it equals the data in framework state.
//   - binary part, merged over the data part: a changed binary_data_wo_revision sends the
//     valid base64 values of binary_data_wo; else binary_data is sent as it is. An invalid
//     base64 binary_data value is not checked here: the API rejects it, as with SDKv2.
//
// Revisions compare null and 0 as equal, and maps compare null, {} and null values as SDKv2
// did (secretStringMap), so a state-only change of these sends nothing.
func secretV1PatchOps(in secretV1PatchInput) (kubernetes.PatchOperations, secretDataSource) {
	ops := common.MetadataPatchOps("/metadata/", in.State.Metadata[0].MetadataModel, in.Plan.Metadata[0].MetadataModel)

	newData := map[string]any{}
	updateData := false

	// The data SDKv2 had in state.
	sdkStateData := in.State.Data
	if in.StateDataUnwritten {
		sdkStateData = types.MapNull(types.StringType)
	}

	var source secretDataSource
	switch {
	case secretRevisionChanged(in.State.DataWORevision, in.Plan.DataWORevision):
		updateData = true
		source = secretDataFromWriteOnly
		if values, ok := secretWriteOnlyMap(in.DataWO); ok {
			for k, v := range values {
				newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
		}
	case !in.DataSuppressed && !in.Plan.Data.IsUnknown() && !secretStringMapsEqual(sdkStateData, in.Plan.Data):
		updateData = true
		source = secretDataFromPlan
		for k, v := range secretStringMap(in.Plan.Data) {
			newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
	default:
		// SDKv2's d.GetOk("data"): with no change it is the data SDKv2 had in state, which
		// equals the plan unless DiffSuppressFunc hid a configured data.
		source = secretDataFromState
		for k, v := range secretStringMap(sdkStateData) {
			newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
	}

	switch {
	case secretRevisionChanged(in.State.BinaryDataWORevision, in.Plan.BinaryDataWORevision):
		updateData = true
		if values, ok := secretWriteOnlyMap(in.BinaryDataWO); ok {
			for k, v := range secretDecodeValidBase64(values) {
				newData[k] = base64.StdEncoding.EncodeToString(v)
			}
		}
	case !secretStringMapsEqual(in.State.BinaryData, in.Plan.BinaryData):
		updateData = true
		for k, v := range secretStringMap(in.Plan.BinaryData) {
			newData[k] = v
		}
	default:
		for k, v := range secretStringMap(in.Plan.BinaryData) {
			newData[k] = v
		}
	}

	if updateData {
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

	return ops, source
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
