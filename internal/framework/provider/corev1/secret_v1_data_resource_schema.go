// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Schema implements [resource.Resource].
func (r *SecretV1Data) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The ID of this resource.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			// Null entries are accepted: they are kept in state and left out of the Secret.
			"data": schema.MapAttribute{
				Description: "Data to be stored in the Kubernetes Secret.",
				ElementType: types.StringType,
				Required:    true,
			},
			"force": schema.BoolAttribute{
				Description: "Flag to force updates to the Kubernetes Secret.",
				Optional:    true,
			},
			"field_manager": schema.StringAttribute{
				Description: "Set the name of the field manager for the specified labels",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(secretV1DataDefaultFieldManager),
			},
		},
		Blocks: map[string]schema.Block{
			// Only name and namespace are supported, so the common metadata schemas do not fit.
			"metadata": schema.ListNestedBlock{
				// The generated docs cannot infer a required block from validators, so say it here.
				Description: "Metadata for the kubernetes Secret. Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.IsRequired(),
					listvalidator.SizeAtMost(1),
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Description: "The name of the Secret.",
							Required:    true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"namespace": schema.StringAttribute{
							Description: "The namespace of the Secret.",
							Optional:    true,
							Computed:    true,
							Default:     stringdefault.StaticString(metav1.NamespaceDefault),
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
					},
				},
			},
		},
	}
}
