// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const namespaceRequiresReplaceDescription = "Replaces the resource when namespace changes, except when SDKv2-written state holds an empty string for an unset value."

func (r *Annotations) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "This resource allows Terraform to manage the annotations for a resource that already exists. This resource uses [field management](https://kubernetes.io/docs/reference/using-api/server-side-apply/#field-management) and [server-side apply](https://kubernetes.io/docs/reference/using-api/server-side-apply/) to manage only the annotations that are defined in the Terraform configuration. Existing annotations not specified in the configuration will be ignored. If an annotation specified in the config and is already managed by another client it will cause a conflict which can be overridden by setting `force` to true.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of this resource.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"api_version": schema.StringAttribute{
				MarkdownDescription: "The apiVersion of the resource to annotate.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "The kind of the resource to annotate.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"annotations": schema.MapAttribute{
				MarkdownDescription: "A map of annotations to apply to the resource.",
				ElementType:         types.StringType,
				Optional:            true,
				// SDKv2 silently dropped null values. The framework cannot drop them from
				// config, so they would plan a diff on every run; reject them instead.
				Validators: []validator.Map{
					mapvalidator.NoNullValues(),
				},
			},
			"template_annotations": schema.MapAttribute{
				MarkdownDescription: "A map of annotations to apply to the resource template.",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.Map{
					mapvalidator.NoNullValues(),
				},
			},
			"force": schema.BoolAttribute{
				MarkdownDescription: "Force overwriting annotations that were created or edited outside of Terraform.",
				Optional:            true,
			},
			"field_manager": schema.StringAttribute{
				MarkdownDescription: "Set the name of the field manager for the specified labels.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(defaultFieldManagerName),
				Validators: []validator.String{
					// SDKv2 validation.StringIsNotWhiteSpace
					stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must not be empty or whitespace"),
				},
			},
		},
		Blocks: map[string]schema.Block{
			// ListNestedBlock keeps SDKv2's metadata.0.* state shape.
			"metadata": schema.ListNestedBlock{
				MarkdownDescription: "Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.IsRequired(),  // SDKv2 Required: true
					listvalidator.SizeAtMost(1), // SDKv2 MaxItems: 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the resource.",
							Required:            true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"namespace": schema.StringAttribute{
							MarkdownDescription: "The namespace of the resource.",
							Optional:            true,
							PlanModifiers: []planmodifier.String{
								// SDKv2 stores an unset namespace as "", the framework as null.
								// Without this exemption, plan -refresh=false after an upgrade
								// replaces the resource.
								stringplanmodifier.RequiresReplaceIf(
									func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
										sdkv2UnsetBecomingNull := req.StateValue.Equal(types.StringValue("")) && req.PlanValue.IsNull()
										resp.RequiresReplace = !sdkv2UnsetBecomingNull
									},
									namespaceRequiresReplaceDescription,
									namespaceRequiresReplaceDescription,
								),
							},
						},
					},
				},
			},
		},
	}
}
