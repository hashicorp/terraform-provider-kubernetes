// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// listenerSetSpecSchema models the desired Gateway API v1 ListenerSet shape.
func listenerSetSpecSchema() schema.SingleNestedAttribute {
	parentRef := gatewayReferenceAttributes(false)
	parentRef["group"] = gatewayDefaultString(gatewayString(false, 0, 253, gatewayGroupPattern), gatewayv1Group)
	parentRef["kind"] = gatewayDefaultString(gatewayString(false, 1, 63, gatewayKindPattern), "Gateway")

	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 ListenerSet specification.",
		Attributes: map[string]schema.Attribute{
			"parent_ref": schema.SingleNestedAttribute{Required: true, Attributes: parentRef},
			"listeners":  gatewayList(gatewayListenerAttributes(), true, 1, 64),
		},
	}
}

// listenerSetSpecTypes provides the shared object type for resource expansion
// and data-source flattening.
func listenerSetSpecTypes() map[string]attr.Type {
	return listenerSetSpecSchema().GetType().(types.ObjectType).AttrTypes
}

var listenerSetStatusTypes = map[string]attr.Type{
	"conditions": types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
	"listeners":  types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayListenerStatusTypes}},
}
