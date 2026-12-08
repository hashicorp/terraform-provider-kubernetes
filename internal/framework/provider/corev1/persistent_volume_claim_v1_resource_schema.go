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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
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

var persistentVolumeClaimV1Schema = common.FrozenSchema(buildPersistentVolumeClaimV1Schema)

func (r *PersistentVolumeClaimV1) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	persistentVolumeClaimV1Schema(ctx, req, resp)
}

func buildPersistentVolumeClaimV1Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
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
			"metadata": pvMetadata(common.WithEmptyMetadataCompatibility(common.NamespacedMetadataSchema("persistent volume claim", true)), claimObject),
			"spec":     persistentVolumeClaimSpecBlock(),
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true}),
		},
	}
}

// claimDataSource is a reference that Kubernetes keeps equal to its
// counterpart, data_source or data_source_ref, when only one is set.
func claimDataSource(description, counterpart string, validators ...validator.Object) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description:   description,
		Optional:      true,
		Computed:      true,
		Validators:    validators,
		PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown(), claimDataSourceFollows{counterpart}},
		Attributes: map[string]schema.Attribute{
			"api_group": pvAssignedString("The API group of the referenced object. Omit it for a PersistentVolumeClaim."),
			"kind":      schema.StringAttribute{Description: "The kind of the referenced object.", Required: true},
			"name":      schema.StringAttribute{Description: "The name of the referenced object.", Required: true},
		},
	}
}

// claimCoreDataSource rejects a data_source that Kubernetes would silently drop,
// which would provision an empty volume.
type claimCoreDataSource struct{}

func (claimCoreDataSource) Description(context.Context) string {
	return "must be a PersistentVolumeClaim or a snapshot.storage.k8s.io VolumeSnapshot"
}

func (v claimCoreDataSource) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v claimCoreDataSource) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	attributes := req.ConfigValue.Attributes()
	group, _ := attributes["api_group"].(types.String)
	kind, _ := attributes["kind"].(types.String)
	if group.IsUnknown() || kind.IsUnknown() {
		return
	}
	switch {
	case group.ValueString() == "" && kind.ValueString() == "PersistentVolumeClaim":
	case group.ValueString() == "snapshot.storage.k8s.io" && kind.ValueString() == "VolumeSnapshot":
	default:
		resp.Diagnostics.AddAttributeError(req.Path, "Unsupported data_source",
			"Kubernetes ignores a data_source other than a PersistentVolumeClaim or a snapshot.storage.k8s.io VolumeSnapshot and provisions an empty volume. Use data_source_ref for other kinds, such as a volume populator.")
	}
}

// claimDataSourceFollows leaves an omitted data source unknown when its
// configured counterpart changes, so that Kubernetes derives it again instead of
// the plan keeping the value derived from the previous counterpart.
type claimDataSourceFollows struct{ counterpart string }

func (m claimDataSourceFollows) Description(context.Context) string {
	return "Follows a change to " + m.counterpart + " when omitted."
}

func (m claimDataSourceFollows) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m claimDataSourceFollows) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if !req.ConfigValue.IsNull() || req.State.Raw.IsNull() {
		return
	}
	// The counterpart is judged from its configuration: in req.Plan an omitted
	// computed value is already unknown whenever the claim changes.
	var configured, prior types.Object
	other := req.Path.ParentPath().AtName(m.counterpart)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, other, &configured)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, other, &prior)...)
	if resp.Diagnostics.HasError() || configured.IsNull() || claimReferenceMatches(configured, prior) {
		return
	}
	resp.PlanValue = types.ObjectUnknown(req.PlanValue.AttributeTypes(ctx))
}

// claimReferenceMatches reports whether a configured reference names the stored
// one; an omitted api_group matches any stored group.
func claimReferenceMatches(configured, prior types.Object) bool {
	if configured.IsUnknown() || prior.IsNull() || prior.IsUnknown() {
		return false
	}
	want, have := configured.Attributes(), prior.Attributes()
	for _, name := range []string{"kind", "name", "api_group"} {
		value, _ := want[name].(types.String)
		if name == "api_group" && value.IsNull() {
			continue
		}
		if !value.Equal(have[name]) {
			return false
		}
	}
	return true
}

func persistentVolumeClaimSpecBlock() schema.ListNestedBlock {
	// Every argument except resources.requests and volume_attributes_class_name
	// is immutable in Kubernetes; ModifyPlan plans the replacement.
	// An invalid quantity is refused when it is known, before a plan that
	// replaces the claim can delete it.
	quantities := func(description string) schema.MapAttribute {
		a := pvMap(description, common.QuantityMapKeepsState{})
		a.Validators = []validator.Map{common.QuantityMapValidator()}
		return a
	}

	return pvBlock("Spec defines the desired characteristics of a volume requested by a pod author. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes/#persistentvolumeclaims", true, 1, schema.NestedBlockObject{
		Attributes: map[string]schema.Attribute{
			"access_modes":       pvRequiredSet("A set of the desired access modes the volume should have. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#access-modes", persistentVolumeAccessModes),
			"volume_name":        pvAssignedString("The binding reference to the PersistentVolume backing this claim."),
			"storage_class_name": pvAssignedString("Name of the storage class requested by the claim"),
			"volume_mode": pvAssignedString("Defines what type of volume is required by the claim.",
				stringvalidator.OneOf(string(corev1.PersistentVolumeBlock), string(corev1.PersistentVolumeFilesystem))),
			"volume_attributes_class_name": pvAssignedString("Name of the VolumeAttributesClass the claim requests. Kubernetes accepts a change only once the claim is bound, and then modifies the volume in place. Requires Kubernetes 1.34 or later, or the VolumeAttributesClass feature gate on Kubernetes 1.29 to 1.33."),
			"data_source":                  claimDataSource("A PersistentVolumeClaim, or a VolumeSnapshot of the snapshot.storage.k8s.io group, in the same namespace to populate the volume from; Kubernetes ignores other kinds here, so use data_source_ref for them. Kubernetes keeps it equal to data_source_ref. Changing it replaces the claim.", "data_source_ref", claimCoreDataSource{}),
			"data_source_ref":              claimDataSource("The object to populate the volume from, which may also be a custom resource that a volume populator handles. Kubernetes keeps it equal to data_source. Changing it replaces the claim.", "data_source"),
		},
		Blocks: map[string]schema.Block{
			"resources": pvBlock("A list of the minimum resources the volume should have. More info: https://kubernetes.io/docs/concepts/storage/persistent-volumes#resources", true, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"limits":   quantities("Map describing the maximum amount of compute resources allowed. More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/"),
					"requests": quantities("Map describing the minimum amount of compute resources required. If this is omitted for a container, it defaults to `limits` if that is explicitly specified, otherwise to an implementation-defined value. More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/"),
				},
			}),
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
