// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8stypes "k8s.io/apimachinery/pkg/types"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"

	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

const configMapV1DataTimeout = 20 * time.Minute

func (r *ConfigMapV1Data) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	ctx, cancel := context.WithTimeout(ctx, configMapV1DataTimeout)
	defer cancel()

	var plan ConfigMapV1DataModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}

	namespace, name := plan.Metadata[0].Namespace.ValueString(), plan.Metadata[0].Name.ValueString()
	resp.Diagnostics.Append(configMapV1DataCheckExists(ctx, conn, namespace, name)...)
	if resp.Diagnostics.HasError() {
		return
	}

	data, diags := configMapExpandStringMap(ctx, plan.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(configMapV1DataApply(ctx, conn, namespace, name, data,
		plan.FieldManager.ValueString(), plan.Force.ValueBool())...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Store the plan rather than the API response so keys owned by other managers stay out
	// of state and configured null entries are preserved.
	plan.ID = types.StringValue(kubernetes.BuildId(metav1.ObjectMeta{Namespace: namespace, Name: name}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ConfigMapV1Data) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, configMapV1DataTimeout)
	defer cancel()

	var state ConfigMapV1DataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	namespace, name, err := parseConfigMapID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid resource ID", err.Error())
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}

	cfgMap, err := conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// Keep the resource in state since a planned create would fail with "does not exist";
			// normalize a null data map to empty.
			resp.Diagnostics.AddWarning("ConfigMap deleted",
				fmt.Sprintf("The underlying configmap %q has been deleted. You should recreate the underlying configmap, or remove it from your configuration.", name))
			if state.Data.IsNull() {
				state.Data = types.MapValueMust(types.StringType, map[string]attr.Value{})
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			}
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read ConfigMap %q in namespace %q", name, namespace), err.Error())
		return
	}

	managed, err := configMapV1DataManagedKeys(cfgMap.GetManagedFields(), state.FieldManager.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read ConfigMap managed fields", err.Error())
		return
	}

	data, diags := configMapV1DataFilterManaged(cfgMap.Data, managed, state.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Data = data

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ConfigMapV1Data) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	ctx, cancel := context.WithTimeout(ctx, configMapV1DataTimeout)
	defer cancel()

	var plan, state ConfigMapV1DataModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}

	namespace, name := plan.Metadata[0].Namespace.ValueString(), plan.Metadata[0].Name.ValueString()
	resp.Diagnostics.Append(configMapV1DataCheckExists(ctx, conn, namespace, name)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Apply only when effective data or field_manager changes, or when force is enabled
	// (to reclaim keys under -refresh=false).
	forceEnabled := plan.Force.ValueBool() && !state.Force.ValueBool()
	if !configMapMapsEquivalent(state.Data, plan.Data) || !state.FieldManager.Equal(plan.FieldManager) || forceEnabled {
		data, diags := configMapExpandStringMap(ctx, plan.Data)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(configMapV1DataApply(ctx, conn, namespace, name, data,
			plan.FieldManager.ValueString(), plan.Force.ValueBool())...)
		if resp.Diagnostics.HasError() {
			return
		}
	} else {
		tflog.Debug(ctx, "ConfigMap data unchanged, skipping apply", map[string]any{"name": name, "namespace": namespace})
	}

	plan.ID = types.StringValue(kubernetes.BuildId(metav1.ObjectMeta{Namespace: namespace, Name: name}))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ConfigMapV1Data) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	ctx, cancel := context.WithTimeout(ctx, configMapV1DataTimeout)
	defer cancel()

	var state ConfigMapV1DataModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client error", err.Error())
		return
	}

	namespace, name := state.Metadata[0].Namespace.ValueString(), state.Metadata[0].Name.ValueString()
	if _, err := conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			tflog.Warn(ctx, "ConfigMap no longer exists, nothing to release", map[string]any{
				"name": name, "namespace": namespace,
			})
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read ConfigMap %q in namespace %q", name, namespace), err.Error())
		return
	}

	// Apply an empty data map to release only this field manager's ownership; keys co-owned
	// by other managers survive.
	resp.Diagnostics.Append(configMapV1DataApply(ctx, conn, namespace, name, map[string]string{},
		state.FieldManager.ValueString(), state.Force.ValueBool())...)
}

func configMapV1DataCheckExists(ctx context.Context, conn k8sclient.Interface, namespace, name string) diag.Diagnostics {
	var diags diag.Diagnostics
	_, err := conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return diags
	}
	if apierrors.IsNotFound(err) {
		diags.AddError(fmt.Sprintf("The ConfigMap %q does not exist", name), "")
		return diags
	}
	diags.AddError(fmt.Sprintf("Have got the following error while validating the existence of the ConfigMap %q: %v", name, err), "")
	return diags
}

func configMapV1DataApply(ctx context.Context, conn k8sclient.Interface, namespace, name string, data map[string]string, fieldManager string, force bool) diag.Diagnostics {
	var diags diag.Diagnostics

	body := make(map[string]any, len(data))
	for k, v := range data {
		body[k] = v
	}
	patch := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": configMapAPIVersion,
		"kind":       configMapKind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"data": body,
	}}
	patchBytes, err := patch.MarshalJSON()
	if err != nil {
		diags.AddError("Failed to marshal ConfigMap apply patch", err.Error())
		return diags
	}

	tflog.Info(ctx, "Applying ConfigMap data", map[string]any{
		"name": name, "namespace": namespace, "field_manager": fieldManager, "force": force,
	})
	_, err = conn.CoreV1().ConfigMaps(namespace).Patch(ctx, name, k8stypes.ApplyPatchType, patchBytes, metav1.PatchOptions{
		FieldManager: fieldManager,
		Force:        ptr.To(force),
	})
	if err != nil {
		if apierrors.IsConflict(err) {
			diags.AddError("Field manager conflict",
				fmt.Sprintf(`Another client is managing a field Terraform tried to update. Set "force" to true to override: %v`, err))
			return diags
		}
		diags.AddError(fmt.Sprintf("Failed to apply data to ConfigMap %q in namespace %q", name, namespace), err.Error())
	}
	return diags
}

// configMapV1DataManagedKeys returns the "f:data" field entries owned by manager (keyed as "f:<key>").
func configMapV1DataManagedKeys(managedFields []metav1.ManagedFieldsEntry, manager string) (map[string]any, error) {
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

// configMapV1DataFilterManaged filters live ConfigMap data down to keys owned by this
// field manager or previously managed as non-null values in state, while preserving
// prior null entries not owned by this manager so they do not drift.
func configMapV1DataFilterManaged(live map[string]string, managed map[string]any, prior types.Map) (types.Map, diag.Diagnostics) {
	priorElems := map[string]attr.Value{}
	if !prior.IsNull() && !prior.IsUnknown() {
		priorElems = prior.Elements()
	}

	result := make(map[string]attr.Value, len(live))
	for k, v := range live {
		_, isManaged := managed["f:"+k]
		priorVal, inPrior := priorElems[k]
		wasManagedInState := inPrior && !priorVal.IsNull()

		if isManaged || wasManagedInState {
			result[k] = types.StringValue(v)
		}
	}

	// Retain configured null entries (e.g. key = null) that were not read above;
	// dropping them from state would cause a perpetual diff on every plan.
	for k, priorVal := range priorElems {
		if _, exists := result[k]; !exists && priorVal.IsNull() {
			result[k] = types.StringNull()
		}
	}

	return types.MapValue(types.StringType, result)
}
