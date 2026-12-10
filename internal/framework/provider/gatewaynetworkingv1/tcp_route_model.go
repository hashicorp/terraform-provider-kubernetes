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

// tcpRouteModel keeps desired fields typed while exposing controller status and API metadata.
type tcpRouteModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *tcpRouteSpec                    `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// tcpRouteSpec mirrors the standard TCPRoute fields while preserving typed list values.
type tcpRouteSpec struct {
	ParentRefs types.List `tfsdk:"parent_refs"`
	Rules      types.List `tfsdk:"rules"`
}

func (s tcpRouteSpec) expand(ctx context.Context) (gatewayv1.TCPRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, tcpRouteSpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.TCPRouteSpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown TCPRoute specification", "TCPRoute expansion requires a fully known specification.")
		return gatewayv1.TCPRouteSpec{}, diags
	}

	return gatewayv1.TCPRouteSpec{
		CommonRouteSpec: gatewayv1.CommonRouteSpec{
			ParentRefs: expandGatewayRouteParentRefs(ctx, s.ParentRefs, &diags),
		},
		Rules: expandGatewayL4RouteRules[gatewayv1.TCPRouteRule](ctx, s.Rules, &diags),
	}, diags
}

func flattenTCPRouteSpec(ctx context.Context, spec gatewayv1.TCPRouteSpec, prior *tcpRouteSpec) (tcpRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(tcpRouteSpecTypes())
	if prior != nil {
		priorValue = gatewayObject(ctx, tcpRouteSpecTypes(), *prior, &diags)
	}

	out := tcpRouteSpec{
		ParentRefs: types.ListNull(types.ObjectType{AttrTypes: gatewayRouteParentRefTypes}),
		Rules:      types.ListNull(types.ObjectType{AttrTypes: gatewayL4RouteRuleTypes()}),
	}
	out.ParentRefs = flattenGatewayRouteParentRefs(ctx, spec.ParentRefs, gatewayPriorAttribute(priorValue, "parent_refs"), &diags)
	out.Rules = flattenGatewayL4RouteRules(ctx, spec.Rules, &diags)
	return out, diags
}

func validateTCPRouteSpec(ctx context.Context, spec tcpRouteSpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateGatewayRouteParentRefs(ctx, spec.ParentRefs, "TCPRoute", &diags)
	validateGatewayL4RouteRules(ctx, spec.Rules, "TCPRoute", &diags)
	return diags
}
