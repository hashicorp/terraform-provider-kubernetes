// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const resourceClaimTemplateKind = "ResourceClaimTemplate"

var (
	_ resource.Resource                = (*ResourceClaimTemplate)(nil)
	_ resource.ResourceWithConfigure   = (*ResourceClaimTemplate)(nil)
	_ resource.ResourceWithImportState = (*ResourceClaimTemplate)(nil)
	_ resource.ResourceWithIdentity    = (*ResourceClaimTemplate)(nil)
	_ resource.ResourceWithModifyPlan  = (*ResourceClaimTemplate)(nil)
)

// ResourceClaimTemplate manages a namespaced ResourceClaimTemplate. Its spec
// is immutable, so a change replaces the template.
type ResourceClaimTemplate struct{ base }

func NewResourceClaimTemplate() resource.Resource { return &ResourceClaimTemplate{} }

func (r *ResourceClaimTemplate) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource_claim_template_v1"
}

func (r *ResourceClaimTemplate) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// The API reads an empty metadata object back as absent, so one of the maps
	// must be set.
	claimMetadata := func(description string, other string, syntax validator.Map) schema.MapAttribute {
		return schema.MapAttribute{
			Optional: true, ElementType: types.StringType, Description: description + omitWhenEmpty,
			Validators: []validator.Map{
				mapvalidator.SizeAtLeast(1), syntax,
				mapvalidator.AtLeastOneOf(path.MatchRelative().AtParent().AtName(other)),
			},
		}
	}
	resp.Schema = schema.Schema{
		Description: "A ResourceClaimTemplate describes the ResourceClaim that Kubernetes creates for each Pod that names the template in `resource_claims`. Every Pod gets its own claim and devices, and the claim is deleted with the Pod. Requires Kubernetes 1.34 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "ResourceClaimTemplate identity in namespace/name format.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": schema.SingleNestedAttribute{
				Required: true, Description: "The ResourceClaim to create for a Pod. Kubernetes does not let the spec of a ResourceClaimTemplate change, so any change replaces the template. Claims that already exist keep the spec they were created with.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
				Attributes: map[string]schema.Attribute{
					"metadata": schema.SingleNestedAttribute{
						Optional: true, Description: "Labels and annotations for the generated ResourceClaims. Kubernetes accepts no other metadata here." + omitWhenEmpty,
						Attributes: map[string]schema.Attribute{
							"labels":      claimMetadata("Labels copied to each generated ResourceClaim.", "annotations", common.LabelsValidator()),
							"annotations": claimMetadata("Annotations copied to each generated ResourceClaim.", "labels", common.AnnotationsValidator()),
						},
					},
					"spec": claimSpecAttribute("Devices that each generated ResourceClaim requests."),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("resource claim template", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

// IdentitySchema starts at version 0: the resource has no earlier identity.
func (r *ResourceClaimTemplate) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
	resp.IdentitySchema.Version = 0
}

// ImportState records the namespace/name ID; Read fills in the rest.
func (r *ResourceClaimTemplate) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, diags := importID(ctx, req, resourceClaimTemplateKind, true)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	}
}
