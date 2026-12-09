// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// SecretV1DataModel is the state of kubernetes_secret_v1_data.
type SecretV1DataModel struct {
	ID types.String `tfsdk:"id"`
	// Metadata is a slice because the schema declares metadata as a ListNestedBlock.
	// The validators constrain it to exactly one element; callers index [0].
	Metadata     []SecretV1DataMetadataModel `tfsdk:"metadata"`
	Data         types.Map                   `tfsdk:"data"`
	Force        types.Bool                  `tfsdk:"force"`
	FieldManager types.String                `tfsdk:"field_manager"`
}

// SecretV1DataMetadataModel is the metadata block of kubernetes_secret_v1_data. The SDKv2
// block has only name and namespace (it names the Secret to patch), so the common metadata
// models, which carry labels, annotations and server-set fields, do not fit.
type SecretV1DataMetadataModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}
