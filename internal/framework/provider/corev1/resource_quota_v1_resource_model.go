// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// ResourceQuotaV1Model matches the schema in resource_quota_v1_resource_schema.go. A field
// with no matching attribute, or the reverse, is a decode error at plan time.
type ResourceQuotaV1Model struct {
	ID types.String `tfsdk:"id"`
	// Metadata and Spec are slices because the schema declares them as ListNestedBlocks:
	// SizeAtMost(1) constrains the value, not the type, so callers check the length before
	// indexing [0].
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     []ResourceQuotaSpecModel         `tfsdk:"spec"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type ResourceQuotaSpecModel struct {
	// Hard is a types.Map of common.QuantityType, so a quantity the API returns in canonical
	// form ("2Gi" for "2048Mi") keeps the user's spelling through semantic equality.
	Hard          types.Map                         `tfsdk:"hard"`
	Scopes        types.Set                         `tfsdk:"scopes"`
	ScopeSelector []ResourceQuotaScopeSelectorModel `tfsdk:"scope_selector"`
}

type ResourceQuotaScopeSelectorModel struct {
	MatchExpression []ResourceQuotaMatchExpressionModel `tfsdk:"match_expression"`
}

type ResourceQuotaMatchExpressionModel struct {
	ScopeName types.String `tfsdk:"scope_name"`
	Operator  types.String `tfsdk:"operator"`
	Values    types.Set    `tfsdk:"values"`
}

// sdkv2ResourceQuotaStateV0 is kubernetes_resource_quota state as SDKv2 stores it at schema
// version 0. It is frozen: it describes stored JSON, not this resource's schema.
//
// Types follow what the SDKv2 release wrote, checked against a live apply. Strings are "" when unset.
// Collections keep their null-vs-empty distinction: an unset scopes is null with a configured
// spec but [] when the whole spec is omitted, so they stay Go slices and maps, where nil and
// empty differ.
type sdkv2ResourceQuotaStateV0 struct {
	ID       string                             `json:"id"`
	Metadata []common.SDKv2NamespacedMetadataV0 `json:"metadata"`
	Spec     []sdkv2ResourceQuotaSpecV0         `json:"spec"`
	Timeouts *sdkv2ResourceQuotaTimeoutsV0      `json:"timeouts"`
}

type sdkv2ResourceQuotaSpecV0 struct {
	Hard          map[string]string                   `json:"hard"`
	Scopes        []string                            `json:"scopes"`
	ScopeSelector []sdkv2ResourceQuotaScopeSelectorV0 `json:"scope_selector"`
}

type sdkv2ResourceQuotaScopeSelectorV0 struct {
	MatchExpression []sdkv2ResourceQuotaMatchExpressionV0 `json:"match_expression"`
}

type sdkv2ResourceQuotaMatchExpressionV0 struct {
	ScopeName string   `json:"scope_name"`
	Operator  string   `json:"operator"`
	Values    []string `json:"values"`
}

// Create and Update are "" when the stored value is null, which is what an empty
// `timeouts {}` block produces. Both mean unset.
type sdkv2ResourceQuotaTimeoutsV0 struct {
	Create string `json:"create"`
	Update string `json:"update"`
}
