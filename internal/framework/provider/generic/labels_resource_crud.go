// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	"github.com/hashicorp/terraform-provider-kubernetes/util"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/utils/ptr"
)

func (r *Labels) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan LabelsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveLabelsTarget(meta, plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	labels, diags := expandStringMap(ctx, plan.Labels)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	target.apply(ctx, labels, plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(buildID(plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0].Name.ValueString(), plan.Metadata[0].Namespace.ValueString()))
	resp.Diagnostics.Append(setExplicitEmptyNamespace(ctx, resp.Private, plan.Metadata[0].Namespace)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Labels) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state LabelsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// SDKv2 stored an unset namespace as "". Normalise it so a refreshed plan is empty, but
	// keep a "" this provider wrote from an explicit `namespace = ""`, or that config would
	// differ from state on every plan.
	if len(state.Metadata) == 1 && !state.Metadata[0].Namespace.IsNull() && state.Metadata[0].Namespace.ValueString() == "" {
		explicit, diags := req.Private.GetKey(ctx, explicitEmptyNamespaceKey)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if explicit == nil {
			state.Metadata[0].Namespace = types.StringNull()
		}
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.DynamicClient()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	gvk, name, namespace, err := util.ParseResourceID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid kubernetes_labels ID", err.Error())
		return
	}

	mapping, diags := restMapping(meta, gvk)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var client dynamic.ResourceInterface
	if mapping.Scope.Name() == apimeta.RESTScopeNameNamespace {
		if namespace == "" {
			namespace = "default"
		}
		client = conn.Resource(mapping.Resource).Namespace(namespace)
	} else {
		client = conn.Resource(mapping.Resource)
	}

	res, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// As in SDKv2: warn and keep state, rather than removing the resource and
			// planning to label an object that no longer exists.
			resp.Diagnostics.AddWarning("Resource deleted",
				fmt.Sprintf("The underlying resource %q has been deleted. You should recreate the underlying resource, or remove it from your configuration.", name))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read %s %q", gvk.Kind, name), err.Error())
		return
	}

	// Keep only the keys this field manager owns or that are in state; anything else
	// belongs to another client.
	managedLabels, err := getManagedLabels(res.GetManagedFields(), state.FieldManager.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read managed fields", err.Error())
		return
	}
	state.Labels, diags = flattenManagedKeys(ctx, res.GetLabels(), managedLabels, state.Labels)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Labels) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state LabelsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveLabelsTarget(meta, plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	planLabels, diags := expandStringMap(ctx, plan.Labels)
	resp.Diagnostics.Append(diags...)
	stateLabels, diags := expandStringMap(ctx, state.Labels)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Some plans differ from state only in ways SDKv2 never planned: null versus {} for
	// labels, or "" versus null for namespace after an upgrade. They send the same apply, so
	// skip it rather than re-asserting ownership of keys edited since the plan was made.
	changed := !maps.Equal(planLabels, stateLabels) ||
		plan.FieldManager.ValueString() != state.FieldManager.ValueString() ||
		plan.Force.ValueBool() != state.Force.ValueBool()
	if changed {
		target.apply(ctx, planLabels, plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(setExplicitEmptyNamespace(ctx, resp.Private, plan.Metadata[0].Namespace)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Labels) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state LabelsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveLabelsTarget(meta, state.APIVersion.ValueString(), state.Kind.ValueString(), state.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// As in SDKv2, there is nothing to remove when the object cannot be read.
	if _, err := target.client.Get(ctx, target.name, metav1.GetOptions{}); err != nil {
		return
	}

	// Applying an empty labels map gives up every label this field manager owned.
	target.apply(ctx, map[string]string{}, state.FieldManager.ValueString(), state.Force.ValueBool(), &resp.Diagnostics)
}

// labelsTarget is the object whose labels the resource manages.
type labelsTarget struct {
	client     dynamic.ResourceInterface
	apiVersion string
	kind       string
	name       string
	namespace  string
	namespaced bool
}

func resolveLabelsTarget(meta kubernetes.KubeClientsets, apiVersion, kind string, metadata LabelsMetadataModel) (*labelsTarget, diag.Diagnostics) {
	var diags diag.Diagnostics

	conn, err := meta.DynamicClient()
	if err != nil {
		diags.AddError("kubernetes client error", err.Error())
		return nil, diags
	}

	gv, err := k8sschema.ParseGroupVersion(apiVersion)
	if err != nil {
		diags.AddError("Invalid api_version", err.Error())
		return nil, diags
	}

	mapping, mappingDiags := restMapping(meta, gv.WithKind(kind))
	diags.Append(mappingDiags...)
	if diags.HasError() {
		return nil, diags
	}

	t := &labelsTarget{
		apiVersion: apiVersion,
		kind:       kind,
		name:       metadata.Name.ValueString(),
		namespace:  metadata.Namespace.ValueString(),
		namespaced: mapping.Scope.Name() == apimeta.RESTScopeNameNamespace,
	}
	if t.namespaced {
		if t.namespace == "" {
			t.namespace = "default"
		}
		t.client = conn.Resource(mapping.Resource).Namespace(t.namespace)
	} else {
		t.client = conn.Resource(mapping.Resource)
	}
	return t, diags
}

// exists checks that the object is there before patching it, as SDKv2 did: server-side
// apply would otherwise try to create it.
func (t *labelsTarget) exists(ctx context.Context, diags *diag.Diagnostics) bool {
	if _, err := t.client.Get(ctx, t.name, metav1.GetOptions{}); err != nil {
		diags.AddError(fmt.Sprintf("The resource %q does not exist", t.name), err.Error())
		return false
	}
	return true
}

// apply sends a server-side apply patch holding only the labels. Unlike annotations, SDKv2
// always sent the labels map, even when empty, so it is never left out of the patch.
func (t *labelsTarget) apply(ctx context.Context, labels map[string]string, fieldManager string, force bool, diags *diag.Diagnostics) {
	if labels == nil {
		labels = map[string]string{}
	}
	patchmeta := map[string]any{
		"name":   t.name,
		"labels": labels,
	}
	if t.namespaced {
		patchmeta["namespace"] = t.namespace
	}
	patchobj := map[string]any{
		"apiVersion": t.apiVersion,
		"kind":       t.kind,
		"metadata":   patchmeta,
	}

	patchbytes, err := json.Marshal(patchobj)
	if err != nil {
		diags.AddError("Failed to marshal patch", err.Error())
		return
	}

	_, err = t.client.Patch(ctx, t.name, k8stypes.ApplyPatchType, patchbytes, metav1.PatchOptions{
		FieldManager: fieldManager,
		Force:        ptr.To(force),
	})
	if err != nil {
		if apierrors.IsConflict(err) {
			diags.AddError("Field manager conflict",
				fmt.Sprintf(`Another client is managing a field Terraform tried to update. Set "force" to true to override: %v`, err))
			return
		}
		diags.AddError(fmt.Sprintf("Failed to apply labels to %s %q", t.kind, t.name), err.Error())
	}
}

// getManagedLabels reads the field manager metadata to discover which fields we're managing
func getManagedLabels(managedFields []metav1.ManagedFieldsEntry, manager string) (map[string]any, error) {
	var labels map[string]any
	for _, m := range managedFields {
		if m.Manager != manager {
			continue
		}
		var mm map[string]any
		err := json.Unmarshal(m.FieldsV1.GetRawBytes(), &mm)
		if err != nil {
			return nil, err
		}
		if fm, ok := mm["f:metadata"].(map[string]any); ok {
			if l, ok := fm["f:labels"].(map[string]any); ok {
				labels = l
			}
		}
	}
	return labels, nil
}
