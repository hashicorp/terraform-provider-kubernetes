// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type ConfigMapV1DataModel struct {
	ID           types.String                   `tfsdk:"id"`
	Metadata     []ConfigMapV1DataMetadataModel `tfsdk:"metadata"`
	Data         types.Map                      `tfsdk:"data"`
	Force        types.Bool                     `tfsdk:"force"`
	FieldManager types.String                   `tfsdk:"field_manager"`
}

type ConfigMapV1DataMetadataModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}
