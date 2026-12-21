// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type AnnotationsModel struct {
	ID                  types.String               `tfsdk:"id"`
	APIVersion          types.String               `tfsdk:"api_version"`
	Kind                types.String               `tfsdk:"kind"`
	Metadata            []AnnotationsMetadataModel `tfsdk:"metadata"`
	Annotations         types.Map                  `tfsdk:"annotations"`
	TemplateAnnotations types.Map                  `tfsdk:"template_annotations"`
	Force               types.Bool                 `tfsdk:"force"`
	FieldManager        types.String               `tfsdk:"field_manager"`
}

// AnnotationsMetadataModel identifies the target object. It is not common.MetadataModel:
// this resource annotates an object it does not own, so it has no labels, uid or
// resource_version of its own.
type AnnotationsMetadataModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}
