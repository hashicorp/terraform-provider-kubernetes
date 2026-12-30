// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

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

// secretV1DataTimeout bounds each operation. The Kubernetes client sets no timeout of its own.
const secretV1DataTimeout = 20 * time.Minute

// Create implements [resource.Resource].
func (r *SecretV1Data) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	ctx, cancel := context.WithTimeout(ctx, secretV1DataTimeout)
	defer cancel()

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

	resp.Diagnostics.Append(secretV1DataCheckExists(ctx, conn, namespace, name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(secretV1DataApply(ctx, conn, namespace, name, secretV1DataExpandData(plan.Data), plan.FieldManager, plan.Force)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Store the plan, not the API response: data is not computed, so state must equal the plan.
	plan.ID = types.StringValue(kubernetes.BuildId(metav1.ObjectMeta{Name: name, Namespace: namespace}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read implements [resource.Resource].
func (r *SecretV1Data) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, secretV1DataTimeout)
	defer cancel()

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
			// Keep the resource in state: a planned create would fail, because the Secret must
			// already exist.
			resp.Diagnostics.AddWarning(
				"Secret deleted",
				fmt.Sprintf("The underlying secret %q has been deleted. You should recreate the underlying secret, or remove it from your configuration.", name),
			)
			// Older provider versions stored data = {} as null. Store {} so it does not plan an update.
			if state.Data.IsNull() {
				state.Data = types.MapValueMust(types.StringType, map[string]attr.Value{})
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			}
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

	data, diags := secretV1DataFilterManaged(out.Data, managed, state.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Data = data

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update implements [resource.Resource].
func (r *SecretV1Data) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	ctx, cancel := context.WithTimeout(ctx, secretV1DataTimeout)
	defer cancel()

	var plan, state SecretV1DataModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Skip the apply when it would send the same request as the last one. Such an update only
	// records {}, null entries or an omitted force in state, so it must not write to the Secret.
	unchanged := secretV1DataEquivalent(plan.Data, state.Data) &&
		plan.FieldManager.Equal(state.FieldManager) &&
		plan.Force.ValueBool() == state.Force.ValueBool()
	if !unchanged {
		meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
		conn, err := meta.MainClientset()
		if err != nil {
			resp.Diagnostics.AddError("kubernetes client error", err.Error())
			return
		}

		name := plan.Metadata[0].Name.ValueString()
		namespace := plan.Metadata[0].Namespace.ValueString()
		resp.Diagnostics.Append(secretV1DataCheckExists(ctx, conn, namespace, name)...)
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(secretV1DataApply(ctx, conn, namespace, name, secretV1DataExpandData(plan.Data), plan.FieldManager, plan.Force)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete implements [resource.Resource]. The Secret itself is never deleted: applying an empty data
// map releases only the keys this field manager owns.
func (r *SecretV1Data) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	ctx, cancel := context.WithTimeout(ctx, secretV1DataTimeout)
	defer cancel()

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
	if _, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return
		}
		// Fail and keep the resource in state, because its keys may still be in the Secret.
		resp.Diagnostics.AddError(fmt.Sprintf("Have got the following error while validating the existence of the Secret %q: %v", name, err), "")
		return
	}

	resp.Diagnostics.Append(secretV1DataApply(ctx, conn, namespace, name, map[string][]byte{}, state.FieldManager, state.Force)...)
}

// secretV1DataCheckExists returns an error unless the Secret exists. A server-side apply would
// otherwise create it.
func secretV1DataCheckExists(ctx context.Context, conn k8sclient.Interface, namespace, name string) diag.Diagnostics {
	var diags diag.Diagnostics

	_, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return diags
	}
	if apierrors.IsNotFound(err) {
		diags.AddError(fmt.Sprintf("The Secret %q does not exist", name), "")
		return diags
	}
	diags.AddError(fmt.Sprintf("Have got the following error while validating the existence of the Secret %q: %v", name, err), "")
	return diags
}

// secretV1DataApply server-side applies data under fieldManager. Keys this manager owned that are
// not in data are released; no other field of the Secret is touched.
func secretV1DataApply(ctx context.Context, conn k8sclient.Interface, namespace, name string, data map[string][]byte, fieldManager types.String, force types.Bool) diag.Diagnostics {
	var diags diag.Diagnostics

	patch := unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]any{
				"name":      name,
				"namespace": namespace,
			},
			// The JSON encoder base64-encodes the []byte values.
			"data": data,
		},
	}
	patchBytes, err := patch.MarshalJSON()
	if err != nil {
		diags.AddError(err.Error(), "")
		return diags
	}

	_, err = conn.CoreV1().Secrets(namespace).Patch(ctx, name, k8stypes.ApplyPatchType, patchBytes, metav1.PatchOptions{
		FieldManager: fieldManager.ValueString(),
		Force:        ptr.To(force.ValueBool()),
	})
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

// secretV1DataExpandData converts data to the bytes sent to the API, leaving out null entries. The
// result is never nil, so data = {} still sends an empty map, which releases this manager's keys.
func secretV1DataExpandData(m types.Map) map[string][]byte {
	out := make(map[string][]byte, len(m.Elements()))
	for k, v := range m.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		out[k] = []byte(s.ValueString())
	}
	return out
}

// secretV1DataManagedKeys returns the data keys manager owns, in field-set form ("f:<key>"). If
// several managedFields entries share that name, the last one that owns data keys wins; they are
// not merged.
func secretV1DataManagedKeys(managedFields []metav1.ManagedFieldsEntry, manager string) (map[string]any, error) {
	var data map[string]any
	for _, m := range managedFields {
		if m.Manager != manager || m.FieldsV1 == nil {
			continue
		}
		var mm map[string]any
		if err := json.Unmarshal(m.FieldsV1.GetRawBytes(), &mm); err != nil {
			return nil, err
		}
		if l, ok := mm["f:data"].(map[string]any); ok {
			data = l
		}
	}
	return data, nil
}

// secretV1DataFilterManaged selects the live keys to store in state: those this field manager owns
// and those prior state holds with a value. Other clients' keys are left out, so they never show
// as drift.
func secretV1DataFilterManaged(live map[string][]byte, managed map[string]any, prior types.Map) (types.Map, diag.Diagnostics) {
	priorElems := prior.Elements()

	elems := make(map[string]attr.Value, len(live))
	for k, v := range live {
		_, isManaged := managed["f:"+k]
		priorValue, inPrior := priorElems[k]
		if isManaged || (inPrior && !priorValue.IsNull()) {
			elems[k] = types.StringValue(string(v))
		}
	}

	// Keep configured null entries this manager does not own; dropping them would plan an update
	// on every run.
	for k, priorValue := range priorElems {
		if _, kept := elems[k]; !kept && priorValue.IsNull() {
			elems[k] = types.StringNull()
		}
	}
	return types.MapValue(types.StringType, elems)
}

// secretV1DataEquivalent reports whether two data maps send the same request: null equals {}, and
// null entries are ignored.
func secretV1DataEquivalent(a, b types.Map) bool {
	return maps.EqualFunc(secretV1DataExpandData(a), secretV1DataExpandData(b), bytes.Equal)
}
