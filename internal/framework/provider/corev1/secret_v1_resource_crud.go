// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/base64"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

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

// secretDataUnwrittenAfterApply says whether data stored by this Create or Update is data
// SDKv2 would not have in state (see secretDataUnwrittenKey). priorUnwritten and prior are the
// key and data before the apply (false and null on Create); planned is the applied plan.
//
//   - With no write-only revision above 0 after the apply, SDKv2's Read refreshes data from the
//     Secret, so the key no longer applies.
//   - Otherwise SDKv2 keeps the data it had before the apply, while the framework stores the
//     planned data. The plan keeps a non-null prior data (secretDataPlanModifier), so the two
//     differ only when the prior data was already unwritten, or was empty and the plan holds
//     the configured data.
func secretDataUnwrittenAfterApply(priorUnwritten bool, prior types.Map, planned SecretV1Model) bool {
	if !secretV1RevisionSet(planned) || len(secretStringMap(planned.Data)) == 0 {
		return false
	}
	return priorUnwritten || len(secretStringMap(prior)) == 0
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

// secretV1PatchOps builds the JSON Patch operations SDKv2's Update sent, in the same order:
// metadata, /data, /immutable. Each part is sent only when SDKv2's d.HasChange saw a change,
// so an update that changes nothing in the Secret (timeouts, wait_for_service_account_token,
// null against {}, generate_name "" against null) returns no operations.
//
// /data is replaced as a whole whenever a write-only revision, data or binary_data changed:
//
//   - data part: a changed data_wo_revision sends data_wo alone (nothing when data_wo is not
//     configured, which empties the text keys); else a changed data sends the planned data;
//     else the data SDKv2 had in state is sent again. data changed only when SDKv2 saw it:
//     not while DiffSuppressFunc hid it, and not between null and {}. The data SDKv2 had in
//     state is none when StateDataUnwritten is set.
//   - binary part, merged over the data part: a changed binary_data_wo_revision sends the
//     valid base64 values of binary_data_wo; else binary_data is sent as it is. An invalid
//     base64 binary_data value is not checked here: the API rejects it, as with SDKv2.
//
// Revisions compare null and 0 as equal, and maps compare null, {} and null values as SDKv2
// did (secretStringMap), so a state-only change of these sends nothing.
func secretV1PatchOps(in secretV1PatchInput) kubernetes.PatchOperations {
	ops := common.MetadataPatchOps("/metadata/", in.State.Metadata[0].MetadataModel, in.Plan.Metadata[0].MetadataModel)

	newData := map[string]any{}
	updateData := false

	switch {
	case secretRevisionChanged(in.State.DataWORevision, in.Plan.DataWORevision):
		updateData = true
		if values, ok := secretWriteOnlyMap(in.DataWO); ok {
			for k, v := range values {
				newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
		}
	case !in.DataSuppressed && !secretStringMapsEqual(in.State.Data, in.Plan.Data):
		updateData = true
		for k, v := range secretStringMap(in.Plan.Data) {
			newData[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
	case !in.StateDataUnwritten:
		// SDKv2's d.GetOk("data"): with no change it is the data SDKv2 had in state, which
		// equals the plan unless DiffSuppressFunc hid a configured data.
		for k, v := range secretStringMap(in.State.Data) {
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
