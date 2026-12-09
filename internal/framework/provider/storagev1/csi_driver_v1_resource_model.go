// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

type CSIDriverV1Model struct {
	ID       types.String           `tfsdk:"id"`
	Metadata []common.MetadataModel `tfsdk:"metadata"`
	Spec     []CSIDriverV1SpecModel `tfsdk:"spec"`
}
type CSIDriverV1SpecModel struct {
	AttachRequired       types.Bool   `tfsdk:"attach_required"`
	VolumeLifecycleModes types.List   `tfsdk:"volume_lifecycle_modes"`
	PodInfoOnMount       types.Bool   `tfsdk:"pod_info_on_mount"`
	FSGroupPolicy        types.String `tfsdk:"fs_group_policy"`
}

// sdkv2CSIDriverStateV0 is kubernetes_csi_driver state as SDKv2 stores it at schema
// version 0. It describes stored JSON rather than this resource's schema, so it must not
// follow schema changes. SDKv2 writes "" and false for unset primitives; maps stay Go
// maps because SDKv2 does distinguish a null map from an empty one.
type sdkv2CSIDriverStateV0 struct {
	ID       string                   `json:"id"`
	Metadata []common.SDKv2MetadataV0 `json:"metadata"`
	Spec     []sdkv2CSIDriverSpecV0   `json:"spec"`
}

type sdkv2CSIDriverSpecV0 struct {
	AttachRequired       *bool    `json:"attach_required"`
	PodInfoOnMount       bool     `json:"pod_info_on_mount"`
	VolumeLifecycleModes []string `json:"volume_lifecycle_modes"`
}
