// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"math"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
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
	httpRouteParentRefTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType,
		"namespace": types.StringType, "port": types.Int64Type, "section_name": types.StringType,
	}
	httpRouteBackendObjectTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType,
		"namespace": types.StringType, "port": types.Int64Type,
	}
	httpRoutePathMatchTypes  = map[string]attr.Type{"type": types.StringType, "value": types.StringType}
	httpRouteValueMatchTypes = map[string]attr.Type{"name": types.StringType, "type": types.StringType, "value": types.StringType}
	httpRouteMatchTypes      = map[string]attr.Type{
		"path":         types.ObjectType{AttrTypes: httpRoutePathMatchTypes},
		"headers":      types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteValueMatchTypes}},
		"query_params": types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteValueMatchTypes}},
		"method":       types.StringType,
	}
	httpRouteHeaderTypes         = map[string]attr.Type{"name": types.StringType, "value": types.StringType}
	httpRouteHeaderModifierTypes = map[string]attr.Type{
		"set":    types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteHeaderTypes}},
		"add":    types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteHeaderTypes}},
		"remove": types.SetType{ElemType: types.StringType},
	}
	httpRouteFractionTypes = map[string]attr.Type{"numerator": types.Int64Type, "denominator": types.Int64Type}
	httpRouteMirrorTypes   = map[string]attr.Type{
		"backend_ref": types.ObjectType{AttrTypes: httpRouteBackendObjectTypes},
		"percent":     types.Int64Type,
		"fraction":    types.ObjectType{AttrTypes: httpRouteFractionTypes},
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
		"request_header_modifier":  types.ObjectType{AttrTypes: httpRouteHeaderModifierTypes},
		"response_header_modifier": types.ObjectType{AttrTypes: httpRouteHeaderModifierTypes},
		"request_mirror":           types.ObjectType{AttrTypes: httpRouteMirrorTypes},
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
	httpRouteParentStatusTypes = map[string]attr.Type{
		"parent_ref":      types.ObjectType{AttrTypes: httpRouteParentRefTypes},
		"controller_name": types.StringType,
		"conditions":      types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
	}
	httpRouteStatusTypes = map[string]attr.Type{
		"parents": types.ListType{ElemType: types.ObjectType{AttrTypes: httpRouteParentStatusTypes}},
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
		"headers":      types.ListNull(types.ObjectType{AttrTypes: httpRouteValueMatchTypes}),
		"query_params": types.ListNull(types.ObjectType{AttrTypes: httpRouteValueMatchTypes}),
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

// httpRouteOptionalPort is an optional port in the inclusive 1-65535 range.
func httpRouteOptionalPort() schema.Int64Attribute {
	port := gatewayPort()
	port.Required, port.Optional = false, true
	return port
}

// httpRouteInt32 is an optional integer limited to the given range. Fields
// that the API defines as unbounded int32 values use math.MaxInt32 as the
// maximum, so a larger Terraform number cannot wrap when it is converted.
func httpRouteInt32(minimum, maximum int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(minimum, maximum)}}
}

// httpRouteDefaultInt64 makes an integer optional and computed with the
// static default the API server applies when the field is omitted.
func httpRouteDefaultInt64(a schema.Int64Attribute, value int64) schema.Int64Attribute {
	a.Required, a.Optional, a.Computed = false, true, true
	a.Default = int64default.StaticInt64(value)
	return a
}

// httpRouteEnum is an optional string limited to the given values.
func httpRouteEnum(values ...string) schema.StringAttribute {
	a := gatewayString(false, 0, 0, "")
	a.Validators = []validator.String{stringvalidator.OneOf(values...)}
	return a
}

// httpRoutePreciseHostname is a hostname without a wildcard prefix, as used
// by the redirect and rewrite filters.
func httpRoutePreciseHostname() schema.StringAttribute {
	return gatewayString(false, 1, 253, "^"+gatewayDNSPattern+"$")
}

// httpRouteStringSet is an optional set of strings with a maximum size and
// per-element validators. The CRD declares these lists as sets.
func httpRouteStringSet(maximum int, elements ...validator.String) schema.SetAttribute {
	validators := []validator.Set{setvalidator.SizeAtMost(maximum)}
	if len(elements) > 0 {
		validators = append(validators, setvalidator.ValueStringsAre(elements...))
	}
	return schema.SetAttribute{Optional: true, ElementType: types.StringType, Validators: validators}
}

// httpRouteBackendObjectAttributes is the BackendObjectReference shape used
// by backend_refs and request_mirror. An omitted group and kind refer to a
// core Service, as the API defaults them.
func httpRouteBackendObjectAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	attributes["group"] = gatewayDefaultString(attributes["group"].(schema.StringAttribute), "")
	attributes["kind"] = gatewayDefaultString(attributes["kind"].(schema.StringAttribute), "Service")
	attributes["port"] = httpRouteOptionalPort()
	return attributes
}

// httpRouteParentRefAttributes is the ParentReference shape. An omitted
// group and kind refer to a Gateway, as the API defaults them.
func httpRouteParentRefAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	attributes["group"] = gatewayDefaultString(attributes["group"].(schema.StringAttribute), gatewayv1Group)
	attributes["kind"] = gatewayDefaultString(attributes["kind"].(schema.StringAttribute), "Gateway")
	attributes["port"] = httpRouteOptionalPort()
	attributes["section_name"] = gatewayString(false, 1, 253, "^"+gatewayDNSPattern+"$")
	return attributes
}

// httpRouteValueMatchSchema is the header or query parameter match list; the
// two differ only in the maximum value length.
func httpRouteValueMatchSchema(valueMax int) schema.ListNestedAttribute {
	typ := httpRouteEnum("Exact", "RegularExpression")
	return gatewayList(map[string]schema.Attribute{
		"name":  gatewayString(true, 1, 256, ""),
		"type":  gatewayDefaultString(typ, "Exact"),
		"value": gatewayString(true, 1, valueMax, ""),
	}, false, 0, 16)
}

// httpRouteMatchSchema is the rule matches list. The API matches every
// request when matches is omitted, so an explicit empty list is rejected and
// the default is the API's own default match.
func httpRouteMatchSchema() schema.ListNestedAttribute {
	matches := gatewayList(map[string]schema.Attribute{
		"path": schema.SingleNestedAttribute{
			Optional: true, Computed: true,
			Attributes: map[string]schema.Attribute{
				"type":  gatewayDefaultString(httpRouteEnum("Exact", "PathPrefix", "RegularExpression"), "PathPrefix"),
				"value": gatewayDefaultString(gatewayString(false, 0, 1024, ""), "/"),
			},
			Default: objectdefault.StaticValue(httpRouteDefaultPath()),
		},
		"headers":      httpRouteValueMatchSchema(4096),
		"query_params": httpRouteValueMatchSchema(1024),
		"method":       httpRouteEnum(httpRouteMethods...),
	}, false, 1, 64)
	matches.Computed = true
	matches.Description = "Conditions a request must meet to use this rule. Omit to match every request; an empty list is not allowed."
	matches.Default = listdefault.StaticValue(httpRouteDefaultMatches())
	return matches
}

// httpRouteHeaderModifierSchema is shared by the request and response header
// modifier filters.
func httpRouteHeaderModifierSchema() schema.SingleNestedAttribute {
	headers := func() schema.ListNestedAttribute {
		return gatewayList(map[string]schema.Attribute{
			"name": gatewayString(true, 1, 256, ""), "value": gatewayString(true, 1, 4096, ""),
		}, false, 0, 16)
	}
	return schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"set": headers(), "add": headers(), "remove": httpRouteStringSet(16),
	}}
}

// httpRoutePathModifierSchema is shared by the redirect and rewrite filters.
func httpRoutePathModifierSchema() schema.SingleNestedAttribute {
	typ := httpRouteEnum("ReplaceFullPath", "ReplacePrefixMatch")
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
	typ := httpRouteEnum(httpRouteFilterTypeValues...)
	typ.Required, typ.Optional = true, false
	extension := gatewayReferenceAttributes(false)
	delete(extension, "namespace")
	methods := append(append([]string{}, httpRouteMethods...), "*")
	filters := gatewayList(map[string]schema.Attribute{
		"type":                     typ,
		"request_header_modifier":  httpRouteHeaderModifierSchema(),
		"response_header_modifier": httpRouteHeaderModifierSchema(),
		"request_mirror": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"backend_ref": schema.SingleNestedAttribute{Required: true, Attributes: httpRouteBackendObjectAttributes()},
			"percent":     httpRouteInt32(0, 100),
			"fraction": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
				"numerator": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(0, math.MaxInt32)}},
				// Framework defaults apply only below a configured object, so
				// the denominator defaults only when fraction is set.
				"denominator": httpRouteDefaultInt64(httpRouteInt32(1, math.MaxInt32), 100),
			}},
		}},
		"request_redirect": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"scheme":   httpRouteEnum("http", "https"),
			"hostname": httpRoutePreciseHostname(),
			"path":     httpRoutePathModifierSchema(),
			"port":     httpRouteOptionalPort(),
			"status_code": httpRouteDefaultInt64(schema.Int64Attribute{
				Validators: []validator.Int64{int64validator.OneOf(301, 302, 303, 307, 308)},
			}, 302),
		}},
		"url_rewrite": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"hostname": httpRoutePreciseHostname(),
			"path":     httpRoutePathModifierSchema(),
		}},
		"extension_ref": schema.SingleNestedAttribute{Optional: true, Attributes: extension},
		"cors": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"allow_origins":     httpRouteStringSet(64, stringvalidator.LengthBetween(1, 253)),
			"allow_credentials": schema.BoolAttribute{Optional: true},
			"allow_methods":     httpRouteStringSet(9, stringvalidator.OneOf(methods...)),
			"allow_headers":     httpRouteStringSet(64, stringvalidator.LengthBetween(1, 256)),
			"expose_headers":    httpRouteStringSet(64, stringvalidator.LengthBetween(1, 256)),
			"max_age":           httpRouteDefaultInt64(httpRouteInt32(1, math.MaxInt32), 5),
		}},
	}, false, 0, 16)
	filters.Description = "Filters applied to matching requests, in order. Set type and the one matching member object, such as request_header_modifier for RequestHeaderModifier."
	return filters
}

// httpRouteRulesSchema is the rules list. An omitted list takes the API
// default of one rule that matches every request and has no backends.
func httpRouteRulesSchema() schema.ListNestedAttribute {
	backendRef := httpRouteBackendObjectAttributes()
	backendRef["weight"] = httpRouteDefaultInt64(httpRouteInt32(0, 1000000), 1)
	backendRef["filters"] = httpRouteFilterSchema()
	rules := gatewayList(map[string]schema.Attribute{
		"name":         gatewayString(false, 1, 253, "^"+gatewayDNSPattern+"$"),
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
			"parent_refs": gatewayList(httpRouteParentRefAttributes(), false, 0, 32),
			"hostnames": schema.ListAttribute{Optional: true, ElementType: types.StringType, Validators: []validator.List{
				listvalidator.SizeAtMost(16),
				listvalidator.ValueStringsAre(
					stringvalidator.LengthBetween(1, 253),
					stringvalidator.RegexMatches(regexp.MustCompile(gatewayHostnamePattern), "must be a hostname, optionally prefixed with '*.'"),
				),
			}},
			"rules": httpRouteRulesSchema(),
		},
	}
}

// httpRouteSpecTypes exposes the spec value types to the data source and the
// model without duplicating the schema.
func httpRouteSpecTypes() map[string]attr.Type {
	return httpRouteSpecSchema().GetType().(types.ObjectType).AttrTypes
}
