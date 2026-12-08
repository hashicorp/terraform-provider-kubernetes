// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// tlsRouteSpecSchema defines the desired Gateway API v1 TLSRoute fields.
func tlsRouteSpecSchema() schema.SingleNestedAttribute {
	hostnames := schema.ListAttribute{
		Required:    true,
		ElementType: types.StringType,
		Description: "Hostnames matched against the TLS SNI. Configure 1–1024 entries; an optional leading *. wildcard label is allowed. IP addresses are not allowed.",
		Validators: []validator.List{
			listvalidator.SizeAtLeast(1),
			listvalidator.SizeAtMost(1024),
			listvalidator.ValueStringsAre(
				stringvalidator.LengthBetween(1, 253),
				stringvalidator.RegexMatches(regexp.MustCompile(gatewayHostnamePattern), "must be a hostname, optionally prefixed with '*.'"),
			),
		},
	}

	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"parent_refs": gatewayList(gatewayRouteParentRefAttributes(), false, 0, 32),
			"hostnames":   hostnames,
			"rules":       gatewayL4RouteRulesSchema(),
		},
	}
}

// tlsRouteSpecTypes derives the value types from the schema for model conversion.
func tlsRouteSpecTypes() map[string]attr.Type {
	return tlsRouteSpecSchema().GetType().(types.ObjectType).AttrTypes
}
