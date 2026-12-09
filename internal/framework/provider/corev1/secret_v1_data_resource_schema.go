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

var _ planmodifier.Bool = secretV1DataForcePlanModifier{}

// Schema implements [resource.Resource].
func (r *SecretV1Data) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				// SDKv2 declares no description for id; this is the text tfplugindocs
				// generated for it on the current page.
				Description:   "The ID of this resource.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			// data is Required and not Computed, as in SDKv2 (making it Computed or adding a
			// validator would change behaviour). Terraform therefore requires the framework to
			// plan and store exactly the configured map, where SDKv2's legacy type system
			// stored null in two cases. Decisions for the helpers and CRUD code:
			//
			//   - data = {}: Create and Update store the planned {} (SDKv2 stored null on
			//     create). Read never turns an empty result into null: when nothing is left
			//     after filtering to this field manager's keys, it stores a known empty map.
			//     A refreshed upgrade from SDKv2's null then plans nothing. Without a refresh
			//     the framework plans a one-time null -> {} update (schema version 0 state is
			//     passed through untouched); Update must not PATCH when the planned data
			//     equals the prior data, so that update writes nothing.
			//   - data = { key = null }: accepted, as SDKv2 accepted it (no validator). The
			//     apply patch skips null elements (never ValueString() a null into ""), as
			//     SDKv2's d.Get dropped them. Read keeps a key whose prior value is null when
			//     the Secret does not hold it, so the next plan is empty. State holds the
			//     configured map, where SDKv2 stored null.
			//
			// These behaviours are covered by _emptyDataStoredAsConfigured,
			// _UpgradeFromSDKV2_noRefreshEmptyData, and _nullDataValue.
			"data": schema.MapAttribute{
				Description: "Data to be stored in the Kubernetes Secret.",
				ElementType: types.StringType,
				Required:    true,
			},
			"force": schema.BoolAttribute{
				Description: "Flag to force updates to the Kubernetes Secret.",
				Optional:    true,
				// SDKv2 declares force Optional only. Computed is here only so the plan
				// modifier below may plan the prior false for an omitted force, as SDKv2 did;
				// it never plans a value SDKv2 would not.
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					secretV1DataForcePlanModifier{},
				},
			},
			"field_manager": schema.StringAttribute{
				Description: "Set the name of the field manager for the specified labels",
				Optional:    true,
				// Framework defaults require Computed.
				Computed: true,
				Default:  stringdefault.StaticString(secretV1DataDefaultFieldManager),
			},
		},
		Blocks: map[string]schema.Block{
			// The SDKv2 metadata block (TypeList, MaxItems 1) has only name and namespace,
			// both ForceNew, so it is declared here rather than taken from common. A
			// ListNestedBlock keeps SDKv2's one-element list state shape.
			"metadata": schema.ListNestedBlock{
				// SDKv2's text, plus the shared sentence: tfplugindocs cannot infer a
				// required block from validators (see common metadataBlock).
				Description: "Metadata for the kubernetes Secret. Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.IsRequired(),  // SDKv2 Required: true
					listvalidator.SizeAtMost(1), // SDKv2 MaxItems: 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Description: "The name of the Secret.",
							Required:    true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"namespace": schema.StringAttribute{
							Description: "The namespace of the Secret.",
							Optional:    true,
							// Framework defaults require Computed. SDKv2 always stored the
							// default, so state never holds "" for an unset namespace.
							Computed: true,
							Default:  stringdefault.StaticString(metav1.NamespaceDefault),
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
					},
				},
			},
		},
	}
}

// secretV1DataForcePlanModifier plans force the way SDKv2 did. SDKv2 declares force Optional
// with no default, and its legacy type system does not tell an unset bool from false:
//
//   - force configured (true, false, or unknown): plan the configuration.
//   - force omitted, prior state false: plan false, so removing `force = false` from the
//     configuration is not a change (SDKv2 plans nothing and keeps false).
//   - force omitted otherwise (create, prior null, prior true): plan null, as SDKv2 does.
//     From true this is an in-place update, after which Update stops forcing.
//
// Without it, an Optional-only force plans false -> null after `force = false` is removed,
// and a Computed force with no modifier plans unknown, or keeps true when it is removed.
type secretV1DataForcePlanModifier struct{}

func (m secretV1DataForcePlanModifier) Description(ctx context.Context) string {
	return m.MarkdownDescription(ctx)
}

func (secretV1DataForcePlanModifier) MarkdownDescription(_ context.Context) string {
	return "When force is not configured, keeps a prior false and otherwise plans null."
}

func (secretV1DataForcePlanModifier) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.ConfigValue.IsNull() {
		// Configured: the plan already holds the configuration.
		return
	}
	if !req.StateValue.IsNull() && !req.StateValue.IsUnknown() && !req.StateValue.ValueBool() {
		resp.PlanValue = req.StateValue
		return
	}
	resp.PlanValue = types.BoolNull()
}
