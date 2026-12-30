// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	v1 "k8s.io/api/core/v1"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

// configMapExpandStringMap converts a types.Map of strings into a Go map. Null and unknown give nil.
// Null entries are skipped, as SDKv2 did: `key = null` (typically an unset variable) leaves the
// key out of the ConfigMap rather than failing the apply.
func configMapExpandStringMap(_ context.Context, m types.Map) (map[string]string, diag.Diagnostics) {
	if m.IsNull() || m.IsUnknown() {
		return nil, nil
	}
	out := make(map[string]string, len(m.Elements()))
	for k, v := range m.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		out[k] = s.ValueString()
	}
	return out, nil
}

// configMapExpandBase64Map is expandBase64MapToByteMap from kubernetes/structures.go. The schema
// validator rejects invalid base64 first, so a failure here is reported rather than,
// as in SDKv2, silently dropping the entry.
func configMapExpandBase64Map(ctx context.Context, m types.Map) (map[string][]byte, diag.Diagnostics) {
	strs, diags := configMapExpandStringMap(ctx, m)
	if diags.HasError() || strs == nil {
		return nil, diags
	}
	out := make(map[string][]byte, len(strs))
	for k, v := range strs {
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			diags.AddError("Invalid base64 in binary_data", fmt.Sprintf("Key %q is not base64-encoded: %s", k, err))
			continue
		}
		out[k] = b
	}
	return out, diags
}

// configMapFlattenStringMap converts an API map into state. An empty API map stays null when the
// prior value was null, because data and binary_data are Optional without Computed: a
// known {} there would be inconsistent with a null plan. A prior known {} is preserved.
//
// A configured `key = null` is never sent to the API, but Terraform requires state to keep it:
// dropping it fails the apply with "element has vanished". So a null entry in prior state is
// kept while the API has no such key; if the key appears on the API, its value wins (drift).
func configMapFlattenStringMap(_ context.Context, in map[string]string, prior types.Map) (types.Map, diag.Diagnostics) {
	if len(in) == 0 && prior.IsNull() {
		return types.MapNull(types.StringType), nil
	}
	elems := make(map[string]attr.Value, len(in))
	for k, v := range in {
		elems[k] = types.StringValue(v)
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		for k, v := range prior.Elements() {
			if _, inAPI := in[k]; !inAPI && v.IsNull() {
				elems[k] = types.StringNull()
			}
		}
	}
	return types.MapValue(types.StringType, elems)
}

// configMapFlattenBase64Map is flattenByteMapToBase64Map from kubernetes/structures.go with the
// null/empty handling of configMapFlattenStringMap.
func configMapFlattenBase64Map(ctx context.Context, in map[string][]byte, prior types.Map) (types.Map, diag.Diagnostics) {
	encoded := make(map[string]string, len(in))
	for k, v := range in {
		encoded[k] = base64.StdEncoding.EncodeToString(v)
	}
	return configMapFlattenStringMap(ctx, encoded, prior)
}

// configMapMapsEquivalent reports whether two maps carry the same content, treating null and an
// empty map as equal. SDKv2 could not tell them apart, so state written by it holds null
// where the configuration may say {}. Treating that as a change would patch needlessly and,
// for an immutable ConfigMap, would plan a replacement.
//
// Null entries are ignored for the same reason: they are never sent to the API, and SDKv2
// state never recorded them, so `key = null` alone is not a content change.
func configMapMapsEquivalent(a, b types.Map) bool {
	if a.IsUnknown() || b.IsUnknown() {
		return a.IsUnknown() && b.IsUnknown()
	}
	ea, eb := configMapNonNullElements(a), configMapNonNullElements(b)
	if len(ea) != len(eb) {
		return false
	}
	for k, v := range ea {
		w, ok := eb[k]
		if !ok || !v.Equal(w) {
			return false
		}
	}
	return true
}

func configMapNonNullElements(m types.Map) map[string]attr.Value {
	out := make(map[string]attr.Value, len(m.Elements()))
	for k, v := range m.Elements() {
		if !v.IsNull() {
			out[k] = v
		}
	}
	return out
}

// parseConfigMapID parses "namespace/name". kubernetes.IdParts only checks the separator,
// so empty components are rejected here as well.
func parseConfigMapID(id string) (namespace, name string, err error) {
	namespace, name, ok := strings.Cut(id, "/")
	if !ok || namespace == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("Unexpected ID format (%q), expected %q with a non-empty namespace and name.", id, "namespace/name")
	}
	return namespace, name, nil
}

func configMapIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			APIVersion: types.StringValue(configMapAPIVersion),
			Kind:       types.StringValue(configMapKind),
			Name:       types.StringValue(name),
		},
		Namespace: types.StringValue(namespace),
	}
}

// populateConfigMapFromResponse writes server-assigned fields into a plan-derived model.
// data, binary_data, labels and annotations are deliberately left as planned: the API
// server and admission webhooks can add keys of their own, and echoing them back would not
// match the plan, which Terraform rejects as an inconsistent result. Filtering them is
// Read's job.
func populateConfigMapFromResponse(model *ConfigMapV1Model, out *v1.ConfigMap) {
	model.ID = types.StringValue(kubernetes.BuildId(out.ObjectMeta))
	common.PopulateNamespacedMetadataFromResponse(&model.Metadata[0], out.ObjectMeta)
}
