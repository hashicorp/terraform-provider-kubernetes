// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const persistentVolumeUnversionedTypeName = "kubernetes_persistent_volume"

// UpgradeState reads state written by the SDKv2 resource, schema version 0.
func (r *PersistentVolumeV1) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			state, diags := r.decodeLegacyState(ctx, req.RawState, "Unable to upgrade kubernetes_persistent_volume_v1 state")
			resp.Diagnostics.Append(diags...)
			if !resp.Diagnostics.HasError() {
				resp.State = state
			}
		}},
	}
}

// MoveState moves kubernetes_persistent_volume state, which stays on SDKv2,
// to kubernetes_persistent_volume_v1.
func (r *PersistentVolumeV1) MoveState(context.Context) []resource.StateMover {
	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if !common.LegacyMoveSource(ctx, req, persistentVolumeUnversionedTypeName) {
				return
			}
			state, diags := r.decodeLegacyState(ctx, req.SourceRawState, "Unable to move kubernetes_persistent_volume state")
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			resp.TargetState = state
			var id types.String
			resp.Diagnostics.Append(state.GetAttribute(ctx, path.Root("id"), &id)...)
			resp.Diagnostics.Append(common.SetIdentity(ctx, resp.TargetIdentity, persistentVolumeIdentity(id.ValueString()))...)
		},
	}}
}

func (r *PersistentVolumeV1) decodeLegacyState(ctx context.Context, raw *tfprotov6.RawState, summary string) (tfsdk.State, diag.Diagnostics) {
	var diags diag.Diagnostics
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	state := tfsdk.State{Schema: schemaResp.Schema}
	value, err := common.DecodeLegacyState(ctx, raw, schemaResp.Schema, func(values map[string]any) error {
		normalizeLegacyTimeouts(values)
		return upgradePersistentVolumeState(values)
	})
	if err != nil {
		diags.AddError(summary, err.Error())
		return state, diags
	}
	state.Raw = value
	return state, diags
}

// upgradePersistentVolumeState converts SDKv2 state to the current schema:
// the claim_ref block, a list of at most one, becomes an object.
func upgradePersistentVolumeState(values map[string]any) error {
	id, _ := values["id"].(string)
	if id == "" {
		return errors.New("the source state has no ID")
	}
	// SDKv2 saved a failed create before reading the object back.
	if metadata, ok := values["metadata"].([]any); ok && len(metadata) == 1 {
		if object, ok := metadata[0].(map[string]any); ok {
			switch object["name"] {
			case nil, "":
				object["name"] = id
			case id:
			default:
				return fmt.Errorf("the source state ID %q does not match its metadata name %v", id, object["name"])
			}
		}
	}
	list, _ := values["spec"].([]any)
	if len(list) != 1 {
		return fmt.Errorf("the source state has %d spec blocks, expected 1", len(list))
	}
	spec, ok := list[0].(map[string]any)
	if !ok {
		return errors.New("the source state spec is not an object")
	}
	switch reference := spec["claim_ref"].(type) {
	case nil, map[string]any:
	case []any:
		switch len(reference) {
		case 0:
			spec["claim_ref"] = nil
		case 1:
			object, ok := reference[0].(map[string]any)
			if !ok {
				return errors.New("the source state claim_ref is not an object")
			}
			spec["claim_ref"] = object
		default:
			return fmt.Errorf("the source state has %d claim_ref blocks, expected at most 1", len(reference))
		}
	default:
		return fmt.Errorf("the source state claim_ref has unexpected type %T", reference)
	}
	return nil
}
