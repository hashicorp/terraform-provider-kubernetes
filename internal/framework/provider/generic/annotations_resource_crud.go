// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	"github.com/hashicorp/terraform-provider-kubernetes/util"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/utils/ptr"
)

func (r *Annotations) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AnnotationsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := r.resolveTarget(ctx, meta, plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	annotations, diags := expandStringMap(ctx, plan.Annotations)
	resp.Diagnostics.Append(diags...)
	templateAnnotations, diags := expandStringMap(ctx, plan.TemplateAnnotations)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// SDKv2 sent a map only when d.GetOk found it non-empty; leaving a map out of the apply
	// releases every key this field manager owned in it.
	target.apply(ctx, nilIfEmpty(annotations), nilIfEmpty(templateAnnotations), plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(buildID(plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0].Name.ValueString(), plan.Metadata[0].Namespace.ValueString()))
	resp.Diagnostics.Append(setExplicitEmptyNamespace(ctx, resp.Private, plan.Metadata[0].Namespace)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Annotations) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state AnnotationsModel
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
		resp.Diagnostics.AddError("Invalid kubernetes_annotations ID", err.Error())
		return
	}

	mapping, diags := restMapping(meta, gvk)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var client dynamic.ResourceInterface
	if mapping.Scope.Name() == apimeta.RESTScopeNameNamespace {
		client = conn.Resource(mapping.Resource).Namespace(namespace)
	} else {
		client = conn.Resource(mapping.Resource)
	}

	res, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// As in SDKv2: warn and keep state, rather than removing the resource and
			// planning to annotate an object that no longer exists.
			resp.Diagnostics.AddWarning("Resource deleted",
				fmt.Sprintf("The underlying resource %q has been deleted. You should recreate the underlying resource, or remove it from your configuration.", name))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read %s %q", gvk.Kind, name), err.Error())
		return
	}

	fieldManager := state.FieldManager.ValueString()
	kind := state.Kind.ValueString()

	// Keep only the keys this field manager owns or that are in state; anything else
	// belongs to another client.
	managedAnnotations, err := getManagedAnnotations(res.GetManagedFields(), fieldManager)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read managed fields", err.Error())
		return
	}
	state.Annotations, diags = flattenManagedKeys(ctx, res.GetAnnotations(), managedAnnotations, state.Annotations)
	resp.Diagnostics.Append(diags...)

	managedTemplateAnnotations, err := getTemplateManagedAnnotations(res.GetManagedFields(), fieldManager, kind)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read managed fields", err.Error())
		return
	}
	var templateAnnotations map[string]string
	if kind == "CronJob" {
		templateAnnotations, _, err = unstructured.NestedStringMap(res.Object, "spec", "jobTemplate", "spec", "template", "metadata", "annotations")
	} else {
		templateAnnotations, _, err = unstructured.NestedStringMap(res.Object, "spec", "template", "metadata", "annotations")
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read template annotations", err.Error())
		return
	}
	state.TemplateAnnotations, diags = flattenManagedKeys(ctx, templateAnnotations, managedTemplateAnnotations, state.TemplateAnnotations)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Annotations) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state AnnotationsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := r.resolveTarget(ctx, meta, plan.APIVersion.ValueString(), plan.Kind.ValueString(), plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	planAnnotations, diags := expandStringMap(ctx, plan.Annotations)
	resp.Diagnostics.Append(diags...)
	planTemplateAnnotations, diags := expandStringMap(ctx, plan.TemplateAnnotations)
	resp.Diagnostics.Append(diags...)
	stateAnnotations, diags := expandStringMap(ctx, state.Annotations)
	resp.Diagnostics.Append(diags...)
	stateTemplateAnnotations, diags := expandStringMap(ctx, state.TemplateAnnotations)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Some plans differ from state only in ways SDKv2 never planned: null versus {} for a
	// map, or "" versus null for namespace after an upgrade. They send the same apply, so
	// skip it rather than re-asserting ownership of keys edited since the plan was made.
	changed := !maps.Equal(planAnnotations, stateAnnotations) ||
		!maps.Equal(planTemplateAnnotations, stateTemplateAnnotations) ||
		plan.FieldManager.ValueString() != state.FieldManager.ValueString() ||
		plan.Force.ValueBool() != state.Force.ValueBool()
	if changed {
		target.apply(ctx, nilIfEmpty(planAnnotations), nilIfEmpty(planTemplateAnnotations), plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(setExplicitEmptyNamespace(ctx, resp.Private, plan.Metadata[0].Namespace)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Annotations) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AnnotationsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := r.resolveTarget(ctx, meta, state.APIVersion.ValueString(), state.Kind.ValueString(), state.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// As in SDKv2, there is nothing to remove when the object cannot be read.
	if _, err := target.client.Get(ctx, target.name, metav1.GetOptions{}); err != nil {
		return
	}

	// Apply empty maps for the ones in state: the field manager gives up every key it
	// owned there. A map that was empty in state is left out, as SDKv2 did.
	var annotations, templateAnnotations map[string]string
	if len(state.Annotations.Elements()) > 0 {
		annotations = map[string]string{}
	}
	if len(state.TemplateAnnotations.Elements()) > 0 {
		templateAnnotations = map[string]string{}
	}
	target.apply(ctx, annotations, templateAnnotations, state.FieldManager.ValueString(), state.Force.ValueBool(), &resp.Diagnostics)
}

// explicitEmptyNamespaceKey marks, in private state, that metadata.namespace was configured
// as "". SDKv2 state holds "" for an unset namespace and has no such marker.
const explicitEmptyNamespaceKey = "explicit_empty_namespace"

type privateStateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func setExplicitEmptyNamespace(ctx context.Context, private privateStateSetter, namespace types.String) diag.Diagnostics {
	if !namespace.IsNull() && !namespace.IsUnknown() && namespace.ValueString() == "" {
		return private.SetKey(ctx, explicitEmptyNamespaceKey, []byte("true"))
	}
	return private.SetKey(ctx, explicitEmptyNamespaceKey, nil)
}

// annotationsTarget is the object whose annotations the resource manages.
type annotationsTarget struct {
	client     dynamic.ResourceInterface
	apiVersion string
	kind       string
	name       string
	namespace  string
	namespaced bool
}

func (r *Annotations) resolveTarget(_ context.Context, meta kubernetes.KubeClientsets, apiVersion, kind string, metadata AnnotationsMetadataModel) (*annotationsTarget, diag.Diagnostics) {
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

	t := &annotationsTarget{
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
func (t *annotationsTarget) exists(ctx context.Context, diags *diag.Diagnostics) bool {
	if _, err := t.client.Get(ctx, t.name, metav1.GetOptions{}); err != nil {
		diags.AddError(fmt.Sprintf("The resource %q does not exist", t.name), err.Error())
		return false
	}
	return true
}

// apply sends a server-side apply patch holding only the annotation maps. A nil map is left
// out of the patch; a non-nil one, even empty, is sent.
func (t *annotationsTarget) apply(ctx context.Context, annotations, templateAnnotations map[string]string, fieldManager string, force bool, diags *diag.Diagnostics) {
	patchmeta := map[string]any{
		"name": t.name,
	}
	if t.namespaced {
		patchmeta["namespace"] = t.namespace
	}
	if annotations != nil {
		patchmeta["annotations"] = annotations
	}
	patchobj := map[string]any{
		"apiVersion": t.apiVersion,
		"kind":       t.kind,
		"metadata":   patchmeta,
	}
	if templateAnnotations != nil {
		spec := map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": templateAnnotations,
				},
			},
		}
		if t.kind == "CronJob" {
			patchobj["spec"] = map[string]any{
				"jobTemplate": map[string]any{
					"spec": spec,
				},
			}
		} else {
			patchobj["spec"] = spec
		}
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
		diags.AddError(fmt.Sprintf("Failed to apply annotations to %s %q", t.kind, t.name), err.Error())
	}
}

func restMapping(meta kubernetes.KubeClientsets, gvk k8sschema.GroupVersionKind) (*apimeta.RESTMapping, diag.Diagnostics) {
	var diags diag.Diagnostics

	dc, err := meta.DiscoveryClient()
	if err != nil {
		diags.AddError("kubernetes client error", err.Error())
		return nil, diags
	}
	agr, err := restmapper.GetAPIGroupResources(dc)
	if err != nil {
		diags.AddError("Failed to discover API resources", err.Error())
		return nil, diags
	}
	mapping, err := restmapper.NewDiscoveryRESTMapper(agr).RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		diags.AddError(fmt.Sprintf("Failed to find the API resource for %s", gvk.String()), err.Error())
		return nil, diags
	}
	return mapping, diags
}

// buildID reproduces SDKv2's buildIdWithVersionKind, so IDs in existing state still parse.
func buildID(apiVersion, kind, name, namespace string) string {
	id := fmt.Sprintf("apiVersion=%v,kind=%v,name=%s", apiVersion, kind, name)
	if namespace != "" {
		id += fmt.Sprintf(",namespace=%v", namespace)
	}
	return id
}

// expandStringMap returns the map's string values. Null elements are left out, as SDKv2
// dropped them, so they are never sent to the API.
func expandStringMap(_ context.Context, m types.Map) (map[string]string, diag.Diagnostics) {
	if m.IsNull() || m.IsUnknown() {
		return nil, nil
	}
	out := map[string]string{}
	for k, v := range m.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		out[k] = s.ValueString()
	}
	return out, nil
}

func nilIfEmpty(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

// flattenManagedKeys keeps the live annotations or labels that the field manager owns or that
// prior state holds. When none are left it returns null for a null prior and {} for an
// empty one, so a configured {} does not drift to null.
func flattenManagedKeys(_ context.Context, live map[string]string, managed map[string]any, prior types.Map) (types.Map, diag.Diagnostics) {
	priorElems := prior.Elements()
	out := map[string]attr.Value{}
	for k, v := range live {
		_, isManaged := managed["f:"+k]
		_, inState := priorElems[k]
		if isManaged || inState {
			out[k] = types.StringValue(v)
		}
	}
	// A null element is never applied, so the API cannot report it. Carry it from prior
	// state, or config and state would differ on every plan.
	for k, v := range priorElems {
		if v.IsNull() {
			out[k] = types.StringNull()
		}
	}
	if len(out) == 0 && prior.IsNull() {
		return types.MapNull(types.StringType), nil
	}
	return types.MapValue(types.StringType, out)
}

// getManagedAnnotations reads the field manager metadata to discover which fields we're managing
func getManagedAnnotations(managedFields []metav1.ManagedFieldsEntry, manager string) (map[string]any, error) {
	var annotations map[string]any
	for _, m := range managedFields {
		if m.Manager != manager {
			continue
		}
		var mm map[string]any
		err := json.Unmarshal(m.FieldsV1.GetRawBytes(), &mm)
		if err != nil {
			return nil, err
		}
		var metadata map[string]any
		if mmm, ok := mm["f:metadata"].(map[string]any); ok {
			metadata = mmm
		}
		if l, ok := metadata["f:annotations"].(map[string]any); ok {
			annotations = l
		}
	}
	return annotations, nil
}

// getTemplateManagedAnnotations reads the field manager metadata to discover which fields we're managing
func getTemplateManagedAnnotations(managedFields []metav1.ManagedFieldsEntry, manager string, kind string) (map[string]any, error) {
	var annotations map[string]any
	for _, m := range managedFields {
		if m.Manager != manager {
			continue
		}
		var mm map[string]any
		err := json.Unmarshal(m.FieldsV1.GetRawBytes(), &mm)
		if err != nil {
			return nil, err
		}
		var spec map[string]any
		if s, ok := mm["f:spec"].(map[string]any); ok {
			spec = s
		}
		if kind == "CronJob" {
			if jt, ok := spec["f:jobTemplate"].(map[string]any); ok {
				spec = jt["f:spec"].(map[string]any)
			}
		}
		var template map[string]any
		if t, ok := spec["f:template"].(map[string]any); ok {
			template = t
		}
		var metadata map[string]any
		if mmm, ok := template["f:metadata"].(map[string]any); ok {
			metadata = mmm
		}
		if l, ok := metadata["f:annotations"].(map[string]any); ok {
			annotations = l
		}
	}
	return annotations, nil
}
