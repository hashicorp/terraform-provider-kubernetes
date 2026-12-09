// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8stypes "k8s.io/apimachinery/pkg/types"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

// Create implements [resource.Resource]. As in SDKv2, it applies the configured data to a
// Secret that must already exist; on any error nothing is stored, so the next plan is a create
// again. State is set from the plan: SDKv2 ended with a Read, but data is Required and not
// Computed, so the Framework must store exactly what was planned.
func (r *SecretV1Data) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan SecretV1DataModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := plan.Metadata[0].Name.ValueString()
	namespace := plan.Metadata[0].Namespace.ValueString()

	resp.Diagnostics.Append(secretV1DataApply(ctx, conn, name, namespace, secretV1DataExpandData(plan.Data), plan.FieldManager, plan.Force, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(kubernetes.BuildId(metav1.ObjectMeta{Name: name, Namespace: namespace}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read implements [resource.Resource]. It reads the Secret named by the stored ID and keeps,
// of its data, only the keys this field manager owns or the state holds (SDKv2's filter, in
// secretV1DataFlattenData). Only data is refreshed; SDKv2 set nothing else in Read.
//
// When the Secret does not exist, Read warns and keeps the prior state unchanged, as SDKv2
// did: it does not remove the resource. The type declares no identity, so there is none to set.
func (r *SecretV1Data) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state SecretV1DataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(err.Error(), "")
		return
	}

	out, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			resp.Diagnostics.AddWarning(
				"Secret deleted",
				fmt.Sprintf("The underlying secret %q has been deleted. You should recreate the underlying secret, or remove it from your configuration.", name),
			)
			return
		}
		resp.Diagnostics.AddError(err.Error(), "")
		return
	}

	managed, err := secretV1DataManagedKeys(out.GetManagedFields(), state.FieldManager.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(err.Error(), "")
		return
	}

	data, diags := secretV1DataFlattenData(out.Data, managed, state.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Data = data

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update implements [resource.Resource]. SDKv2 re-applied the whole data map under the planned
// field manager and force on every update. The only change is that nothing is sent when the
// apply would be the same as the last one: the data maps are equivalent (null and {} are equal,
// null elements ignored) and field_manager and force are unchanged. That is the one-time null ->
// {} data update after an upgrade without a refresh, which SDKv2 never planned, so it must not
// write. No GET is made in that case either: state is the plan, and nothing in it comes from the
// Secret. Metadata changes are replacements, so the planned name and namespace equal the stored
// ones.
func (r *SecretV1Data) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state SecretV1DataModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	unchanged := secretV1DataEquivalent(plan.Data, state.Data) &&
		plan.FieldManager.Equal(state.FieldManager) &&
		plan.Force.Equal(state.Force)
	if !unchanged {
		meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
		conn, err := meta.MainClientset()
		if err != nil {
			resp.Diagnostics.AddError("kubernetes client error", err.Error())
			return
		}

		name := plan.Metadata[0].Name.ValueString()
		namespace := plan.Metadata[0].Namespace.ValueString()
		resp.Diagnostics.Append(secretV1DataApply(ctx, conn, name, namespace, secretV1DataExpandData(plan.Data), plan.FieldManager, plan.Force, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete implements [resource.Resource]. As in SDKv2, it applies an empty data map under the
// stored field manager and force, which releases every key the manager owns and leaves the
// Secret in place. SDKv2 has no timeouts and no wait for this type: nothing is deleted.
func (r *SecretV1Data) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state SecretV1DataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.Metadata[0].Name.ValueString()
	namespace := state.Metadata[0].Namespace.ValueString()
	resp.Diagnostics.Append(secretV1DataApply(ctx, conn, name, namespace, map[string][]byte{}, state.FieldManager, state.Force, true)...)
}

// secretV1DataApply is SDKv2's resourceKubernetesSecretV1DataUpdate without its final Read:
// check that the Secret exists, then server-side apply data under fieldManager and force.
// Messages are SDKv2's.
//
// deleting is SDKv2's d.Id() == "" (only Delete passes true): when the GET fails for any
// reason, SDKv2 returned without error and destroy succeeded, so the resource leaves state.
// That is kept for parity, including for errors other than NotFound.
func secretV1DataApply(ctx context.Context, conn k8sclient.Interface, name, namespace string, data map[string][]byte, fieldManager types.String, force types.Bool, deleting bool) diag.Diagnostics {
	var diags diag.Diagnostics

	_, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if deleting {
			// If we are deleting then there is nothing to do if the resource is gone.
			return diags
		}
		if apierrors.IsNotFound(err) {
			diags.AddError(fmt.Sprintf("The Secret %q does not exist", name), "")
			return diags
		}
		diags.AddError(fmt.Sprintf("Have got the following error while validating the existence of the Secret %q: %v", name, err), "")
		return diags
	}

	patch, err := secretV1DataApplyPatch(name, namespace, data)
	if err != nil {
		diags.AddError(err.Error(), "")
		return diags
	}

	_, err = conn.CoreV1().Secrets(namespace).Patch(ctx, name, k8stypes.ApplyPatchType, patch, secretV1DataApplyOptions(fieldManager, force))
	if err != nil {
		if apierrors.IsConflict(err) {
			diags.AddError(
				"Field manager conflict",
				fmt.Sprintf("Another client is managing a field Terraform tried to update. Set 'force' to true to override: %v", err),
			)
			return diags
		}
		diags.AddError(err.Error(), "")
	}
	return diags
}

// secretV1DataExpandData converts the data map into the bytes sent to the API. Null elements
// are skipped (never ValueString() into ""), as SDKv2's d.Get dropped them, so `key = null`
// sends nothing for that key. Unknown elements cannot reach apply and are skipped too.
//
// The result is never nil: SDKv2 always sent a "data" object, and destroy relies on an empty
// one to release this field manager's keys. A null or unknown map gives an empty map.
func secretV1DataExpandData(m types.Map) map[string][]byte {
	out := make(map[string][]byte, len(m.Elements()))
	if m.IsNull() || m.IsUnknown() {
		return out
	}
	for k, v := range m.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		out[k] = []byte(s.ValueString())
	}
	return out
}

// secretV1DataApplyPatch builds the server-side apply body SDKv2 sent: apiVersion, kind, the
// Secret's name and namespace, and the data map (base64-encoded by the JSON encoding of []byte).
// The body names no other field, so the apply touches only this field manager's data keys.
// Destroy passes an empty map, which releases every key the manager owns.
func secretV1DataApplyPatch(name, namespace string, data map[string][]byte) ([]byte, error) {
	patch := unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]any{
				"name":      name,
				"namespace": namespace,
			},
			"data": data,
		},
	}
	return patch.MarshalJSON()
}

// secretV1DataApplyOptions returns the apply options SDKv2 sent. An unset force is sent as
// false, as SDKv2's d.Get("force").(bool) did.
func secretV1DataApplyOptions(fieldManager types.String, force types.Bool) metav1.PatchOptions {
	return metav1.PatchOptions{
		FieldManager: fieldManager.ValueString(),
		Force:        ptr.To(force.ValueBool()),
	}
}

// secretV1DataManagedKeys is SDKv2's getManagedSecretData: the "f:data" field set of the
// managedFields entries whose manager is the resource's field_manager, whatever their
// operation (Apply or Update). Keys are in field-set form ("f:<key>").
//
// When several entries share the manager name, the last one listed that has an "f:data" set
// wins; the sets are not merged. Entries without "f:data" do not reset it. This matches
// SDKv2's behaviour (tested by _sameManagerTwoEntries).
//
// An entry with no FieldsV1 is skipped; SDKv2 dereferenced it and would have panicked.
func secretV1DataManagedKeys(managedFields []metav1.ManagedFieldsEntry, manager string) (map[string]any, error) {
	var data map[string]any
	for _, m := range managedFields {
		if m.Manager != manager || m.FieldsV1 == nil {
			continue
		}
		var mm map[string]any
		if err := json.Unmarshal(m.FieldsV1.Raw, &mm); err != nil {
			return nil, err
		}
		if l, ok := mm["f:data"].(map[string]any); ok {
			data = l
		}
	}
	return data, nil
}

// secretV1DataFlattenData is the filter in SDKv2's Read. Of the Secret's data it keeps a key
// only when the field manager owns it (managed, from secretV1DataManagedKeys) or the prior
// state holds it with a value (configured). Keys written by other clients are left out, so they
// never show as drift.
//
// Two differences from SDKv2 are forced by the framework, because data is Required and not
// Computed (see the comment on data in the schema):
//
//   - The result is always a known map, never null, even when nothing is left. SDKv2 stored
//     null there; a refreshed upgrade from that null then plans nothing for data = {}.
//   - A prior element whose value is null (configured `key = null`) is kept as null when the
//     filtered result has no such key, so the next plan is empty. It does not count as
//     configured: SDKv2's state never held it, so a value another client wrote under that key
//     stays filtered out, as in SDKv2.
//
// Use it in Read only. Create and Update store the plan.
func secretV1DataFlattenData(apiData map[string][]byte, managed map[string]any, prior types.Map) (types.Map, diag.Diagnostics) {
	var priorElems map[string]attr.Value
	if !prior.IsNull() && !prior.IsUnknown() {
		priorElems = prior.Elements()
	}

	elems := make(map[string]attr.Value, len(apiData))
	for k, v := range apiData {
		_, isManaged := managed["f:"+k]
		pv, inPrior := priorElems[k]
		isConfigured := inPrior && !pv.IsNull() && !pv.IsUnknown()
		if !isManaged && !isConfigured {
			continue
		}
		elems[k] = types.StringValue(string(v))
	}
	for k, v := range priorElems {
		if _, kept := elems[k]; !kept && v.IsNull() {
			elems[k] = types.StringNull()
		}
	}
	return types.MapValue(types.StringType, elems)
}

// secretV1DataEquivalent reports whether two data maps send the same apply body: null and {}
// are equal, and null elements are ignored because secretV1DataExpandData drops them. State
// written by SDKv2 holds null where the configuration says {} or { key = null }, so the
// one-time data update after the upgrade compares equal. An unknown map is equal only to
// another unknown map. Call it at apply time (Update), where no element can be unknown:
// unknown elements are dropped like null ones.
//
// Equal data alone is not enough to skip the PATCH. SDKv2 applied on every update, so a
// field_manager-only change (the new manager must take ownership of the keys) and a force-only
// change both sent a PATCH. Update may skip it only when the data maps are equivalent and the
// planned field_manager and force equal the prior state. Metadata changes are replacements.
func secretV1DataEquivalent(a, b types.Map) bool {
	if a.IsUnknown() || b.IsUnknown() {
		return a.IsUnknown() && b.IsUnknown()
	}
	ea, eb := secretV1DataExpandData(a), secretV1DataExpandData(b)
	if len(ea) != len(eb) {
		return false
	}
	for k, v := range ea {
		w, ok := eb[k]
		if !ok || string(v) != string(w) {
			return false
		}
	}
	return true
}
