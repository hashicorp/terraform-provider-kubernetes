// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// secretPlanTestState is a stored kubernetes_secret_v1 with data {"a" = "old"} and
// data_wo_revision 1.
const secretPlanTestState = `{
	"id": "team/creds",
	"metadata": [{"name": "creds", "namespace": "team", "uid": "uid-1", "resource_version": "10",
		"generation": 0, "labels": null, "annotations": null, "generate_name": null}],
	"data": {"a": "old"},
	"binary_data": null,
	"data_wo_revision": 1,
	"binary_data_wo_revision": null,
	"immutable": false,
	"type": "Opaque",
	"wait_for_service_account_token": true
}`

// secretPlanTestValue decodes a kubernetes_secret_v1 object from JSON and replaces the given
// top-level attributes (to set unknown values, which JSON cannot hold).
func secretPlanTestValue(t *testing.T, ctx context.Context, typ tftypes.Type, raw string, set map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	value, err := tfprotov6.RawState{JSON: []byte(raw)}.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	value, err = tftypes.Transform(value, func(p *tftypes.AttributePath, v tftypes.Value) (tftypes.Value, error) {
		if len(p.Steps()) != 1 {
			return v, nil
		}
		if name, ok := p.Steps()[0].(tftypes.AttributeName); ok {
			if replacement, ok := set[string(name)]; ok {
				return replacement, nil
			}
		}
		return v, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// secretPlanData runs secretDataPlanModifier for a configuration derived from
// secretPlanTestState, with data and data_wo_revision as given, and returns the planned data.
func secretPlanData(t *testing.T, configData map[string]string, revision tftypes.Value) types.Map {
	t.Helper()
	ctx := context.Background()
	var schemaResp fwresource.SchemaResponse
	(&SecretV1{}).Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	s := schemaResp.Schema
	typ := s.Type().TerraformType(ctx)

	state := tfsdk.State{Schema: s, Raw: secretPlanTestValue(t, ctx, typ, secretPlanTestState, nil)}

	dataType := tftypes.Map{ElementType: tftypes.String}
	configDataValue := types.MapNull(types.StringType)
	configDataRaw := tftypes.NewValue(dataType, nil)
	if configData != nil {
		elems := map[string]attr.Value{}
		rawElems := map[string]tftypes.Value{}
		for k, v := range configData {
			elems[k] = types.StringValue(v)
			rawElems[k] = tftypes.NewValue(tftypes.String, v)
		}
		configDataValue = types.MapValueMust(types.StringType, elems)
		configDataRaw = tftypes.NewValue(dataType, rawElems)
	}
	configRaw := secretPlanTestValue(t, ctx, typ, secretPlanTestState, map[string]tftypes.Value{
		"id":               tftypes.NewValue(tftypes.String, nil),
		"data":             configDataRaw,
		"data_wo_revision": revision,
		"data_wo":          tftypes.NewValue(dataType, map[string]tftypes.Value{"x": tftypes.NewValue(tftypes.String, "y")}),
	})
	config := tfsdk.Config{Schema: s, Raw: configRaw}

	var stateData types.Map
	if diags := state.GetAttribute(ctx, path.Root("data"), &stateData); diags.HasError() {
		t.Fatal(diags)
	}
	req := planmodifier.MapRequest{
		Path:        path.Root("data"),
		Config:      config,
		ConfigValue: configDataValue,
		Plan:        tfsdk.Plan{Schema: s, Raw: configRaw},
		PlanValue:   configDataValue,
		State:       state,
		StateValue:  stateData,
	}
	resp := planmodifier.MapResponse{PlanValue: req.PlanValue}
	secretDataPlanModifier{}.PlanModifyMap(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.PlanValue
}

// A data_wo_revision known only at apply must not move the planned data between the first plan
// and the plan made at apply, or Terraform fails the apply with "Provider produced inconsistent
// final plan". The revision's validator leaves two values at apply: 1 or more, or null.
func TestSecretV1DataPlanUnknownRevision(t *testing.T) {
	unknown := tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)
	two := tftypes.NewValue(tftypes.Number, 2)
	null := tftypes.NewValue(tftypes.Number, nil)

	t.Run("configured data", func(t *testing.T) {
		configured := map[string]string{"a": "new"}
		first := secretPlanData(t, configured, unknown)
		for name, revision := range map[string]tftypes.Value{"revision 2": two, "revision null": null} {
			// With 2, or null and the stored 1, the revision suppresses data: the prior data stays.
			final := secretPlanData(t, configured, revision)
			if !final.Equal(first) {
				t.Errorf("%s: planned data %s at apply, %s in the first plan", name, final, first)
			}
		}
	})

	t.Run("omitted data", func(t *testing.T) {
		first := secretPlanData(t, nil, unknown)
		if !first.IsUnknown() {
			// Unknown is the one value consistent with both plans below.
			t.Fatalf("first plan: data %s, want unknown", first)
		}
		if final := secretPlanData(t, nil, two); final.IsUnknown() || final.IsNull() {
			t.Errorf("revision 2: planned data %s at apply, want the prior data", final)
		}
		if final := secretPlanData(t, nil, null); !final.IsUnknown() {
			t.Errorf("revision removed: planned data %s at apply, want unknown (read from the Secret)", final)
		}
	})
}
