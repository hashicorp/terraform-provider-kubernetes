// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type listenerSetModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *listenerSetSpec                 `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type listenerSetSpec struct {
	ParentRef types.Object `tfsdk:"parent_ref"`
	Listeners types.List   `tfsdk:"listeners"`
}

// expand converts the planned ListenerSet spec to API types. It rejects
// unresolved values and applies the API defaults for the parent reference.
func (s listenerSetSpec) expand(ctx context.Context) (gatewayv1.ListenerSetSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, listenerSetSpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.ListenerSetSpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown ListenerSet specification", "ListenerSet expansion requires a fully known specification.")
		return gatewayv1.ListenerSetSpec{}, diags
	}

	var parent gatewayReference
	if !gatewayDecode(ctx, s.ParentRef, &parent, &diags) {
		if !diags.HasError() {
			diags.AddError("Missing ListenerSet parent reference", "The required parent_ref must be known before ListenerSet expansion.")
		}
		return gatewayv1.ListenerSetSpec{}, diags
	}
	group := gatewayv1.Group(gatewayStringDefault(parent.Group, gatewayv1Group))
	kind := gatewayv1.Kind(gatewayStringDefault(parent.Kind, "Gateway"))
	out := gatewayv1.ListenerSetSpec{
		ParentRef: gatewayv1.ParentGatewayReference{
			Group: &group, Kind: &kind, Name: gatewayv1.ObjectName(parent.Name.ValueString()),
		},
	}
	if !parent.Namespace.IsNull() {
		namespace := gatewayv1.Namespace(parent.Namespace.ValueString())
		out.ParentRef.Namespace = &namespace
	}
	for _, listener := range expandGatewayListeners(ctx, s.Listeners, &diags) {
		out.Listeners = append(out.Listeners, gatewayv1.ListenerEntry(listener))
	}
	return out, diags
}

// flattenListenerSetSpec maps API fields back to Terraform while preserving
// ListenerSet listener ordering and prior-aware empty-value intent.
func flattenListenerSetSpec(ctx context.Context, spec gatewayv1.ListenerSetSpec, prior *listenerSetSpec) (listenerSetSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	previous := listenerSetSpec{
		ParentRef: types.ObjectNull(gatewayReferenceTypes),
		Listeners: types.ListNull(types.ObjectType{AttrTypes: gatewayListenerTypes}),
	}
	if prior != nil {
		previous = *prior
	}

	group := gatewayv1Group
	if spec.ParentRef.Group != nil {
		group = string(*spec.ParentRef.Group)
	}
	kind := "Gateway"
	if spec.ParentRef.Kind != nil {
		kind = string(*spec.ParentRef.Kind)
	}
	parent := flattenGatewayReference(gatewayv1.Group(group), gatewayv1.Kind(kind), spec.ParentRef.Name, spec.ParentRef.Namespace)
	out := listenerSetSpec{
		ParentRef: gatewayObject(ctx, gatewayReferenceTypes, parent, &diags),
	}
	listeners := make([]gatewayv1.Listener, 0, len(spec.Listeners))
	for _, listener := range spec.Listeners {
		listeners = append(listeners, gatewayv1.Listener(listener))
	}
	out.Listeners = flattenGatewayListeners(ctx, listeners, previous.Listeners, &diags)
	return out, diags
}

// flattenListenerSetStatus exposes the API conditions and per-listener status.
func flattenListenerSetStatus(ctx context.Context, status gatewayv1.ListenerSetStatus) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	shared, d := flattenStatus(ctx, gatewayv1.GatewayClassStatus{Conditions: status.Conditions})
	diags.Append(d...)
	listeners := make([]gatewayv1.ListenerStatus, 0, len(status.Listeners))
	for _, listener := range status.Listeners {
		listeners = append(listeners, gatewayv1.ListenerStatus(listener))
	}
	value, d := types.ObjectValue(listenerSetStatusTypes, map[string]attr.Value{
		"conditions": shared.Attributes()["conditions"],
		"listeners":  flattenGatewayListenerStatuses(ctx, listeners, &diags),
	})
	diags.Append(d...)
	return value, diags
}

// validateListenerSetSpec reuses the shared listener checks with the
// ListenerSet-specific owner text for duplicate names.
func validateListenerSetSpec(ctx context.Context, spec listenerSetSpec) diag.Diagnostics {
	return validateGatewayListeners(ctx, spec.Listeners, "ListenerSet")
}
