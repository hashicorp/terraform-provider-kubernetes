// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (r *NodeTaint) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "[Node affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#affinity-and-anti-affinity) is a property of Pods that attracts them to a set of [nodes](https://kubernetes.io/docs/concepts/architecture/nodes/) (either as a preference or a hard requirement). Taints are the opposite -- they allow a node to repel a set of pods.",
		Attributes: map[string]schema.Attribute{
			// Not UseStateForUnknown: the ID lists the taints, so it changes when they do.
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of this resource.",
				Computed:            true,
			},
			"field_manager": schema.StringAttribute{
				MarkdownDescription: "Set the name of the field manager for the node taint",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(defaultFieldManagerName),
				Validators: []validator.String{
					// SDKv2 validation.StringIsNotWhiteSpace
					stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must not be empty or whitespace"),
				},
			},
			"force": schema.BoolAttribute{
				MarkdownDescription: "Force overwriting annotations that were created or edited outside of Terraform.",
				Optional:            true,
				// Computed only so forceOmittedKeepsFalse can plan a value the config omits.
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					forceOmittedKeepsFalse{},
				},
			},
		},
		Blocks: map[string]schema.Block{
			// ListNestedBlock keeps SDKv2's metadata.0.* state shape.
			"metadata": schema.ListNestedBlock{
				MarkdownDescription: "Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.IsRequired(),   // SDKv2 Required: true
					listvalidator.SizeAtLeast(1), // SDKv2 sets MinItems 1 on a Required list
					listvalidator.SizeAtMost(1),  // SDKv2 MaxItems: 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the node",
							Required:            true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
					},
				},
			},
			"taint": schema.ListNestedBlock{
				MarkdownDescription: "At least one taint block is required.",
				Validators: []validator.List{
					listvalidator.IsRequired(),   // SDKv2 Required: true
					listvalidator.SizeAtLeast(1), // SDKv2 sets MinItems 1 on a Required list
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"key": schema.StringAttribute{
							MarkdownDescription: "The taint key",
							Required:            true,
						},
						"value": schema.StringAttribute{
							MarkdownDescription: "The taint value",
							Required:            true,
						},
						"effect": schema.StringAttribute{
							MarkdownDescription: "The taint effect",
							Required:            true,
						},
					},
				},
			},
		},
	}
}

// forceOmittedKeepsFalse plans an omitted force as null, except that it keeps a prior false.
// SDKv2 stored false once force was removed from the configuration, and both send
// force=false, so the upgraded state must not plan false -> null.
type forceOmittedKeepsFalse struct{}

func (forceOmittedKeepsFalse) Description(context.Context) string {
	return "Plans an omitted force as null, keeping a false stored by the SDKv2 implementation."
}

func (m forceOmittedKeepsFalse) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (forceOmittedKeepsFalse) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.ConfigValue.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() && !req.StateValue.IsNull() && !req.StateValue.IsUnknown() && !req.StateValue.ValueBool() {
		resp.PlanValue = req.StateValue
		return
	}
	resp.PlanValue = types.BoolNull()
}
