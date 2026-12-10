// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

const persistentVolumeClaimUnversionedTypeName = "kubernetes_persistent_volume_claim"

// UpgradeState reads state written by the SDKv2 resource, schema version 0.
func (r *PersistentVolumeClaimV1) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			state, diags := r.decodeLegacyState(ctx, req.RawState, "Unable to upgrade kubernetes_persistent_volume_claim_v1 state")
			resp.Diagnostics.Append(diags...)
			if !resp.Diagnostics.HasError() {
				resp.State = state
			}
		}},
	}
}

// MoveState moves kubernetes_persistent_volume_claim state, which stays on
// SDKv2, to kubernetes_persistent_volume_claim_v1.
func (r *PersistentVolumeClaimV1) MoveState(context.Context) []resource.StateMover {
	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if !common.LegacyMoveSource(ctx, req, persistentVolumeClaimUnversionedTypeName) {
				return
			}
			state, diags := r.decodeLegacyState(ctx, req.SourceRawState, "Unable to move kubernetes_persistent_volume_claim state")
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			resp.TargetState = state
			var id types.String
			resp.Diagnostics.Append(state.GetAttribute(ctx, path.Root("id"), &id)...)
			if namespace, name, err := kubernetes.IdParts(id.ValueString()); err == nil {
				resp.Diagnostics.Append(common.SetIdentity(ctx, resp.TargetIdentity, persistentVolumeClaimIdentity(namespace, name))...)
			}
		},
	}}
}

func (r *PersistentVolumeClaimV1) decodeLegacyState(ctx context.Context, raw *tfprotov6.RawState, summary string) (tfsdk.State, diag.Diagnostics) {
	var diags diag.Diagnostics
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	state := tfsdk.State{Schema: schemaResp.Schema}
	value, err := common.DecodeLegacyState(ctx, raw, schemaResp.Schema, func(values map[string]any) error {
		if _, _, err := common.LegacyStateName(values); err != nil {
			return err
		}
		normalizeLegacyTimeouts(values)
		if values["wait_until_bound"] == nil {
			values["wait_until_bound"] = true
		}
		return nil
	})
	if err != nil {
		diags.AddError(summary, err.Error())
		return state, diags
	}
	state.Raw = value
	return state, diags
}

// normalizeLegacyTimeouts turns a "" timeout, which SDKv2 accepted, into null.
func normalizeLegacyTimeouts(values map[string]any) {
	timeouts, ok := values["timeouts"].(map[string]any)
	if !ok {
		return
	}
	for key, timeout := range timeouts {
		if timeout == "" {
			timeouts[key] = nil
		}
	}
}
