// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/helpers/validatordiag"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	corev1 "k8s.io/api/core/v1"
	storagev1api "k8s.io/api/storage/v1"
)

func (r *StorageClassV1) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Storage class is the foundation of dynamic provisioning, allowing cluster administrators to define abstractions for the underlying storage platform. Read more [here] (https://kubernetes.io/blog/2017/03/dynamic-provisioning-and-storage-classes-kubernetes/)",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique ID for this terraform resource.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"storage_provisioner": schema.StringAttribute{
				MarkdownDescription: "Indicates the type of the provisioner",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"parameters": schema.MapAttribute{
				MarkdownDescription: "The parameters for the provisioner that should create volumes of this storage class",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.Map{
					noNullElements{},
				},
				PlanModifiers: []planmodifier.Map{
					// SDKv2 stored an explicit `parameters = {}` as null. Plain
					// RequiresReplace reads null -> {} as a change and recreates the class
					// after an upgrade, a move or an import.
					mapplanmodifier.RequiresReplaceIf(
						func(_ context.Context, req planmodifier.MapRequest, resp *mapplanmodifier.RequiresReplaceIfFuncResponse) {
							// Known and empty, or null: both are "no parameters". An unknown
							// plan value can still differ, so it is not treated as empty.
							bothEmpty := !req.StateValue.IsUnknown() && !req.PlanValue.IsUnknown() &&
								len(req.StateValue.Elements()) == 0 && len(req.PlanValue.Elements()) == 0
							resp.RequiresReplace = !bothEmpty && !req.StateValue.Equal(req.PlanValue)
						},
						"Replaces the resource when parameters change. A null map and an empty map are the same value.",
						"Replaces the resource when `parameters` change. A null map and an empty map are the same value.",
					),
				},
			},
			"reclaim_policy": schema.StringAttribute{
				MarkdownDescription: "Indicates the type of the reclaim policy",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(string(corev1.PersistentVolumeReclaimDelete)),
				Validators: []validator.String{
					stringvalidator.OneOf(
						string(corev1.PersistentVolumeReclaimRecycle),
						string(corev1.PersistentVolumeReclaimDelete),
						string(corev1.PersistentVolumeReclaimRetain),
					),
				},
				PlanModifiers: []planmodifier.String{
					// The API server rejects a change to reclaimPolicy on an existing
					// class, so the only way to apply one is to replace it.
					stringplanmodifier.RequiresReplace(),
				},
			},
			"volume_binding_mode": schema.StringAttribute{
				MarkdownDescription: "Indicates when volume binding and dynamic provisioning should occur",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(string(storagev1api.VolumeBindingImmediate)),
				Validators: []validator.String{
					stringvalidator.OneOf(
						string(storagev1api.VolumeBindingImmediate),
						string(storagev1api.VolumeBindingWaitForFirstConsumer),
					),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"allow_volume_expansion": schema.BoolAttribute{
				MarkdownDescription: "Indicates whether the storage class allow volume expand",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"mount_options": schema.SetAttribute{
				MarkdownDescription: "Persistent Volumes that are dynamically created by a storage class will have the mount options specified",
				ElementType:         types.StringType,
				Optional:            true,
				PlanModifiers: []planmodifier.Set{
					// SDKv2 stored an explicit `mount_options = []` as null; see parameters.
					setplanmodifier.RequiresReplaceIf(
						func(_ context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
							// Known and empty, or null: both are "no mount options". An unknown
							// plan value can still differ, so it is not treated as empty.
							bothEmpty := !req.StateValue.IsUnknown() && !req.PlanValue.IsUnknown() &&
								len(req.StateValue.Elements()) == 0 && len(req.PlanValue.Elements()) == 0
							resp.RequiresReplace = !bothEmpty && !req.StateValue.Equal(req.PlanValue)
						},
						"Replaces the resource when mount options change. A null set and an empty set are the same value.",
						"Replaces the resource when `mount_options` change. A null set and an empty set are the same value.",
					),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.MetadataSchema("storage class", true),
			// SDKv2 declared MaxItems: 1. The field is patchable on the API, so a change
			// is applied in place; SDKv2 replaced the class.
			"allowed_topologies": schema.ListNestedBlock{
				MarkdownDescription: "Restrict the node topologies where volumes can be dynamically provisioned.",
				Validators: []validator.List{
					listvalidator.SizeBetween(0, 1),
				},
				NestedObject: schema.NestedBlockObject{
					Blocks: map[string]schema.Block{
						"match_label_expressions": schema.ListNestedBlock{
							MarkdownDescription: "A list of topology selector requirements by labels.",
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									"key": schema.StringAttribute{
										MarkdownDescription: "The label key that the selector applies to.",
										Optional:            true,
									},
									"values": schema.SetAttribute{
										MarkdownDescription: "An array of string values. One value must match the label to be selected.",
										ElementType:         types.StringType,
										Optional:            true,
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

// noNullElements rejects a map element that is null. SDKv2 accepted
// `parameters = { a = null }` and dropped the entry; the framework cannot convert it to a
// map[string]string, so the apply would fail after the plan looked fine.
type noNullElements struct{}

var _ validator.Map = noNullElements{}

func (noNullElements) Description(_ context.Context) string {
	return "every value must be a string, not null"
}

func (v noNullElements) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (noNullElements) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for key, element := range req.ConfigValue.Elements() {
		if element.IsNull() {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(key), "value must be a string", element.String()))
		}
	}
}
