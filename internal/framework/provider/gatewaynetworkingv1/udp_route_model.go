// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// udpRouteModel keeps desired fields typed while exposing controller status and API metadata.
type udpRouteModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *udpRouteSpec                    `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// udpRouteSpec mirrors the standard UDPRoute fields while preserving typed list values.
type udpRouteSpec struct {
	ParentRefs types.List `tfsdk:"parent_refs"`
	Rules      types.List `tfsdk:"rules"`
}

func (s udpRouteSpec) expand(ctx context.Context) (gatewayv1.UDPRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, udpRouteSpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.UDPRouteSpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown UDPRoute specification", "UDPRoute expansion requires a fully known specification.")
		return gatewayv1.UDPRouteSpec{}, diags
	}

	return gatewayv1.UDPRouteSpec{
		CommonRouteSpec: gatewayv1.CommonRouteSpec{
			ParentRefs: expandGatewayRouteParentRefs(ctx, s.ParentRefs, &diags),
		},
		Rules: expandGatewayL4RouteRules[gatewayv1.UDPRouteRule](ctx, s.Rules, &diags),
	}, diags
}

func flattenUDPRouteSpec(ctx context.Context, spec gatewayv1.UDPRouteSpec, prior *udpRouteSpec) (udpRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(udpRouteSpecTypes())
	if prior != nil {
		priorValue = gatewayObject(ctx, udpRouteSpecTypes(), *prior, &diags)
	}

	out := udpRouteSpec{
		ParentRefs: types.ListNull(types.ObjectType{AttrTypes: gatewayRouteParentRefTypes}),
		Rules:      types.ListNull(types.ObjectType{AttrTypes: gatewayL4RouteRuleTypes()}),
	}
	out.ParentRefs = flattenGatewayRouteParentRefs(ctx, spec.ParentRefs, gatewayPriorAttribute(priorValue, "parent_refs"), &diags)
	out.Rules = flattenGatewayL4RouteRules(ctx, spec.Rules, &diags)
	return out, diags
}

func validateUDPRouteSpec(ctx context.Context, spec udpRouteSpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateGatewayRouteParentRefs(ctx, spec.ParentRefs, "UDPRoute", &diags)
	validateGatewayL4RouteRules(ctx, spec.Rules, "UDPRoute", &diags)
	return diags
}
