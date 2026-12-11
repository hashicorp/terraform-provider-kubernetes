// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const deviceClassKind = "DeviceClass"

var (
	_ resource.Resource                = (*DeviceClass)(nil)
	_ resource.ResourceWithConfigure   = (*DeviceClass)(nil)
	_ resource.ResourceWithImportState = (*DeviceClass)(nil)
	_ resource.ResourceWithIdentity    = (*DeviceClass)(nil)
	_ resource.ResourceWithModifyPlan  = (*DeviceClass)(nil)
)

// DeviceClass manages a cluster-scoped DeviceClass, whose spec Kubernetes lets
// change in place.
type DeviceClass struct{ base }

func NewDeviceClass() resource.Resource { return &DeviceClass{} }

func (r *DeviceClass) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_device_class_v1"
}

func (r *DeviceClass) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A DeviceClass names a kind of device for Dynamic Resource Allocation: it selects devices that DRA drivers publish and can configure them. Resource claims request devices through a class. Requires Kubernetes 1.34 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "Name of the DeviceClass.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": schema.SingleNestedAttribute{
				Required: true, Description: "Devices that the class selects and how they are configured. `spec = {}` selects every device. Changes are applied in place and affect claims allocated afterwards.",
				Attributes: map[string]schema.Attribute{
					"selectors":              selectorsAttribute("Conditions, each of which a device must meet to be allocated through this class."),
					"config":                 configAttribute("Driver configuration for every device allocated through this class. It does not influence which devices are allocated.", false),
					"extended_resource_name": optionalString("Extended resource name, such as `example.com/gpu`, that Pods can request in container `resources` to get a device of this class without a claim. Requires Kubernetes 1.36 or later, or the DRAExtendedResource feature gate on Kubernetes 1.34 and 1.35; other clusters do not keep it, which the provider reports as an error."),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.MetadataSchema("device class", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

// IdentitySchema starts at version 0: the resource has no earlier identity.
func (r *DeviceClass) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
	resp.IdentitySchema.Version = 0
}

// ImportState records the name; Read fills in the rest.
func (r *DeviceClass) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, diags := importID(ctx, req, deviceClassKind, false)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	}
}
