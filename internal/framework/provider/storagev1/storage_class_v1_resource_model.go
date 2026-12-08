// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// StorageClassModel is the top-level Terraform state model for
// kubernetes_storage_class_v1.
type StorageClassModel struct {
	ID                   types.String           `tfsdk:"id"`
	Metadata             []common.MetadataModel `tfsdk:"metadata"`
	StorageProvisioner   types.String           `tfsdk:"storage_provisioner"`
	Parameters           types.Map              `tfsdk:"parameters"`
	ReclaimPolicy        types.String           `tfsdk:"reclaim_policy"`
	VolumeBindingMode    types.String           `tfsdk:"volume_binding_mode"`
	AllowVolumeExpansion types.Bool             `tfsdk:"allow_volume_expansion"`
	// MountOptions is a Set of strings — order is not significant.
	MountOptions types.Set `tfsdk:"mount_options"`
	// AllowedTopologies is MaxItems:1 — modelled as a slice to match the
	// ListNestedBlock HCL path metadata.0.* convention.
	AllowedTopologies []AllowedTopologyModel `tfsdk:"allowed_topologies"`
}

// AllowedTopologyModel represents one allowed_topologies block.
// The SDKv2 schema allows MaxItems:1 so the slice will always have 0 or 1 elements.
type AllowedTopologyModel struct {
	MatchLabelExpressions []MatchLabelExpressionModel `tfsdk:"match_label_expressions"`
}

// MatchLabelExpressionModel represents one match_label_expressions entry.
// values is a Set of strings — order is not significant.
type MatchLabelExpressionModel struct {
	Key    types.String `tfsdk:"key"`
	Values types.Set    `tfsdk:"values"`
}

// sdkv2StorageClassStateV0 is kubernetes_storage_class state as SDKv2 stores it at schema
// version 0. It is frozen: it describes stored JSON, not this resource's schema.
// SDKv2 writes a TypeSet as a plain JSON array, so element order is not meaningful.
type sdkv2StorageClassStateV0 struct {
	ID                   string                   `json:"id"`
	Metadata             []common.SDKv2MetadataV0 `json:"metadata"`
	StorageProvisioner   string                   `json:"storage_provisioner"`
	Parameters           map[string]string        `json:"parameters"`
	ReclaimPolicy        string                   `json:"reclaim_policy"`
	VolumeBindingMode    string                   `json:"volume_binding_mode"`
	AllowVolumeExpansion bool                     `json:"allow_volume_expansion"`
	MountOptions         []string                 `json:"mount_options"`
	AllowedTopologies    []sdkv2AllowedTopologyV0 `json:"allowed_topologies"`
}

type sdkv2AllowedTopologyV0 struct {
	MatchLabelExpressions []sdkv2MatchLabelExpressionV0 `json:"match_label_expressions"`
}

type sdkv2MatchLabelExpressionV0 struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}
