// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	corev1api "k8s.io/api/core/v1"
)

// resourceQuotaScopes lists the scope names the Kubernetes API accepts, for both spec.scopes
// and match_expression.scope_name. SDKv2 accepted only the first five.
var resourceQuotaScopes = []string{
	string(corev1api.ResourceQuotaScopeTerminating),
	string(corev1api.ResourceQuotaScopeNotTerminating),
	string(corev1api.ResourceQuotaScopeBestEffort),
	string(corev1api.ResourceQuotaScopeNotBestEffort),
	string(corev1api.ResourceQuotaScopePriorityClass),
	string(corev1api.ResourceQuotaScopeCrossNamespacePodAffinity),
	string(corev1api.ResourceQuotaScopeVolumeAttributesClass),
}

// Schema implements [resource.Resource].
func (r *ResourceQuotaV1) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A resource quota provides constraints that limit aggregate resource consumption per namespace. It can limit the quantity of objects that can be created in a namespace by type, as well as the total amount of compute resources that may be consumed by resources in that project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			// namespacedMetadataSchema("resource quota", true) in SDKv2.
			"metadata": common.NamespacedMetadataSchema("resource quota", true),
			"spec": schema.ListNestedBlock{
				Description: "Spec defines the desired quota. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status",
				Validators:  []validator.List{listvalidator.SizeAtMost(1)},
				// If the spec block is removed entirely while scopes was set, the Kubernetes API
				// rejects the resulting patch with "field is immutable". The scopes attribute's
				// own RequiresReplaceIf never fires because it is not present in the plan at all
				// once the block is gone, so we guard at the block level instead.
				PlanModifiers: []planmodifier.List{
					listplanmodifier.RequiresReplaceIf(
						func(ctx context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
							// Only act when the spec block is being removed (plan has zero items).
							if len(req.PlanValue.Elements()) != 0 {
								return
							}
							// Check whether scopes was set in any existing spec item.
							var state []ResourceQuotaSpecModel
							resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("spec"), &state)...)
							if resp.Diagnostics.HasError() {
								return
							}
							for _, sp := range state {
								if !sp.Scopes.IsNull() && len(sp.Scopes.Elements()) > 0 {
									resp.RequiresReplace = true
									return
								}
							}
						},
						"Replaces the quota when the spec block is removed and scopes was set; the Kubernetes API does not allow clearing immutable scopes via a patch.",
						"Replaces the quota when the spec block is removed and scopes was set; the Kubernetes API does not allow clearing immutable scopes via a patch.",
					),
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"hard": schema.MapAttribute{
							Description: "The set of desired hard limits for each named resource. More info: http://releases.k8s.io/HEAD/docs/design/admission_control_resource_quota.md#admissioncontrol-plugin-resourcequota",
							// The element type carries the semantic equality that replaces SDKv2's
							// suppressEquivalentResourceQuantity; the validator ports validateResourceList.
							ElementType: common.QuantityType{},
							Optional:    true,
							Validators:  []validator.Map{common.QuantityMapValidator()},
						},
						"scopes": schema.SetAttribute{
							Description: "A collection of filters that must match each object tracked by a quota. If not specified, the quota matches all objects.",
							ElementType: types.StringType,
							Optional:    true,
							Validators: []validator.Set{
								setvalidator.ValueStringsAre(stringvalidator.OneOf(resourceQuotaScopes...)),
							},
							// SDKv2 ForceNew. SDKv2 state holds either null or [] for an unset
							// set, so a plain RequiresReplace would replace the quota when
							// those two are compared.
							PlanModifiers: []planmodifier.Set{
								setplanmodifier.RequiresReplaceIf(
									func(_ context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
										stateEmpty := req.StateValue.IsNull() || len(req.StateValue.Elements()) == 0
										planEmpty := req.PlanValue.IsNull() || len(req.PlanValue.Elements()) == 0
										if stateEmpty && planEmpty {
											return
										}
										resp.RequiresReplace = !req.PlanValue.Equal(req.StateValue)
									},
									"Replaces the quota when scopes change; null and an empty set are the same.",
									"Replaces the quota when scopes change; null and an empty set are the same.",
								),
							},
						},
					},
					Blocks: map[string]schema.Block{
						"scope_selector": schema.ListNestedBlock{
							Description: "A collection of filters like scopes that must match each object tracked by a quota but expressed using ScopeSelectorOperator in combination with possible values. For a resource to match, both scopes AND scopeSelector (if specified in spec), must be matched.",
							Validators:  []validator.List{listvalidator.SizeAtMost(1)},
							NestedObject: schema.NestedBlockObject{
								Blocks: map[string]schema.Block{
									"match_expression": schema.ListNestedBlock{
										Description: "A list of scope selector requirements by scope of the resources.",
										NestedObject: schema.NestedBlockObject{
											Attributes: map[string]schema.Attribute{
												"scope_name": schema.StringAttribute{
													Description: "The name of the scope that the selector applies to.",
													Required:    true,
													Validators:  []validator.String{stringvalidator.OneOf(resourceQuotaScopes...)},
												},
												"operator": schema.StringAttribute{
													Description: "Represents a scope's relationship to a set of values.",
													Required:    true,
													Validators: []validator.String{stringvalidator.OneOf(
														string(corev1api.ScopeSelectorOpIn),
														string(corev1api.ScopeSelectorOpNotIn),
														string(corev1api.ScopeSelectorOpExists),
														string(corev1api.ScopeSelectorOpDoesNotExist),
													)},
												},
												"values": schema.SetAttribute{
													Description: "A list of scope selector requirements by scope of the resources.",
													ElementType: types.StringType,
													Optional:    true,
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			// SDKv2 declares Create and Update, 1 minute each.
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true}),
		},
	}
}

// IdentitySchema implements [resource.ResourceWithIdentity].
//
// SDKv2 resource_quota_v1 declared no identity; this migration adds one. The version matches
// common.IdentitySchemaVersion so it lines up with every other namespaced resource, and
// namespace is OptionalForImport like resourceIdentitySchemaNamespaced.
func (r *ResourceQuotaV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}
