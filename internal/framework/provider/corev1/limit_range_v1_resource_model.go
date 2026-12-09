// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// LimitRangeV1Model is the top-level Terraform state model for kubernetes_limit_range_v1.
type LimitRangeV1Model struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     []LimitRangeSpecModel            `tfsdk:"spec"`
}

// LimitRangeSpecModel matches the single-element list block for spec.
type LimitRangeSpecModel struct {
	Limit []LimitRangeItemModel `tfsdk:"limit"`
}

// LimitRangeItemModel matches one element of the spec.limit list block.
// The resource-quantity maps are types.Map of common.QuantityType, so the Framework can
// carry unknown values on Optional+Computed attributes (default_request) and compare
// quantities semantically.
type LimitRangeItemModel struct {
	Default              types.Map    `tfsdk:"default"`
	DefaultRequest       types.Map    `tfsdk:"default_request"`
	Max                  types.Map    `tfsdk:"max"`
	MaxLimitRequestRatio types.Map    `tfsdk:"max_limit_request_ratio"`
	Min                  types.Map    `tfsdk:"min"`
	Type                 types.String `tfsdk:"type"`
}

// sdkv2LimitRangeStateV0 is the frozen shape of kubernetes_limit_range (the deprecated
// alias) state as SDKv2 writes it at schema version 0. Used only by MoveState.
type sdkv2LimitRangeStateV0 struct {
	ID       string                             `json:"id"`
	Metadata []common.SDKv2NamespacedMetadataV0 `json:"metadata"`
	Spec     []sdkv2LimitRangeSpecV0            `json:"spec"`
}

type sdkv2LimitRangeSpecV0 struct {
	Limit []sdkv2LimitRangeItemV0 `json:"limit"`
}

type sdkv2LimitRangeItemV0 struct {
	Default              map[string]string `json:"default"`
	DefaultRequest       map[string]string `json:"default_request"`
	Max                  map[string]string `json:"max"`
	MaxLimitRequestRatio map[string]string `json:"max_limit_request_ratio"`
	Min                  map[string]string `json:"min"`
	Type                 string            `json:"type"`
}
