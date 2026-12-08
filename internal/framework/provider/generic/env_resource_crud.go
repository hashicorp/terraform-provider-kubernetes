// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	"github.com/hashicorp/terraform-provider-kubernetes/util"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/utils/ptr"
)

func (r *Env) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan EnvModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveEnvTarget(meta, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	target.apply(ctx, expandEnvVars(plan.Env), plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(buildEnvID(plan))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Env) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state EnvModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// SDKv2 stored an unset namespace as "". Normalise it so a refreshed plan is empty.
	if len(state.Metadata) == 1 && state.Metadata[0].Namespace.ValueString() == "" {
		state.Metadata[0].Namespace = types.StringNull()
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.DynamicClient()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	gvk, name, namespace, err := util.ParseResourceID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid kubernetes_env ID", err.Error())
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
			// planning to set environment variables on an object that no longer exists.
			resp.Diagnostics.AddWarning("Resource deleted",
				fmt.Sprintf("The underlying resource %q has been deleted. You should recreate the underlying resource, or remove it from your configuration.", name))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read %s %q", gvk.Kind, name), err.Error())
		return
	}

	container := state.Container.ValueString()
	if container == "" {
		container = state.InitContainer.ValueString()
	}
	responseEnvs, err := getResponseEnvs(res, container, state.Kind.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read environment variables", err.Error())
		return
	}

	// Keep the env vars that state names; anything else belongs to another client. SDKv2
	// also kept the ones its field manager owned, but its managed-fields lookup read the
	// object instead of the managed-fields entry and never found any, so state names were
	// the only filter that ever applied.
	prior := make(map[string]EnvVarModel, len(state.Env))
	for _, e := range state.Env {
		prior[e.Name.ValueString()] = e
	}
	env := []EnvVarModel{}
	for _, e := range responseEnvs {
		envName, _ := e["name"].(string)
		priorEnv, configured := prior[envName]
		if !configured {
			continue
		}
		env = append(env, flattenEnvVar(e, priorEnv))
	}
	state.Env = env

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Env) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state EnvModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveEnvTarget(meta, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !target.exists(ctx, &resp.Diagnostics) {
		return
	}

	// Some plans differ from state only in ways that send the same apply, such as "" versus
	// null for namespace after an upgrade. Skip the apply for them rather than re-asserting
	// ownership of fields edited since the plan was made.
	planPatch, diags := target.patch(expandEnvVars(plan.Env))
	resp.Diagnostics.Append(diags...)
	stateTarget, diags := resolveEnvTarget(meta, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	statePatch, diags := stateTarget.patch(expandEnvVars(state.Env))
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	changed := !bytes.Equal(planPatch, statePatch) ||
		plan.FieldManager.ValueString() != state.FieldManager.ValueString() ||
		plan.Force.ValueBool() != state.Force.ValueBool()
	if changed {
		target.apply(ctx, expandEnvVars(plan.Env), plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// As in SDKv2, the ID keeps naming the object it was created for.
	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Env) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state EnvModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	target, diags := resolveEnvTarget(meta, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// As in SDKv2, there is nothing to remove when the object cannot be read.
	if _, err := target.client.Get(ctx, target.name, metav1.GetOptions{}); err != nil {
		return
	}

	// Apply an empty env list: the field manager gives up every env var it owned in the
	// container, and the API server removes the ones no other manager owns.
	target.apply(ctx, []any{}, state.FieldManager.ValueString(), state.Force.ValueBool(), &resp.Diagnostics)
}

// envTarget is the container whose environment variables the resource manages.
type envTarget struct {
	client          dynamic.ResourceInterface
	apiVersion      string
	kind            string
	name            string
	namespace       string
	namespaced      bool
	containersField string
	containerName   string
}

func resolveEnvTarget(meta kubernetes.KubeClientsets, m EnvModel) (*envTarget, diag.Diagnostics) {
	var diags diag.Diagnostics

	conn, err := meta.DynamicClient()
	if err != nil {
		diags.AddError("kubernetes client error", err.Error())
		return nil, diags
	}

	apiVersion := m.APIVersion.ValueString()
	kind := m.Kind.ValueString()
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

	t := &envTarget{
		apiVersion:      apiVersion,
		kind:            kind,
		name:            m.Metadata[0].Name.ValueString(),
		namespace:       m.Metadata[0].Namespace.ValueString(),
		namespaced:      mapping.Scope.Name() == apimeta.RESTScopeNameNamespace,
		containersField: "containers",
		containerName:   m.Container.ValueString(),
	}
	if v := m.InitContainer.ValueString(); v != "" {
		t.containersField = "initContainers"
		t.containerName = v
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
func (t *envTarget) exists(ctx context.Context, diags *diag.Diagnostics) bool {
	if _, err := t.client.Get(ctx, t.name, metav1.GetOptions{}); err != nil {
		diags.AddError(fmt.Sprintf("The resource %q does not exist", t.name), err.Error())
		return false
	}
	return true
}

// patch builds the server-side apply body SDKv2 sent: only the target container, with its
// name and env list.
func (t *envTarget) patch(env []any) ([]byte, diag.Diagnostics) {
	var diags diag.Diagnostics

	patchmeta := map[string]any{
		"name": t.name,
	}
	if t.namespaced {
		patchmeta["namespace"] = t.namespace
	}

	podSpec := map[string]any{
		"template": map[string]any{
			"spec": map[string]any{
				t.containersField: []any{
					map[string]any{
						"name": t.containerName,
						"env":  env,
					},
				},
			},
		},
	}
	spec := podSpec
	if t.kind == "CronJob" {
		// CronJob nests under an additional jobTemplate field
		spec = map[string]any{
			"jobTemplate": map[string]any{
				"spec": podSpec,
			},
		}
	}

	body, err := json.Marshal(map[string]any{
		"apiVersion": t.apiVersion,
		"kind":       t.kind,
		"metadata":   patchmeta,
		"spec":       spec,
	})
	if err != nil {
		diags.AddError("Failed to marshal patch", err.Error())
	}
	return body, diags
}

func (t *envTarget) apply(ctx context.Context, env []any, fieldManager string, force bool, diags *diag.Diagnostics) {
	body, d := t.patch(env)
	diags.Append(d...)
	if diags.HasError() {
		return
	}

	_, err := t.client.Patch(ctx, t.name, k8stypes.ApplyPatchType, body, metav1.PatchOptions{
		FieldManager: fieldManager,
		Force:        ptr.To(force),
	})
	if err != nil {
		if apierrors.IsConflict(err) {
			diags.AddError("Field manager conflict",
				fmt.Sprintf(`Another client is managing a field Terraform tried to update. Set "force" to true to override: %v`, err))
			return
		}
		diags.AddError(fmt.Sprintf("Failed to apply environment variables to %s %q", t.kind, t.name), err.Error())
	}
}

// buildEnvID reproduces SDKv2's buildIdWithVersionKind, so IDs in existing state still parse.
func buildEnvID(m EnvModel) string {
	id := fmt.Sprintf("apiVersion=%v,kind=%v,name=%s", m.APIVersion.ValueString(), m.Kind.ValueString(), m.Metadata[0].Name.ValueString())
	if ns := m.Metadata[0].Namespace.ValueString(); ns != "" {
		id += fmt.Sprintf(",namespace=%v", ns)
	}
	return id
}

// getResponseEnvs returns the env list of the named container. Like SDKv2 it searches the
// containers before the init containers, whichever of container and init_container is set.
func getResponseEnvs(u *unstructured.Unstructured, containerName string, kind string) ([]map[string]any, error) {
	podSpecPath := []string{"spec", "template", "spec"}
	if kind == "CronJob" {
		podSpecPath = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	}
	containers, _, _ := unstructured.NestedSlice(u.Object, append(podSpecPath, "containers")...)
	initContainers, _, _ := unstructured.NestedSlice(u.Object, append(podSpecPath, "initContainers")...)
	containers = append(containers, initContainers...)

	for _, c := range containers {
		container, ok := c.(map[string]any)
		if !ok || container["name"] != containerName {
			continue
		}
		// SDKv2 panicked on a container without env; treat it as an empty list.
		envs, _ := container["env"].([]any)
		out := make([]map[string]any, 0, len(envs))
		for _, e := range envs {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("could not find container with name %q", containerName)
}

// expandEnvVars builds the env list SDKv2 sent. value, and key, name and optional in the
// key selectors, are always sent, as SDKv2 did with their zero values. SDKv2 dropped
// field_path, divisor and resource from the request, so field_ref and resource_field_ref
// never worked; they are sent here.
func expandEnvVars(in []EnvVarModel) []any {
	out := make([]any, 0, len(in))
	for _, e := range in {
		env := map[string]any{
			"name":  e.Name.ValueString(),
			"value": e.Value.ValueString(),
		}
		if len(e.ValueFrom) > 0 {
			env["valueFrom"] = expandEnvVarSource(e.ValueFrom[0])
		}
		out = append(out, env)
	}
	return out
}

func expandEnvVarSource(in EnvVarSourceModel) map[string]any {
	out := map[string]any{}
	if len(in.ConfigMapKeyRef) > 0 {
		out["configMapKeyRef"] = expandKeySelector(in.ConfigMapKeyRef[0])
	}
	if len(in.FieldRef) > 0 {
		ref := map[string]any{
			"apiVersion": in.FieldRef[0].APIVersion.ValueString(),
		}
		if v := in.FieldRef[0].FieldPath; !v.IsNull() {
			ref["fieldPath"] = v.ValueString()
		}
		out["fieldRef"] = ref
	}
	if len(in.ResourceFieldRef) > 0 {
		ref := map[string]any{
			"divisor":  in.ResourceFieldRef[0].Divisor.ValueString(),
			"resource": in.ResourceFieldRef[0].Resource.ValueString(),
		}
		if v := in.ResourceFieldRef[0].ContainerName; !v.IsNull() {
			ref["containerName"] = v.ValueString()
		}
		out["resourceFieldRef"] = ref
	}
	if len(in.SecretKeyRef) > 0 {
		out["secretKeyRef"] = expandKeySelector(in.SecretKeyRef[0])
	}
	return out
}

func expandKeySelector(in EnvKeySelectorModel) map[string]any {
	return map[string]any{
		"key":      in.Key.ValueString(),
		"name":     in.Name.ValueString(),
		"optional": in.Optional.ValueBool(),
	}
}

// flattenEnvVar converts an env var from the API. Members the API omits take the schema
// defaults, which are the values SDKv2 stored for them. prior is the same env var in state;
// it keeps the configured spelling of a divisor the API returns in canonical form.
func flattenEnvVar(in map[string]any, prior EnvVarModel) EnvVarModel {
	name, _ := in["name"].(string)
	value, _ := in["value"].(string)
	out := EnvVarModel{
		Name:      types.StringValue(name),
		Value:     types.StringValue(value),
		ValueFrom: []EnvVarSourceModel{},
	}

	valueFrom, ok := in["valueFrom"].(map[string]any)
	if !ok || len(valueFrom) == 0 {
		return out
	}

	source := EnvVarSourceModel{
		ConfigMapKeyRef:  []EnvKeySelectorModel{},
		FieldRef:         []EnvFieldSelectorModel{},
		ResourceFieldRef: []EnvResourceFieldSelectorModel{},
		SecretKeyRef:     []EnvKeySelectorModel{},
	}
	if ref, ok := valueFrom["configMapKeyRef"].(map[string]any); ok {
		source.ConfigMapKeyRef = append(source.ConfigMapKeyRef, flattenKeySelector(ref))
	}
	if ref, ok := valueFrom["fieldRef"].(map[string]any); ok {
		apiVersion, _ := ref["apiVersion"].(string)
		source.FieldRef = append(source.FieldRef, EnvFieldSelectorModel{
			APIVersion: types.StringValue(apiVersion),
			FieldPath:  optionalString(ref, "fieldPath"),
		})
	}
	if ref, ok := valueFrom["resourceFieldRef"].(map[string]any); ok {
		divisor, _ := ref["divisor"].(string)
		if divisor == "" {
			divisor = "1"
		}
		if len(prior.ValueFrom) > 0 && len(prior.ValueFrom[0].ResourceFieldRef) > 0 {
			// SDKv2 suppressed the diff between equal quantities (suppressEquivalentResourceQuantity).
			if priorDivisor := prior.ValueFrom[0].ResourceFieldRef[0].Divisor.ValueString(); equalQuantities(priorDivisor, divisor) {
				divisor = priorDivisor
			}
		}
		resourceName, _ := ref["resource"].(string)
		source.ResourceFieldRef = append(source.ResourceFieldRef, EnvResourceFieldSelectorModel{
			ContainerName: optionalString(ref, "containerName"),
			Divisor:       types.StringValue(divisor),
			Resource:      types.StringValue(resourceName),
		})
	}
	if ref, ok := valueFrom["secretKeyRef"].(map[string]any); ok {
		source.SecretKeyRef = append(source.SecretKeyRef, flattenKeySelector(ref))
	}
	out.ValueFrom = append(out.ValueFrom, source)
	return out
}

func flattenKeySelector(in map[string]any) EnvKeySelectorModel {
	key, _ := in["key"].(string)
	name, _ := in["name"].(string)
	optional, _ := in["optional"].(bool)
	return EnvKeySelectorModel{
		Key:      types.StringValue(key),
		Name:     types.StringValue(name),
		Optional: types.BoolValue(optional),
	}
}

func optionalString(in map[string]any, key string) types.String {
	if v, ok := in[key].(string); ok && v != "" {
		return types.StringValue(v)
	}
	return types.StringNull()
}

func equalQuantities(a, b string) bool {
	qa, err := k8sresource.ParseQuantity(a)
	if err != nil {
		return false
	}
	qb, err := k8sresource.ParseQuantity(b)
	if err != nil {
		return false
	}
	return qa.Cmp(qb) == 0
}
