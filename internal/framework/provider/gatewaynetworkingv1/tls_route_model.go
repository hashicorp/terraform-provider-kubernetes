// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"net/netip"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// tlsRouteModel keeps desired fields typed while exposing controller status and API metadata.
type tlsRouteModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *tlsRouteSpec                    `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// tlsRouteSpec mirrors the standard TLSRoute fields while preserving typed list values.
type tlsRouteSpec struct {
	ParentRefs types.List `tfsdk:"parent_refs"`
	Hostnames  types.List `tfsdk:"hostnames"`
	Rules      types.List `tfsdk:"rules"`
}

func (s tlsRouteSpec) expand(ctx context.Context) (gatewayv1.TLSRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, tlsRouteSpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.TLSRouteSpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown TLSRoute specification", "TLSRoute expansion requires a fully known specification.")
		return gatewayv1.TLSRouteSpec{}, diags
	}

	return gatewayv1.TLSRouteSpec{
		CommonRouteSpec: gatewayv1.CommonRouteSpec{
			ParentRefs: expandGatewayRouteParentRefs(ctx, s.ParentRefs, &diags),
		},
		Hostnames: expandGatewayRouteHostnames(ctx, s.Hostnames, &diags),
		Rules:     expandGatewayL4RouteRules[gatewayv1.TLSRouteRule](ctx, s.Rules, &diags),
	}, diags
}

func flattenTLSRouteSpec(ctx context.Context, spec gatewayv1.TLSRouteSpec, prior *tlsRouteSpec) (tlsRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(tlsRouteSpecTypes())
	if prior != nil {
		priorValue = gatewayObject(ctx, tlsRouteSpecTypes(), *prior, &diags)
	}

	out := tlsRouteSpec{
		ParentRefs: types.ListNull(types.ObjectType{AttrTypes: gatewayRouteParentRefTypes}),
		Hostnames:  types.ListNull(types.StringType),
		Rules:      types.ListNull(types.ObjectType{AttrTypes: gatewayL4RouteRuleTypes()}),
	}
	out.ParentRefs = flattenGatewayRouteParentRefs(ctx, spec.ParentRefs, gatewayPriorAttribute(priorValue, "parent_refs"), &diags)
	out.Hostnames = flattenGatewayRouteHostnames(ctx, spec.Hostnames, gatewayPriorAttribute(priorValue, "hostnames"), &diags)
	out.Rules = flattenGatewayL4RouteRules(ctx, spec.Rules, &diags)
	return out, diags
}

func validateTLSRouteSpec(ctx context.Context, spec tlsRouteSpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateGatewayRouteParentRefs(ctx, spec.ParentRefs, "TLSRoute", &diags)

	if !spec.Hostnames.IsNull() && !spec.Hostnames.IsUnknown() {
		for index, value := range spec.Hostnames.Elements() {
			hostname, ok := value.(types.String)
			if !ok || hostname.IsNull() || hostname.IsUnknown() {
				continue
			}
			if tlsRouteHostnameIsIP(hostname.ValueString()) {
				diags.AddAttributeError(
					path.Root("spec").AtName("hostnames").AtListIndex(index),
					"Invalid TLSRoute hostname",
					"Hostnames cannot contain an IP address.",
				)
			}
		}
	}

	validateGatewayL4RouteRules(ctx, spec.Rules, "TLSRoute", &diags)
	return diags
}

func tlsRouteHostnameIsIP(s string) bool {
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Zone() == "" && !addr.Is4In6()
}
