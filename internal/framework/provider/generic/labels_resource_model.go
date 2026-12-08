// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type LabelsModel struct {
	ID           types.String          `tfsdk:"id"`
	APIVersion   types.String          `tfsdk:"api_version"`
	Kind         types.String          `tfsdk:"kind"`
	Metadata     []LabelsMetadataModel `tfsdk:"metadata"`
	Labels       types.Map             `tfsdk:"labels"`
	Force        types.Bool            `tfsdk:"force"`
	FieldManager types.String          `tfsdk:"field_manager"`
}

// LabelsMetadataModel identifies the target object. It is not common.MetadataModel: this
// resource labels an object it does not own, so it has no annotations, uid or
// resource_version of its own.
type LabelsMetadataModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}
