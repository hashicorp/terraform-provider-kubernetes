// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const resourceClaimKind = "ResourceClaim"

var (
	_ resource.Resource                = (*ResourceClaim)(nil)
	_ resource.ResourceWithConfigure   = (*ResourceClaim)(nil)
	_ resource.ResourceWithImportState = (*ResourceClaim)(nil)
	_ resource.ResourceWithIdentity    = (*ResourceClaim)(nil)
	_ resource.ResourceWithModifyPlan  = (*ResourceClaim)(nil)
)

// ResourceClaim manages a namespaced ResourceClaim. Its spec is immutable, so
// a change replaces the claim. The status, which the scheduler and drivers
// write once a Pod uses the claim, is not exposed.
type ResourceClaim struct{ base }

func NewResourceClaim() resource.Resource { return &ResourceClaim{} }

func (r *ResourceClaim) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource_claim_v1"
}

func (r *ResourceClaim) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	spec := claimSpecAttribute("Devices that the claim requests. Kubernetes does not let the spec of a ResourceClaim change, so any change replaces the claim.")
	spec.PlanModifiers = []planmodifier.Object{objectplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A ResourceClaim requests devices, such as GPUs, through Dynamic Resource Allocation. Pods that name the claim in `resource_claims` share the devices allocated to it. Kubernetes allocates the devices when the first such Pod is scheduled, so creating the claim does not wait for an allocation. Requires Kubernetes 1.34 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "ResourceClaim identity in namespace/name format.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": spec,
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("resource claim", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

// IdentitySchema starts at version 0: the resource has no earlier identity.
func (r *ResourceClaim) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
	resp.IdentitySchema.Version = 0
}

// ImportState records the namespace/name ID; Read fills in the rest.
func (r *ResourceClaim) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, diags := importID(ctx, req, resourceClaimKind, true)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	}
}
