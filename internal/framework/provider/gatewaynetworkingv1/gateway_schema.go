// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	gatewayHostnamePattern = `^(\*\.)?` + gatewayDNSPattern + `$`
	gatewayKeyPattern      = `^(` + gatewayDNSPattern + `/)?([A-Za-z0-9][-A-Za-z0-9_.]{0,61})?[A-Za-z0-9]$`
)

// gatewayDefaultString applies a static default while keeping the string
// optional and configurable.
func gatewayDefaultString(a schema.StringAttribute, value string) schema.StringAttribute {
	a.Required, a.Optional, a.Computed = false, true, true
	a.Default = stringdefault.StaticString(value)
	return a
}

// gatewayPort constrains Gateway API port fields to the inclusive 1-65535
// range.
func gatewayPort() schema.Int64Attribute {
	return schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535)}}
}

// gatewayReferenceAttributes shares the reference shape; Secret references
// default to the core group and Secret kind.
func gatewayReferenceAttributes(secret bool) map[string]schema.Attribute {
	group := gatewayString(true, 0, 253, gatewayGroupPattern)
	kind := gatewayString(true, 1, 63, gatewayKindPattern)
	if secret {
		group = gatewayDefaultString(group, "")
		kind = gatewayDefaultString(kind, "Secret")
	}
	return map[string]schema.Attribute{
		"group": group, "kind": kind, "name": gatewayString(true, 1, 253, ""),
		"namespace": gatewayString(false, 1, 63, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`),
	}
}

// gatewayKindAttributes defaults an omitted route-kind group to the Gateway
// API group.
func gatewayKindAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"group": gatewayDefaultString(gatewayString(false, 0, 253, gatewayGroupPattern), gatewayv1Group),
		"kind":  gatewayString(true, 1, 63, gatewayKindPattern),
	}
}

const gatewayv1Group = "gateway.networking.k8s.io"

// gatewaySelectorSchema models the Kubernetes label selector used when
// namespaces are selected by labels.
func gatewaySelectorSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"match_labels": schema.MapAttribute{Optional: true, ElementType: types.StringType},
		"match_expressions": gatewayList(map[string]schema.Attribute{
			"key": gatewayString(true, 0, 0, ""), "operator": gatewayString(true, 0, 0, ""),
			"values": schema.ListAttribute{Optional: true, ElementType: types.StringType},
		}, false, 0, 0),
	}}
}

// gatewayNamespaceSchema shares the From/selector shape while varying the
// API-specific default and permitted From values for routes and listeners.
func gatewayNamespaceSchema(listeners bool) schema.SingleNestedAttribute {
	from := "Same"
	values := []string{"All", "Selector", "Same"}
	if listeners {
		from = "None"
		values = append(values, "None")
	}
	a := gatewayDefaultString(gatewayString(false, 0, 0, ""), from)
	a.Validators = []validator.String{stringvalidator.OneOf(values...)}
	return schema.SingleNestedAttribute{
		Optional: true, Computed: true,
		Attributes: map[string]schema.Attribute{"from": a, "selector": gatewaySelectorSchema()},
		Default: objectdefault.StaticValue(types.ObjectValueMust(gatewayNamespaceTypes, map[string]attr.Value{
			"from": types.StringValue(from), "selector": types.ObjectNull(gatewaySelectorTypes),
		})),
	}
}

// gatewayAllowedRoutesSchema supplies a non-null default because Kubernetes
// materializes allowedRoutes even when configuration omits the object.
func gatewayAllowedRoutesSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true, Computed: true,
		Attributes: map[string]schema.Attribute{
			"namespaces": gatewayNamespaceSchema(false),
			"kinds":      gatewayList(gatewayKindAttributes(), false, 0, 8),
		},
		// Default the enclosing objects too: Kubernetes injects allowedRoutes even
		// when the entire object is omitted or removed from configuration.
		Default: objectdefault.StaticValue(gatewayDefaultAllowedRoutes()),
	}
}

// gatewayTLSConfigSchema shares frontend validation fields and lets callers
// choose whether the nested TLS configuration is required.
func gatewayTLSConfigSchema(required bool) schema.SingleNestedAttribute {
	mode := gatewayDefaultString(gatewayString(false, 0, 0, ""), "AllowValidOnly")
	mode.Validators = []validator.String{stringvalidator.OneOf("AllowValidOnly", "AllowInsecureFallback")}
	return schema.SingleNestedAttribute{Required: required, Optional: !required, Attributes: map[string]schema.Attribute{
		"validation": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"ca_certificate_refs": gatewayList(gatewayReferenceAttributes(false), true, 1, 16),
			"mode":                mode,
		}},
	}}
}

// gatewaySpecSchema defines the desired Gateway API v1 shape; the data source
// reuses its attribute types so observed fields stay structurally aligned.
func gatewaySpecSchema() schema.SingleNestedAttribute {
	parameters := gatewayReferenceAttributes(false)
	delete(parameters, "namespace")
	mapKeys := []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(gatewayKeyPattern), "must be a qualified Kubernetes name")}
	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"gateway_class_name": gatewayString(true, 1, 253, ""),
			"listeners":          gatewayList(gatewayListenerAttributes(), true, 1, 64),
			"addresses": gatewayList(map[string]schema.Attribute{
				"type":  gatewayDefaultString(gatewayString(false, 1, 253, `^Hostname|IPAddress|NamedAddress|`+gatewayDNSPattern+`/[A-Za-z0-9/\-._~%!$&'()*+,;=:]+$`), "IPAddress"),
				"value": gatewayString(false, 0, 253, ""),
			}, false, 0, 16),
			"infrastructure": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
				"labels": schema.MapAttribute{Optional: true, ElementType: types.StringType, Validators: []validator.Map{
					mapvalidator.SizeAtMost(8), mapvalidator.KeysAre(mapKeys...),
					mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(63), stringvalidator.RegexMatches(regexp.MustCompile(`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`), "must be a label value")),
				}},
				"annotations": schema.MapAttribute{Optional: true, ElementType: types.StringType, Validators: []validator.Map{
					mapvalidator.SizeAtMost(16), mapvalidator.KeysAre(mapKeys...), mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(4096)),
				}},
				"parameters_ref": schema.SingleNestedAttribute{Optional: true, Attributes: parameters},
			}},
			"allowed_listeners": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
				"namespaces": gatewayNamespaceSchema(true),
			}},
			"tls": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
				"backend": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
					"client_certificate_ref": schema.SingleNestedAttribute{Optional: true, Attributes: gatewayReferenceAttributes(true)},
				}},
				"frontend": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
					"default": gatewayTLSConfigSchema(true),
					"per_port": gatewayList(map[string]schema.Attribute{
						"port": gatewayPort(), "tls": gatewayTLSConfigSchema(true),
					}, false, 0, 64),
				}},
			}},
		},
	}
}

func gatewayListenerAttributes() map[string]schema.Attribute {
	mode := gatewayDefaultString(gatewayString(false, 0, 0, ""), "Terminate")
	mode.Validators = []validator.String{stringvalidator.OneOf("Terminate", "Passthrough")}
	return map[string]schema.Attribute{
		"name":           gatewayString(true, 1, 253, "^"+gatewayDNSPattern+"$"),
		"hostname":       gatewayString(false, 1, 253, gatewayHostnamePattern),
		"port":           gatewayPort(),
		"protocol":       gatewayString(true, 1, 255, `^[a-zA-Z0-9]([-a-zA-Z0-9]*[a-zA-Z0-9])?$|`+gatewayDNSPattern+`/[A-Za-z0-9]+$`),
		"allowed_routes": gatewayAllowedRoutesSchema(),
		"tls": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"mode":             mode,
			"certificate_refs": gatewayList(gatewayReferenceAttributes(true), false, 0, 64),
			"options": schema.MapAttribute{Optional: true, ElementType: types.StringType, Validators: []validator.Map{
				mapvalidator.SizeAtMost(16),
				mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(4096)),
			}},
		}},
	}
}

// Keep the schema's value types available to the data source without duplicating
// the spec schema or introducing resource planning behavior there.
func gatewaySpecTypes() map[string]attr.Type {
	return gatewaySpecSchema().GetType().(types.ObjectType).AttrTypes
}
