// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// persistentVolumeSpecAdapter adapts the spec block to the SDKv2 expander and
// flattener, which the deprecated resource and the data source still use.
var persistentVolumeSpecAdapter = sync.OnceValue(func() *common.SDKv2BlockAdapter {
	return common.NewSDKv2BlockAdapter("spec", persistentVolumeSpecBlock(), "spec.capacity")
})

// The schema is built once: the framework otherwise derives the types of the
// volume source blocks again for every value it visits.
var persistentVolumeV1Schema = common.FrozenSchema(buildPersistentVolumeV1Schema)

func (r *PersistentVolumeV1) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	persistentVolumeV1Schema(ctx, req, resp)
}

func buildPersistentVolumeV1Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:     1,
		Description: "The resource provides a piece of networked storage in the cluster provisioned by an administrator. It is a resource in the cluster just like a node is a cluster resource. Persistent Volumes have a lifecycle independent of any individual pod that uses the PV. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes/.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": pvMetadata(common.WithEmptyMetadataCompatibility(common.MetadataSchema("persistent volume", false)), volumeObject),
			"spec":     persistentVolumeSpecBlock(),
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true}),
		},
	}
}

func persistentVolumeSpecBlock() schema.ListNestedBlock {
	// Kubernetes does not allow changing the volume mode.
	volumeMode := pvReplaceOnChange(pvString("Defines if a volume is intended to be used with a formatted filesystem. or to remain in raw block state.", "Filesystem",
		stringvalidator.OneOf("Block", "Filesystem")), "persistent volume")

	nodeSelectorRequirements := func(description string) schema.ListNestedBlock {
		return pvBlock(description, false, 0, schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"key":      pvRequiredString("The label key that the selector applies to."),
				"operator": pvRequiredString("A key's relationship to a set of values. Valid operators ard `In`, `NotIn`, `Exists`, `DoesNotExist`, `Gt`, and `Lt`."),
				"values":   pvSet("An array of string values. If the operator is `In` or `NotIn`, the values array must be non-empty. If the operator is `Exists` or `DoesNotExist`, the values array must be empty. This array is replaced during a strategic merge patch."),
			},
		})
	}

	return pvBlock("Spec of the persistent volume owned by the cluster", true, 1, schema.NestedBlockObject{
		Attributes: map[string]schema.Attribute{
			"access_modes": pvRequiredSet("Contains all ways the volume can be mounted. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#access-modes", persistentVolumeAccessModes),
			"capacity": schema.MapAttribute{
				Description:   "A description of the persistent volume's resources and capacity. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#capacity",
				Required:      true,
				ElementType:   types.StringType,
				Validators:    []validator.Map{common.QuantityMapValidator()},
				PlanModifiers: []planmodifier.Map{common.QuantityMapKeepsState{}},
			},
			// Kubernetes sets the reference when a claim binds the volume, so an
			// omitted value keeps the one in place.
			"claim_ref": schema.SingleNestedAttribute{
				Description:   "A reference to the persistent volume claim details for statically managed PVs. More Info: https://kubernetes.io/docs/concepts/storage/persistent-volumes/#binding",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Attributes: map[string]schema.Attribute{
					"name":      pvRequiredString("The name of the PersistentVolumeClaim"),
					"namespace": pvString("The namespace of the PersistentVolumeClaim. Uses 'default' namespace if none is specified.", "default"),
				},
			},
			"mount_options":                    pvSet("A list of mount options, e.g. [\"ro\", \"soft\"]. Not validated - mount will simply fail if one is invalid."),
			"persistent_volume_reclaim_policy": pvString("What happens to a persistent volume when released from its claim. Valid options are Retain (default) and Recycle. Recycling must be supported by the volume plugin underlying this persistent volume. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#reclaiming", "Retain", stringvalidator.OneOf("Recycle", "Delete", "Retain")),
			"storage_class_name":               pvString("A description of the persistent volume's class. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes/#class", ""),
			"volume_attributes_class_name":     pvAssignedString("Name of the VolumeAttributesClass this volume belongs to. Requires Kubernetes 1.34 or later, or the VolumeAttributesClass feature gate on Kubernetes 1.29 to 1.33."),
			"volume_mode":                      volumeMode,
		},
		Blocks: map[string]schema.Block{
			"node_affinity": pvBlock("A description of the persistent volume's node affinity. More info: https://kubernetes.io/docs/concepts/storage/volumes/#local", false, 1, schema.NestedBlockObject{
				Blocks: map[string]schema.Block{
					"required": pvBlock("", false, 1, schema.NestedBlockObject{
						Blocks: map[string]schema.Block{
							"node_selector_term": pvBlock("", true, 0, schema.NestedBlockObject{
								Blocks: map[string]schema.Block{
									"match_expressions": nodeSelectorRequirements("A list of node selector requirements by node's labels. The requirements are ANDed."),
									"match_fields":      nodeSelectorRequirements("A list of node selector requirements by node's fields. The requirements are ANDed."),
								},
							}),
						},
					}),
				},
			}),
			"persistent_volume_source": persistentVolumeSourceBlock(),
		},
	})
}
