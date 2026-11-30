// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	corev1 "k8s.io/api/core/v1"
)

var persistentVolumeAccessModes = setvalidator.ValueStringsAre(
	stringvalidator.OneOf("ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"))

// persistentVolumeClaimSpecAdapter adapts the spec block to the SDKv2 expander and
// flattener, which the deprecated resource and the data source still use.
var persistentVolumeClaimSpecAdapter = sync.OnceValue(func() *common.SDKv2BlockAdapter {
	return common.NewSDKv2BlockAdapter("spec", persistentVolumeClaimSpecBlock(), "spec.resources.limits", "spec.resources.requests")
})

func (r *PersistentVolumeClaimV1) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:     1,
		Description: "This resource allows the user to request for and claim to a persistent volume.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"wait_until_bound": schema.BoolAttribute{
				Description: "Whether to wait for the claim to reach `Bound` state (to find volume in which to claim the space)",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.WithEmptyMetadataCompatibility(common.NamespacedMetadataSchema("persistent volume claim", true)),
			"spec":     persistentVolumeClaimSpecBlock(),
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true}),
		},
	}
}

func persistentVolumeClaimSpecBlock() schema.ListNestedBlock {
	// Every argument except resources.requests is immutable in Kubernetes.
	// An invalid quantity is refused when it is known, before a plan that
	// replaces the claim can delete it.
	quantities := func(description string) schema.MapAttribute {
		a := pvMap(description, common.QuantityMapKeepsState{})
		a.Validators = []validator.Map{common.QuantityMapValidator()}
		return a
	}
	accessModes := pvRequiredSet("A set of the desired access modes the volume should have. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#access-modes", persistentVolumeAccessModes)
	accessModes.PlanModifiers = []planmodifier.Set{setplanmodifier.RequiresReplace()}

	return pvBlock("Spec defines the desired characteristics of a volume requested by a pod author. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes/#persistentvolumeclaims", true, 1, schema.NestedBlockObject{
		Attributes: map[string]schema.Attribute{
			"access_modes":       accessModes,
			"volume_name":        pvReplaceOnChange(pvAssignedString("The binding reference to the PersistentVolume backing this claim.")),
			"storage_class_name": pvReplaceOnChange(pvAssignedString("Name of the storage class requested by the claim")),
			"volume_mode": pvReplaceOnChange(pvAssignedString("Defines what type of volume is required by the claim.",
				stringvalidator.OneOf(string(corev1.PersistentVolumeBlock), string(corev1.PersistentVolumeFilesystem)))),
		},
		Blocks: map[string]schema.Block{
			// Replacement on a limits change or a smaller request is planned in ModifyPlan.
			"resources": pvBlock("A list of the minimum resources the volume should have. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#resources", true, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"limits":   quantities("Map describing the maximum amount of compute resources allowed. More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/"),
					"requests": quantities("Map describing the minimum amount of compute resources required. If this is omitted for a container, it defaults to `limits` if that is explicitly specified, otherwise to an implementation-defined value. More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/"),
				},
			}),
			// Replacement on any selector change is planned in ModifyPlan.
			"selector": pvBlock("A label query over volumes to consider for binding.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"match_labels": pvMap("A map of {key,value} pairs. A single {key,value} in the matchLabels map is equivalent to an element of `match_expressions`, whose key field is \"key\", the operator is \"In\", and the values array contains only \"value\". The requirements are ANDed."),
				},
				Blocks: map[string]schema.Block{
					"match_expressions": pvBlock("A list of label selector requirements. The requirements are ANDed.", false, 0, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"key":      pvString("The label key that the selector applies to.", ""),
							"operator": pvString("A key's relationship to a set of values. Valid operators ard `In`, `NotIn`, `Exists` and `DoesNotExist`.", ""),
							"values":   pvSet("An array of string values. If the operator is `In` or `NotIn`, the values array must be non-empty. If the operator is `Exists` or `DoesNotExist`, the values array must be empty. This array is replaced during a strategic merge patch."),
						},
					}),
				},
			}),
		},
	})
}
