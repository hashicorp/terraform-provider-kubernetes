// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"math"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	// httpRouteFilterTypeValues lists the Standard-channel filter types in CRD
	// order; the experimental ExternalAuth type is not in the Standard CRD.
	httpRouteFilterTypeValues = []string{"RequestHeaderModifier", "ResponseHeaderModifier", "RequestMirror", "RequestRedirect", "URLRewrite", "ExtensionRef", "CORS"}
	httpRouteMethods          = []string{"GET", "HEAD", "POST", "PUT", "DELETE", "CONNECT", "OPTIONS", "TRACE", "PATCH"}
)

// The attribute types are written out, as for Gateway, because the static
// defaults and the flatteners need them. The framework rejects a default
// whose type differs from its attribute's schema type when it builds the
// provider schema, so drift between these maps and the schema fails
// TestGatewayClassMuxRegistration.
var (
	httpRoutePathMatchTypes = map[string]attr.Type{"type": types.StringType, "value": types.StringType}
	httpRouteMatchTypes     = map[string]attr.Type{
		"path":         types.ObjectType{AttrTypes: httpRoutePathMatchTypes},
		"headers":      types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes}},
		"query_params": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes}},
		"method":       types.StringType,
	}
	httpRoutePathModifierTypes = map[string]attr.Type{
		"type": types.StringType, "replace_full_path": types.StringType, "replace_prefix_match": types.StringType,
	}
	httpRouteRedirectTypes = map[string]attr.Type{
		"scheme": types.StringType, "hostname": types.StringType,
		"path": types.ObjectType{AttrTypes: httpRoutePathModifierTypes},
		"port": types.Int64Type, "status_code": types.Int64Type,
	}
	httpRouteRewriteTypes = map[string]attr.Type{
		"hostname": types.StringType, "path": types.ObjectType{AttrTypes: httpRoutePathModifierTypes},
	}
	httpRouteCORSTypes = map[string]attr.Type{
		"allow_origins":     types.SetType{ElemType: types.StringType},
		"allow_credentials": types.BoolType,
		"allow_methods":     types.SetType{ElemType: types.StringType},
		"allow_headers":     types.SetType{ElemType: types.StringType},
		"expose_headers":    types.SetType{ElemType: types.StringType},
		"max_age":           types.Int64Type,
	}
	// extension_ref has the same group/kind/name shape as the Gateway
	// infrastructure parameters_ref, so it reuses gatewayParametersTypes.
	httpRouteFilterTypes = map[string]attr.Type{
		"type":                     types.StringType,
		"request_header_modifier":  types.ObjectType{AttrTypes: gatewayRouteHeaderModifierTypes},
		"response_header_modifier": types.ObjectType{AttrTypes: gatewayRouteHeaderModifierTypes},
		"request_mirror":           types.ObjectType{AttrTypes: gatewayRouteMirrorTypes},
		"request_redirect":         types.ObjectType{AttrTypes: httpRouteRedirectTypes},
		"url_rewrite":              types.ObjectType{AttrTypes: httpRouteRewriteTypes},
		"extension_ref":            types.ObjectType{AttrTypes: gatewayParametersTypes},
		"cors":                     types.ObjectType{AttrTypes: httpRouteCORSTypes},
	}
	httpRouteBackendRefTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType,
		"namespace": types.StringType, "port": types.Int64Type, "weight": types.Int64Type,
		"filters": types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteFilterTypes}},
	}
	httpRouteTimeoutsTypes = map[string]attr.Type{"request": types.StringType, "backend_request": types.StringType}
	httpRouteRuleTypes     = map[string]attr.Type{
		"name":         types.StringType,
		"matches":      types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteMatchTypes}},
		"filters":      types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteFilterTypes}},
		"backend_refs": types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteBackendRefTypes}},
		"timeouts":     types.ObjectType{AttrTypes: httpRouteTimeoutsTypes},
	}
)

// httpRouteDefaultPath is the path match the API server applies when a match
// omits path: a PathPrefix match on "/".
func httpRouteDefaultPath() types.Object {
	return types.ObjectValueMust(httpRoutePathMatchTypes, map[string]attr.Value{
		"type": types.StringValue("PathPrefix"), "value": types.StringValue("/"),
	})
}

// httpRouteDefaultMatches is the API default for an omitted matches list.
// Framework defaults are not applied inside a default value, so every
// nested attribute is set here explicitly.
func httpRouteDefaultMatches() types.List {
	match := types.ObjectValueMust(httpRouteMatchTypes, map[string]attr.Value{
		"path":         httpRouteDefaultPath(),
		"headers":      types.ListNull(types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes}),
		"query_params": types.ListNull(types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes}),
		"method":       types.StringNull(),
	})
	return types.ListValueMust(types.ObjectType{AttrTypes: httpRouteMatchTypes}, []attr.Value{match})
}

// httpRouteDefaultRules is the API default for an omitted rules list: one
// rule with the default match and no backends.
func httpRouteDefaultRules() types.List {
	rule := types.ObjectValueMust(httpRouteRuleTypes, map[string]attr.Value{
		"name":         types.StringNull(),
		"matches":      httpRouteDefaultMatches(),
		"filters":      types.ListNull(types.ObjectType{AttrTypes: httpRouteFilterTypes}),
		"backend_refs": types.ListNull(types.ObjectType{AttrTypes: httpRouteBackendRefTypes}),
		"timeouts":     types.ObjectNull(httpRouteTimeoutsTypes),
	})
	return types.ListValueMust(types.ObjectType{AttrTypes: httpRouteRuleTypes}, []attr.Value{rule})
}

// httpRouteMatchSchema is the rule matches list. The API matches every
// request when matches is omitted, so an explicit empty list is rejected and
// the default is the API's own default match.
func httpRouteMatchSchema() schema.ListNestedAttribute {
	matches := gatewayList(map[string]schema.Attribute{
		"path": schema.SingleNestedAttribute{
			Optional: true, Computed: true,
			Attributes: map[string]schema.Attribute{
				"type":  gatewayDefaultString(gatewayRouteEnum("Exact", "PathPrefix", "RegularExpression"), "PathPrefix"),
				"value": gatewayDefaultString(gatewayString(false, 0, 1024, ""), "/"),
			},
			Default: objectdefault.StaticValue(httpRouteDefaultPath()),
		},
		"headers":      gatewayRouteValueMatchSchema(4096),
		"query_params": gatewayRouteValueMatchSchema(1024),
		"method":       gatewayRouteEnum(httpRouteMethods...),
	}, false, 1, 64)
	matches.Computed = true
	matches.Description = "Conditions a request must meet to use this rule. Omit to match every request; an empty list is not allowed."
	matches.Default = listdefault.StaticValue(httpRouteDefaultMatches())
	return matches
}

// httpRoutePathModifierSchema is shared by the redirect and rewrite filters.
func httpRoutePathModifierSchema() schema.SingleNestedAttribute {
	typ := gatewayRouteEnum("ReplaceFullPath", "ReplacePrefixMatch")
	typ.Required, typ.Optional = true, false
	return schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"type":                 typ,
		"replace_full_path":    gatewayString(false, 0, 1024, ""),
		"replace_prefix_match": gatewayString(false, 0, 1024, ""),
	}}
}

// httpRouteFilterSchema is the filter list used both by rules and by
// backend_refs. Each filter is a tagged union: type names the one member
// object that must be set.
func httpRouteFilterSchema() schema.ListNestedAttribute {
	typ := gatewayRouteEnum(httpRouteFilterTypeValues...)
	typ.Required, typ.Optional = true, false
	methods := append(append([]string{}, httpRouteMethods...), "*")
	filters := gatewayList(map[string]schema.Attribute{
		"type":                     typ,
		"request_header_modifier":  gatewayRouteHeaderModifierSchema(),
		"response_header_modifier": gatewayRouteHeaderModifierSchema(),
		"request_mirror":           gatewayRouteMirrorSchema(),
		"request_redirect": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"scheme":   gatewayRouteEnum("http", "https"),
			"hostname": gatewayRoutePreciseHostname(),
			"path":     httpRoutePathModifierSchema(),
			"port":     gatewayRouteOptionalPort(),
			"status_code": gatewayRouteDefaultInt64(schema.Int64Attribute{
				Validators: []validator.Int64{int64validator.OneOf(301, 302, 303, 307, 308)},
			}, 302),
		}},
		"url_rewrite": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"hostname": gatewayRoutePreciseHostname(),
			"path":     httpRoutePathModifierSchema(),
		}},
		"extension_ref": gatewayRouteExtensionRefSchema(),
		"cors": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"allow_origins":     gatewayRouteStringSet(64, stringvalidator.LengthBetween(1, 253)),
			"allow_credentials": schema.BoolAttribute{Optional: true},
			"allow_methods":     gatewayRouteStringSet(9, stringvalidator.OneOf(methods...)),
			"allow_headers":     gatewayRouteStringSet(64, stringvalidator.LengthBetween(1, 256)),
			"expose_headers":    gatewayRouteStringSet(64, stringvalidator.LengthBetween(1, 256)),
			"max_age":           gatewayRouteDefaultInt64(gatewayRouteInt32(1, math.MaxInt32), 5),
		}},
	}, false, 0, 16)
	filters.Description = "Filters applied to matching requests, in order. Set type and the one matching member object, such as request_header_modifier for RequestHeaderModifier."
	return filters
}

// httpRouteRulesSchema is the rules list. An omitted list takes the API
// default of one rule that matches every request and has no backends.
func httpRouteRulesSchema() schema.ListNestedAttribute {
	backendRef := gatewayRouteBackendRefAttributes()
	backendRef["filters"] = httpRouteFilterSchema()
	rules := gatewayList(map[string]schema.Attribute{
		"name":         gatewayRouteSectionName(),
		"matches":      httpRouteMatchSchema(),
		"filters":      httpRouteFilterSchema(),
		"backend_refs": gatewayList(backendRef, false, 0, 16),
		"timeouts": schema.SingleNestedAttribute{
			Optional:    true,
			Description: "HTTP request timeouts, as Gateway API durations such as 10s or 1m30s. These are not Terraform operation timeouts.",
			Attributes: map[string]schema.Attribute{
				"request": gatewayString(false, 0, 0, ""), "backend_request": gatewayString(false, 0, 0, ""),
			},
		},
	}, false, 1, 16)
	rules.Computed = true
	rules.Default = listdefault.StaticValue(httpRouteDefaultRules())
	return rules
}

// httpRouteSpecSchema defines the desired HTTPRoute API v1 shape; the data
// source reuses its attribute types so observed fields stay aligned.
func httpRouteSpecSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"parent_refs": gatewayList(gatewayRouteParentRefAttributes(), false, 0, 32),
			"hostnames":   gatewayRouteHostnamesSchema(),
			"rules":       httpRouteRulesSchema(),
		},
	}
}

// httpRouteSpecTypes exposes the spec value types to the data source and the
// model without duplicating the schema.
func httpRouteSpecTypes() map[string]attr.Type {
	return httpRouteSpecSchema().GetType().(types.ObjectType).AttrTypes
}
