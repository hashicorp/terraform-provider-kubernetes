// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// tcpRouteSpecSchema defines the desired Gateway API v1 TCPRoute fields.
func tcpRouteSpecSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"parent_refs": gatewayList(gatewayRouteParentRefAttributes(), false, 0, 32),
			"rules":       gatewayL4RouteRulesSchema(),
		},
	}
}

// tcpRouteSpecTypes derives the value types from the schema for model conversion.
func tcpRouteSpecTypes() map[string]attr.Type {
	return tcpRouteSpecSchema().GetType().(types.ObjectType).AttrTypes
}
