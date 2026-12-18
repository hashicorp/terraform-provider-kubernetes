// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// UpgradeState reads state written by the SDKv2 resource, schema version 0.
// The shape is unchanged. An unset generate_name, which SDKv2 stored as "",
// becomes null, and unset selector values become empty, so that an unchanged
// configuration plans no change, also without a refresh.
func (r *WebhookConfigurationV1) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			state, diags := r.decodeLegacyState(ctx, req.RawState, "Unable to upgrade kubernetes_"+r.kind.name+"_v1 state")
			resp.Diagnostics.Append(diags...)
			if !resp.Diagnostics.HasError() {
				resp.State = state
			}
		}},
	}
}

// MoveState moves state of the deprecated resource without a version suffix,
// which stays on SDKv2 and has the same schema.
func (r *WebhookConfigurationV1) MoveState(context.Context) []resource.StateMover {
	source := "kubernetes_" + r.kind.name
	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if !common.LegacyMoveSource(ctx, req, source) {
				return
			}
			state, diags := r.decodeLegacyState(ctx, req.SourceRawState, "Unable to move "+source+" state")
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			resp.TargetState = state
			var id types.String
			resp.Diagnostics.Append(state.GetAttribute(ctx, path.Root("id"), &id)...)
			resp.Diagnostics.Append(common.SetIdentity(ctx, resp.TargetIdentity, r.identity(id.ValueString()))...)
		},
	}}
}

func (r *WebhookConfigurationV1) decodeLegacyState(ctx context.Context, raw *tfprotov6.RawState, summary string) (tfsdk.State, diag.Diagnostics) {
	var diags diag.Diagnostics
	state := tfsdk.State{Schema: r.kind.schema()}
	value, err := common.DecodeLegacyState(ctx, raw, r.kind.schema(), func(values map[string]any) error {
		if id, _ := values["id"].(string); id == "" {
			return errors.New("the source state has no ID")
		}
		emptyLegacySelectors(values)
		return nil
	})
	if err != nil {
		diags.AddError(summary, err.Error())
		return state, diags
	}
	state.Raw = value
	return state, diags
}

// emptyLegacySelectors gives a selector without match_labels, and a
// requirement without values, the empty value an SDKv2 refresh stores. An
// SDKv2 apply stored null, also for an explicit {} or [], which would then
// plan an update that replaces the webhooks.
func emptyLegacySelectors(values map[string]any) {
	webhooks, _ := values["webhook"].([]any)
	for _, webhook := range webhooks {
		fields, _ := webhook.(map[string]any)
		for _, name := range []string{"namespace_selector", "object_selector"} {
			selectors, _ := fields[name].([]any)
			for _, item := range selectors {
				selector, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if selector["match_labels"] == nil {
					selector["match_labels"] = map[string]any{}
				}
				requirements, _ := selector["match_expressions"].([]any)
				for _, item := range requirements {
					if requirement, ok := item.(map[string]any); ok && requirement["values"] == nil {
						requirement["values"] = []any{}
					}
				}
			}
		}
	}
}
