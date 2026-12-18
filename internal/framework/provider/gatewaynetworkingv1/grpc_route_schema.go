// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// grpcRouteFilterTypeValues lists the Standard-channel filter types, and
// grpcRouteFilterMembers the member object each one requires, at the same
// index.
var (
	grpcRouteFilterTypeValues = []string{"RequestHeaderModifier", "ResponseHeaderModifier", "RequestMirror", "ExtensionRef"}
	grpcRouteFilterMembers    = []string{"request_header_modifier", "response_header_modifier", "request_mirror", "extension_ref"}
)

// The attribute types are read from the schema, so the flatteners and the
// data source cannot drift from it.
var (
	grpcRouteSpecTypes        = grpcRouteSpecSchema().GetType().(types.ObjectType).AttrTypes
	grpcRouteRuleTypes        = grpcRouteElementTypes(grpcRouteSpecTypes["rules"])
	grpcRouteMatchTypes       = grpcRouteElementTypes(grpcRouteRuleTypes["matches"])
	grpcRouteMethodMatchTypes = grpcRouteMatchTypes["method"].(types.ObjectType).AttrTypes
	grpcRouteFilterTypes      = grpcRouteElementTypes(grpcRouteRuleTypes["filters"])
	grpcRouteBackendRefTypes  = grpcRouteElementTypes(grpcRouteRuleTypes["backend_refs"])
)

// grpcRouteElementTypes returns the attribute types of a list's nested object.
func grpcRouteElementTypes(list attr.Type) map[string]attr.Type {
	return list.(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

// grpcRouteMatchSchema is the rule matches list. Unlike HTTPRoute, the API has
// no default match, so an omitted list stays null and matches every request.
func grpcRouteMatchSchema() schema.ListNestedAttribute {
	matches := gatewayList(map[string]schema.Attribute{
		"method": schema.SingleNestedAttribute{
			Optional:    true,
			Description: "gRPC service and method to match. Set service, method, or both.",
			Attributes: map[string]schema.Attribute{
				"type":    gatewayDefaultString(gatewayRouteEnum("Exact", "RegularExpression"), "Exact"),
				"service": gatewayString(false, 0, 1024, ""),
				"method":  gatewayString(false, 0, 1024, ""),
			},
		},
		"headers": gatewayRouteValueMatchSchema(4096),
	}, false, 0, 64)
	matches.Description = "Conditions a request must meet to use this rule. A request needs to satisfy only one entry. Omit to match every request."
	return matches
}

// grpcRouteFilterSchema is the filter list used both by rules and by
// backend_refs. Each filter is a tagged union: type names the one member
// object that must be set.
func grpcRouteFilterSchema() schema.ListNestedAttribute {
	typ := gatewayRouteEnum(grpcRouteFilterTypeValues...)
	typ.Required, typ.Optional = true, false
	filters := gatewayList(map[string]schema.Attribute{
		"type":                     typ,
		"request_header_modifier":  gatewayRouteHeaderModifierSchema(),
		"response_header_modifier": gatewayRouteHeaderModifierSchema(),
		"request_mirror":           gatewayRouteMirrorSchema(),
		"extension_ref":            gatewayRouteExtensionRefSchema(),
	}, false, 0, 16)
	filters.Description = "Filters applied to matching requests. Set type and the one matching member object, such as request_header_modifier for RequestHeaderModifier."
	return filters
}

// grpcRouteRulesSchema is the rules list. The API applies no default rule.
func grpcRouteRulesSchema() schema.ListNestedAttribute {
	backendRef := gatewayRouteBackendRefAttributes()
	backendRef["filters"] = grpcRouteFilterSchema()
	return gatewayList(map[string]schema.Attribute{
		"name":         gatewayRouteSectionName(),
		"matches":      grpcRouteMatchSchema(),
		"filters":      grpcRouteFilterSchema(),
		"backend_refs": gatewayList(backendRef, false, 0, 16),
	}, false, 0, 16)
}

// grpcRouteSpecSchema defines the desired GRPCRoute API v1 shape; the data
// source reuses its attribute types so observed fields stay aligned.
func grpcRouteSpecSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"parent_refs": gatewayList(gatewayRouteParentRefAttributes(), false, 0, 32),
			"hostnames":   gatewayRouteHostnamesSchema(),
			"rules":       grpcRouteRulesSchema(),
		},
	}
}
