// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// Schema makes driver_name and parameters replace the class when they change:
// Kubernetes forbids updating either. Only labels and annotations change in place.
func (r *VolumeAttributesClassV1) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VolumeAttributesClass is a non-namespaced object that names a set of volume attributes, such as IOPS or throughput, for a CSI driver. A PersistentVolumeClaim selects a class with `volume_attributes_class_name`, and the driver applies the attributes to the claim's volume. Requires Kubernetes 1.34 or later.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique ID for this terraform resource",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"driver_name": schema.StringAttribute{
				MarkdownDescription: "Name of the CSI driver that applies the attributes. Kubernetes does not allow it to change, so a new value replaces the class.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"parameters": schema.MapAttribute{
				MarkdownDescription: "Volume attributes that Kubernetes passes to the CSI driver as written; the driver defines the keys and values it accepts. At least one is required. Kubernetes does not allow them to change, so a new value replaces the class.",
				ElementType:         types.StringType,
				Required:            true,
				PlanModifiers: []planmodifier.Map{
					mapplanmodifier.RequiresReplace(),
				},
				Validators: []validator.Map{
					mapvalidator.SizeAtLeast(1),
					mapvalidator.NoNullValues(),
					mapvalidator.KeysAre(stringvalidator.LengthAtLeast(1)),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.MetadataSchema("volume attributes class", true),
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Delete: true}),
		},
	}
}
