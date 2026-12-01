// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// referenceGrantModel is the typed Framework state shared by resource
// operations.
type referenceGrantModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *referenceGrantSpec              `tfsdk:"spec"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// referenceGrantSpec stores the source and target permission lists as
// Framework values.
type referenceGrantSpec struct {
	From types.List `tfsdk:"from"`
	To   types.List `tfsdk:"to"`
}

// referenceGrantFrom identifies a source group, kind and namespace permitted
// to reference objects in the grant namespace.
type referenceGrantFrom struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Namespace types.String `tfsdk:"namespace"`
}

// referenceGrantTo identifies a target group and kind, with an optional
// object name.
type referenceGrantTo struct {
	Group types.String `tfsdk:"group"`
	Kind  types.String `tfsdk:"kind"`
	Name  types.String `tfsdk:"name"`
}

// referenceGrantSpecSchema models additive source and target permissions; an
// omitted target name allows all matching objects in the grant namespace.
func referenceGrantSpecSchema() schema.SingleNestedAttribute {
	group := gatewayString(true, 0, 253, gatewayGroupPattern)
	group.Description = "API group, at most 253 characters. Use an empty string for the core API group."
	kind := gatewayString(true, 1, 63, gatewayKindPattern)
	kind.Description = "Kubernetes kind, 1 to 63 characters. Additional kinds depend on controller support."
	namespace := gatewayString(true, 1, 63, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	namespace.Description = "Namespace of the referencing objects, 1 to 63 characters."
	from := gatewayList(map[string]schema.Attribute{
		"group": group, "kind": kind, "namespace": namespace,
	}, true, 1, 16)
	from.Description = "One to sixteen trusted sources. Entries are combined using OR."
	to := gatewayList(map[string]schema.Attribute{
		"group": group, "kind": kind,
		"name": schema.StringAttribute{
			Optional:    true,
			Description: "Target object name, 1 to 253 characters. Omission allows all objects of this group and kind in the grant's namespace.",
			Validators:  gatewayString(false, 1, 253, "").Validators,
		},
	}, true, 1, 16)
	to.Description = "One to sixteen permitted targets in the grant's namespace. Entries are combined using OR."
	return schema.SingleNestedAttribute{
		Required: true, Description: "Additive permissions for references into this object's namespace. From and to entries are not paired by index.",
		Attributes: map[string]schema.Attribute{
			"from": from,
			"to":   to,
		},
	}
}

// expand converts known planned permissions to Gateway API values. Unknown
// fields are errors; a null target name remains omitted.
func (s *referenceGrantSpec) expand(ctx context.Context) (gatewayv1.ReferenceGrantSpec, diag.Diagnostics) {
	var out gatewayv1.ReferenceGrantSpec
	var diags diag.Diagnostics
	if s == nil || s.From.IsNull() || s.From.IsUnknown() || s.To.IsNull() || s.To.IsUnknown() {
		diags.AddError("Unresolved ReferenceGrant spec", "The from and to lists must be known before writing the ReferenceGrant.")
		return out, diags
	}
	var from []referenceGrantFrom
	var to []referenceGrantTo
	diags.Append(s.From.ElementsAs(ctx, &from, false)...)
	diags.Append(s.To.ElementsAs(ctx, &to, false)...)
	if diags.HasError() {
		return out, diags
	}
	for _, entry := range from {
		if entry.Group.IsNull() || entry.Group.IsUnknown() || entry.Kind.IsNull() || entry.Kind.IsUnknown() || entry.Namespace.IsNull() || entry.Namespace.IsUnknown() {
			diags.AddError("Unresolved ReferenceGrant source", "Every source group, kind and namespace must be known before writing.")
			return out, diags
		}
		out.From = append(out.From, gatewayv1.ReferenceGrantFrom{
			Group: gatewayv1.Group(entry.Group.ValueString()), Kind: gatewayv1.Kind(entry.Kind.ValueString()),
			Namespace: gatewayv1.Namespace(entry.Namespace.ValueString()),
		})
	}
	for _, entry := range to {
		if entry.Group.IsNull() || entry.Group.IsUnknown() || entry.Kind.IsNull() || entry.Kind.IsUnknown() || entry.Name.IsUnknown() {
			diags.AddError("Unresolved ReferenceGrant target", "Every target group and kind must be known; a target name must be known or omitted before writing.")
			return out, diags
		}
		target := gatewayv1.ReferenceGrantTo{Group: gatewayv1.Group(entry.Group.ValueString()), Kind: gatewayv1.Kind(entry.Kind.ValueString())}
		if !entry.Name.IsNull() {
			name := gatewayv1.ObjectName(entry.Name.ValueString())
			target.Name = &name
		}
		out.To = append(out.To, target)
	}
	return out, diags
}

// flattenReferenceGrantSpec preserves API list order and represents an absent
// target name as Terraform null, rather than an empty string.
func flattenReferenceGrantSpec(ctx context.Context, spec gatewayv1.ReferenceGrantSpec) (*referenceGrantSpec, diag.Diagnostics) {
	from := make([]referenceGrantFrom, 0, len(spec.From))
	for _, entry := range spec.From {
		from = append(from, referenceGrantFrom{
			Group: types.StringValue(string(entry.Group)), Kind: types.StringValue(string(entry.Kind)),
			Namespace: types.StringValue(string(entry.Namespace)),
		})
	}
	to := make([]referenceGrantTo, 0, len(spec.To))
	for _, entry := range spec.To {
		target := referenceGrantTo{Group: types.StringValue(string(entry.Group)), Kind: types.StringValue(string(entry.Kind)), Name: types.StringNull()}
		if entry.Name != nil {
			target.Name = types.StringValue(string(*entry.Name))
		}
		to = append(to, target)
	}
	attributes := referenceGrantSpecSchema().Attributes
	var out referenceGrantSpec
	var diags diag.Diagnostics
	out.From, diags = types.ListValueFrom(ctx, attributes["from"].GetType().(types.ListType).ElemType, from)
	value, d := types.ListValueFrom(ctx, attributes["to"].GetType().(types.ListType).ElemType, to)
	out.To = value
	diags.Append(d...)
	return &out, diags
}
