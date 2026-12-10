// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type NodeTaintModel struct {
	ID           types.String             `tfsdk:"id"`
	Metadata     []NodeTaintMetadataModel `tfsdk:"metadata"`
	FieldManager types.String             `tfsdk:"field_manager"`
	Force        types.Bool               `tfsdk:"force"`
	Taint        []NodeTaintTaintModel    `tfsdk:"taint"`
}

// NodeTaintMetadataModel identifies the node. It is not common.MetadataModel: this resource
// taints a node it does not own, so it has no labels, annotations, uid or resource_version.
type NodeTaintMetadataModel struct {
	Name types.String `tfsdk:"name"`
}

type NodeTaintTaintModel struct {
	Key    types.String `tfsdk:"key"`
	Value  types.String `tfsdk:"value"`
	Effect types.String `tfsdk:"effect"`
}
