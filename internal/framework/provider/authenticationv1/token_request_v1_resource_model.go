// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package authenticationv1

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

type TokenRequestV1Model struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     types.List                       `tfsdk:"spec"`
	Token    types.String                     `tfsdk:"token"`
}

// spec and bound_object_ref are Optional+Computed, so they stay framework collection types:
// only those can hold the unknown value planned when the user omits them.
type tokenRequestV1SpecModel struct {
	Audiences         types.List  `tfsdk:"audiences"`
	BoundObjectRef    types.List  `tfsdk:"bound_object_ref"`
	ExpirationSeconds types.Int64 `tfsdk:"expiration_seconds"`
}

type tokenRequestV1BoundObjectRefModel struct {
	APIVersion types.String `tfsdk:"api_version"`
	Kind       types.String `tfsdk:"kind"`
	Name       types.String `tfsdk:"name"`
	UID        types.String `tfsdk:"uid"`
}

var tokenRequestV1BoundObjectRefAttrTypes = map[string]attr.Type{
	"api_version": types.StringType,
	"kind":        types.StringType,
	"name":        types.StringType,
	"uid":         types.StringType,
}

var tokenRequestV1SpecAttrTypes = map[string]attr.Type{
	"audiences":          types.ListType{ElemType: types.StringType},
	"bound_object_ref":   types.ListType{ElemType: types.ObjectType{AttrTypes: tokenRequestV1BoundObjectRefAttrTypes}},
	"expiration_seconds": types.Int64Type,
}
