// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

type VolumeAttributesClassModel struct {
	ID         types.String           `tfsdk:"id"`
	Metadata   []common.MetadataModel `tfsdk:"metadata"`
	DriverName types.String           `tfsdk:"driver_name"`
	Parameters types.Map              `tfsdk:"parameters"`
	Timeouts   timeouts.Value         `tfsdk:"timeouts"`
}
