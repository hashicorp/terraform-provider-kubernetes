// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

// MetadataPatchOps compares managed labels and annotations. Adding the first managed key
// replaces the entire live map; use MetadataPatchOpsAgainstLive when other clients' keys must
// survive.
func MetadataPatchOps(pathPrefix string, state, plan MetadataModel) kubernetes.PatchOperations {
	return BaseMetadataPatchOps(pathPrefix, state.MetadataBase, plan.MetadataBase)
}

// MetadataPatchOpsAgainstLive preserves unmanaged keys, including when adding the
// first managed key to a map already populated by admission or another controller.
func MetadataPatchOpsAgainstLive(pathPrefix string, state, plan MetadataModel, live metav1.ObjectMeta) kubernetes.PatchOperations {
	ops := metadataMapPatchOpsAgainstLive(pathPrefix+"annotations", state.Annotations, plan.Annotations, live.Annotations)
	return append(ops, metadataMapPatchOpsAgainstLive(pathPrefix+"labels", state.Labels, plan.Labels, live.Labels)...)
}

func metadataMapPatchOpsAgainstLive(path string, state, plan types.Map, live map[string]string) kubernetes.PatchOperations {
	if state.Equal(plan) {
		return nil
	}
	oldManaged, newManaged := ExpandMapForPatch(state), ExpandMapForPatch(plan)
	before := make(map[string]interface{}, len(live))
	for key, value := range live {
		before[key] = value
	}
	after := maps.Clone(before)
	for key := range oldManaged {
		if _, exists := newManaged[key]; !exists {
			delete(after, key)
		}
	}
	for key, value := range newManaged {
		if previous, existed := oldManaged[key]; existed && previous == value {
			continue
		}
		after[key] = value
	}
	if maps.Equal(before, after) {
		return nil
	}
	return kubernetes.DiffStringMap(path, before, after)
}

// BaseMetadataPatchOps diffs the mutable maps shared by all metadata variants.
func BaseMetadataPatchOps(pathPrefix string, state, plan MetadataBase) kubernetes.PatchOperations {
	ops := make(kubernetes.PatchOperations, 0)

	oldAnnotations, newAnnotations := ExpandMapForPatch(state.Annotations), ExpandMapForPatch(plan.Annotations)
	if len(oldAnnotations) > 0 || len(newAnnotations) > 0 {
		ops = append(ops, kubernetes.DiffStringMap(pathPrefix+"annotations", oldAnnotations, newAnnotations)...)
	}

	oldLabels, newLabels := ExpandMapForPatch(state.Labels), ExpandMapForPatch(plan.Labels)
	if len(oldLabels) > 0 || len(newLabels) > 0 {
		ops = append(ops, kubernetes.DiffStringMap(pathPrefix+"labels", oldLabels, newLabels)...)
	}

	return ops
}

// ExpandMetadata converts the Terraform model into a Kubernetes ObjectMeta.
func ExpandMetadata(ctx context.Context, in []MetadataModel) (metav1.ObjectMeta, diag.Diagnostics) {
	if len(in) == 0 {
		return metav1.ObjectMeta{}, nil
	}

	meta, diags := ExpandBaseMetadata(ctx, in[0].MetadataBase)
	if !in[0].GenerateName.IsNull() && !in[0].GenerateName.IsUnknown() {
		meta.GenerateName = in[0].GenerateName.ValueString()
	}
	return meta, diags
}

// ExpandBaseMetadata converts shared metadata fields into a Kubernetes ObjectMeta.
func ExpandBaseMetadata(ctx context.Context, metadata MetadataBase) (metav1.ObjectMeta, diag.Diagnostics) {
	var diags diag.Diagnostics
	meta := metav1.ObjectMeta{}
	if !metadata.Name.IsNull() && !metadata.Name.IsUnknown() {
		meta.Name = metadata.Name.ValueString()
	}

	if !metadata.Labels.IsNull() && !metadata.Labels.IsUnknown() {
		labels := make(map[string]string, len(metadata.Labels.Elements()))
		diags.Append(metadata.Labels.ElementsAs(ctx, &labels, false)...)
		meta.Labels = labels
	}
	if !metadata.Annotations.IsNull() && !metadata.Annotations.IsUnknown() {
		annotations := make(map[string]string, len(metadata.Annotations.Elements()))
		diags.Append(metadata.Annotations.ElementsAs(ctx, &annotations, false)...)
		meta.Annotations = annotations
	}

	return meta, diags
}

// ExpandMapForPatch converts a types.Map into the map[string]interface{} shape that
// kubernetes.DiffStringMap expects.
// A null or unknown map yields an empty map, which DiffStringMap treats as "no prior
// keys" — emitting a single Add for the whole object rather than per-key operations.
func ExpandMapForPatch(m types.Map) map[string]interface{} {
	if m.IsNull() || m.IsUnknown() {
		return map[string]interface{}{}
	}

	// Elements() allocates a defensive copy on every call, so take it once.
	elements := m.Elements()
	out := make(map[string]interface{}, len(elements))
	for k, v := range elements {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		out[k] = s.ValueString()
	}
	return out
}

// FlattenMetadata converts API metadata for Read, filtering internal and ignored keys
// unless previously managed. Keys absent from the API are not restored from prior state.
func FlattenMetadata(ctx context.Context, k8MetaObj metav1.ObjectMeta, prior []MetadataModel, ignoreAnnotations, ignoreLabels []string) ([]MetadataModel, diag.Diagnostics) {
	var priorMeta MetadataBase
	if len(prior) > 0 {
		priorMeta = prior[0].MetadataBase
	}

	base, diags := FlattenBaseMetadata(ctx, k8MetaObj, priorMeta, ignoreAnnotations, ignoreLabels)
	metadata := MetadataModel{MetadataBase: base, GenerateName: types.StringNull()}

	// generate_name is optional, not computed: leave it null if the server returned no prefix.
	if k8MetaObj.GenerateName != "" {
		metadata.GenerateName = types.StringValue(k8MetaObj.GenerateName)
	}

	return []MetadataModel{metadata}, diags
}

// FlattenBaseMetadata converts shared API fields, filtering maps against prior metadata.
func FlattenBaseMetadata(ctx context.Context, k8MetaObj metav1.ObjectMeta, prior MetadataBase, ignoreAnnotations, ignoreLabels []string) (MetadataBase, diag.Diagnostics) {
	annotations, diags := filterMetadataMap(ctx, k8MetaObj.Annotations, prior.Annotations, ignoreAnnotations)
	labels, labelDiags := filterMetadataMap(ctx, k8MetaObj.Labels, prior.Labels, ignoreLabels)
	diags.Append(labelDiags...)

	return MetadataBase{
		Annotations:     annotations,
		Generation:      types.Int64Value(k8MetaObj.Generation),
		Labels:          labels,
		Name:            types.StringValue(k8MetaObj.Name),
		ResourceVersion: types.StringValue(k8MetaObj.ResourceVersion),
		UID:             types.StringValue(string(k8MetaObj.UID)),
	}, diags
}

func filterMetadataMap(ctx context.Context, fromAPI map[string]string, prior types.Map, ignore []string) (types.Map, diag.Diagnostics) {
	declared := map[string]interface{}{}
	if !prior.IsNull() && !prior.IsUnknown() {
		for k := range prior.Elements() {
			declared[k] = nil
		}
	}

	// Copy before mutating: RemoveInternalKeys and RemoveKeys delete in place, and
	// the caller's ObjectMeta should not be modified.
	filtered := make(map[string]string, len(fromAPI))
	for k, v := range fromAPI {
		filtered[k] = v
	}

	kubernetes.RemoveInternalKeys(filtered, declared)
	kubernetes.RemoveKeys(filtered, declared, ignore)

	if len(filtered) == 0 && prior.IsNull() {
		return types.MapNull(types.StringType), nil
	}

	return types.MapValueFrom(ctx, types.StringType, filtered)
}

// PopulateNamespacedMetadataFromResponse resolves server-assigned fields without
// replacing planned labels, annotations, or generate_name with API-normalized values.
func PopulateNamespacedMetadataFromResponse(metadata *NamespacedMetadataModel, out metav1.ObjectMeta) {
	metadata.Name = types.StringValue(out.Name)
	metadata.Namespace = types.StringValue(out.Namespace)
	metadata.UID = types.StringValue(string(out.UID))
	metadata.ResourceVersion = types.StringValue(out.ResourceVersion)
	metadata.Generation = types.Int64Value(out.Generation)
}

// PopulateMetadataFromResponse resolves server-assigned fields without
// replacing planned labels, annotations, or generate_name with API-normalized values.
func PopulateMetadataFromResponse(metadata *MetadataModel, out metav1.ObjectMeta) {
	metadata.Name = types.StringValue(out.Name)
	metadata.UID = types.StringValue(string(out.UID))
	metadata.ResourceVersion = types.StringValue(out.ResourceVersion)
	metadata.Generation = types.Int64Value(out.Generation)
}

// ExpandNamespacedMetadata adds namespace to ExpandMetadata's result.
func ExpandNamespacedMetadata(ctx context.Context, in []NamespacedMetadataModel) (metav1.ObjectMeta, diag.Diagnostics) {
	if len(in) == 0 {
		return metav1.ObjectMeta{}, nil
	}

	meta, diags := ExpandMetadata(ctx, []MetadataModel{in[0].MetadataModel})
	if !in[0].Namespace.IsNull() && !in[0].Namespace.IsUnknown() {
		meta.Namespace = in[0].Namespace.ValueString()
	}

	return meta, diags
}

// FlattenNamespacedMetadata adds namespace to FlattenMetadata's result.
func FlattenNamespacedMetadata(ctx context.Context, k8MetaObj metav1.ObjectMeta, prior []NamespacedMetadataModel, ignoreAnnotations, ignoreLabels []string) ([]NamespacedMetadataModel, diag.Diagnostics) {
	var priorBase []MetadataModel
	if len(prior) > 0 {
		priorBase = []MetadataModel{prior[0].MetadataModel}
	}

	base, diags := FlattenMetadata(ctx, k8MetaObj, priorBase, ignoreAnnotations, ignoreLabels)
	return []NamespacedMetadataModel{{MetadataModel: base[0], Namespace: types.StringValue(k8MetaObj.Namespace)}}, diags
}

// FlattenDataSourceMetadataFields returns the object's metadata without filtering internal or
// ignored keys. A data source observes the object; it does not manage those keys.
func FlattenDataSourceMetadataFields(ctx context.Context, k8MetaObj metav1.ObjectMeta) (MetadataBase, diag.Diagnostics) {
	var diags diag.Diagnostics
	var out MetadataBase

	// Resource state can use null here, but data sources expose absent annotations and labels
	// as empty maps. MapValueFrom on a nil Go map would return null.
	annotations, d := stringMapValue(ctx, k8MetaObj.Annotations)
	diags.Append(d...)
	out.Annotations = annotations

	labels, d := stringMapValue(ctx, k8MetaObj.Labels)
	diags.Append(d...)
	out.Labels = labels

	out.Generation = types.Int64Value(k8MetaObj.Generation)
	out.Name = types.StringValue(k8MetaObj.Name)
	out.ResourceVersion = types.StringValue(k8MetaObj.ResourceVersion)
	out.UID = types.StringValue(string(k8MetaObj.UID))

	return out, diags
}

// FlattenNamespacedMetadataFields is FlattenMetadataFields for a namespaced data source.
func FlattenNamespacedMetadataFields(ctx context.Context, k8MetaObj metav1.ObjectMeta) (NamespacedMetadataBase, diag.Diagnostics) {
	base, diags := FlattenDataSourceMetadataFields(ctx, k8MetaObj)
	return NamespacedMetadataBase{
		MetadataBase: base,
		Namespace:    types.StringValue(k8MetaObj.Namespace),
	}, diags
}

// stringMapValue converts a Kubernetes metadata map to types.Map, treating nil as empty
// rather than null. See FlattenMetadataFields for why.
func stringMapValue(ctx context.Context, m map[string]string) (types.Map, diag.Diagnostics) {
	if m == nil {
		m = map[string]string{}
	}
	return types.MapValueFrom(ctx, types.StringType, m)
}

// NormalizeNotFoundMetadata preserves configured metadata on a missing object, drops null map
// entries and fills unset fields with zero values: empty maps, empty strings and generation
// zero. In particular, metadata[0].uid != "" must be false for a missing object. API-only
// attributes such as spec stay null; namespaced callers retain the lookup namespace.
func NormalizeNotFoundMetadata(in MetadataBase) MetadataBase {
	out := in
	out.Annotations = notFoundStringMap(out.Annotations)
	out.Labels = notFoundStringMap(out.Labels)
	if out.Generation.IsNull() {
		out.Generation = types.Int64Value(0)
	}
	if out.ResourceVersion.IsNull() {
		out.ResourceVersion = types.StringValue("")
	}
	if out.UID.IsNull() {
		out.UID = types.StringValue("")
	}
	return out
}

// notFoundStringMap is NormalizeNotFoundMetadata's rule for annotations and labels: null
// becomes {}, and a configured map keeps its entries except null ones.
func notFoundStringMap(m types.Map) types.Map {
	if m.IsNull() {
		return types.MapValueMust(types.StringType, map[string]attr.Value{})
	}
	if m.IsUnknown() {
		return m
	}
	elems := m.Elements()
	kept := make(map[string]attr.Value, len(elems))
	for k, v := range elems {
		if !v.IsNull() {
			kept[k] = v
		}
	}
	if len(kept) == len(elems) {
		return m
	}
	return types.MapValueMust(types.StringType, kept)
}

// ResolveDataSourceNamespace supplies "default" for an omitted namespace. Data sources have no
// planning step, so Read must use the resolved value both for the API lookup and in state.
func ResolveDataSourceNamespace(in types.String) types.String {
	if in.IsNull() || in.IsUnknown() || in.ValueString() == "" {
		return types.StringValue(corev1.NamespaceDefault)
	}
	return in
}
