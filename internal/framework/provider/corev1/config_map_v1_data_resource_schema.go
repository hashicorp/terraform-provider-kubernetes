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

func (r *ConfigMapV1Data) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "This resource allows Terraform to manage data within a pre-existing ConfigMap. This resource uses [field management](https://kubernetes.io/docs/reference/using-api/server-side-apply/#field-management) and [server-side apply](https://kubernetes.io/docs/reference/using-api/server-side-apply/) to manage only the data that is defined in the Terraform configuration. Existing data not specified in the configuration will be ignored. If data specified in the config and is already managed by another client it will cause a conflict which can be overridden by setting `force` to true.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The ID of this resource.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"data": schema.MapAttribute{
				Description: "The data we want to add to the ConfigMap.",
				ElementType: types.StringType,
				Required:    true,
			},
			// Intentionally has no default so an omitted force remains null in state.
			"force": schema.BoolAttribute{
				Description: "Force overwriting data that is managed outside of Terraform.",
				Optional:    true,
			},
			"field_manager": schema.StringAttribute{
				Description: "Set the name of the field manager for the specified labels.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(configMapV1DataDefaultFieldManager),
			},
		},
		Blocks: map[string]schema.Block{
			// Only name and namespace are supported, so common.NamespacedMetadataSchema does not apply.
			"metadata": schema.ListNestedBlock{
				Description: "Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.IsRequired(),
					listvalidator.SizeAtLeast(1),
					listvalidator.SizeAtMost(1),
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Description:   "The name of the ConfigMap.",
							Required:      true,
							PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
						},
						"namespace": schema.StringAttribute{
							Description:   "The namespace of the ConfigMap.",
							Optional:      true,
							Computed:      true,
							Default:       stringdefault.StaticString(metav1.NamespaceDefault),
							PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
						},
					},
				},
			},
		},
	}
}
