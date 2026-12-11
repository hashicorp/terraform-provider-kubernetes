// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/base64"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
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

	t.Run("omitted data", func(t *testing.T) {
		first := secretPlanData(t, nil, unknown)
		if !first.IsUnknown() {
			// Unknown is the one value consistent with both plans below.
			t.Fatalf("first plan: data %s, want unknown", first)
		}
		if final := secretPlanData(t, nil, two); !final.IsNull() {
			t.Errorf("revision 2: planned data %s at apply, want null", final)
		}
		if final := secretPlanData(t, nil, null); !final.IsUnknown() {
			t.Errorf("revision removed: planned data %s at apply, want unknown (read from the Secret)", final)
		}
	})
}

// TestSecretV1ModifyPlanImmutable checks that ModifyPlan marks the right paths for
// replacement when immutable is true in state, including write-only revisions, while leaving
// metadata-only updates and leftover SDKv2 0 -> null revision transitions in place.
func TestSecretV1ModifyPlanImmutable(t *testing.T) {
	ctx := context.Background()
	r := &SecretV1{}
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	s := schemaResp.Schema
	typ := s.Type().TerraformType(ctx)

	baseImmutableState := `{
		"id": "team/creds",
		"metadata": [{"name": "creds", "namespace": "team", "uid": "uid-1", "resource_version": "10",
			"generation": 0, "labels": null, "annotations": null, "generate_name": null}],
		"data": null,
		"binary_data": null,
		"data_wo_revision": 1,
		"binary_data_wo_revision": null,
		"immutable": true,
		"type": "Opaque",
		"wait_for_service_account_token": true
	}`

	runModifyPlan := func(stateJSON string, stateOverrides, configOverrides, planOverrides map[string]tftypes.Value) path.Paths {
		t.Helper()
		stateRaw := secretPlanTestValue(t, ctx, typ, stateJSON, stateOverrides)
		configRaw := secretPlanTestValue(t, ctx, typ, stateJSON, configOverrides)
		planRaw := secretPlanTestValue(t, ctx, typ, stateJSON, planOverrides)

		req := fwresource.ModifyPlanRequest{
			State:  tfsdk.State{Schema: s, Raw: stateRaw},
			Config: tfsdk.Config{Schema: s, Raw: configRaw},
			Plan:   tfsdk.Plan{Schema: s, Raw: planRaw},
		}
		resp := fwresource.ModifyPlanResponse{
			Plan: tfsdk.Plan{Schema: s, Raw: planRaw.Copy()},
		}
		r.ModifyPlan(ctx, req, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		return resp.RequiresReplace
	}

	t.Run("data_wo_revision bump replaces", func(t *testing.T) {
		two := tftypes.NewValue(tftypes.Number, 2)
		got := runModifyPlan(baseImmutableState, nil, map[string]tftypes.Value{"data_wo_revision": two}, map[string]tftypes.Value{"data_wo_revision": two})
		if !reflect.DeepEqual(got, path.Paths{path.Root("data_wo_revision")}) {
			t.Errorf("RequiresReplace = %v, want [data_wo_revision]", got)
		}
	})

	t.Run("binary_data_wo_revision set replaces", func(t *testing.T) {
		one := tftypes.NewValue(tftypes.Number, 1)
		got := runModifyPlan(baseImmutableState, nil, map[string]tftypes.Value{"binary_data_wo_revision": one}, map[string]tftypes.Value{"binary_data_wo_revision": one})
		if !reflect.DeepEqual(got, path.Paths{path.Root("binary_data_wo_revision")}) {
			t.Errorf("RequiresReplace = %v, want [binary_data_wo_revision]", got)
		}
	})

	t.Run("sdkv2 0 to null revision does not replace", func(t *testing.T) {
		zero := tftypes.NewValue(tftypes.Number, 0)
		null := tftypes.NewValue(tftypes.Number, nil)
		got := runModifyPlan(
			baseImmutableState,
			map[string]tftypes.Value{"data_wo_revision": zero},
			map[string]tftypes.Value{"data_wo_revision": null},
			map[string]tftypes.Value{"data_wo_revision": null},
		)
		if len(got) != 0 {
			t.Errorf("RequiresReplace = %v, want empty", got)
		}
	})

	t.Run("immutable false replaces", func(t *testing.T) {
		f := tftypes.NewValue(tftypes.Bool, false)
		got := runModifyPlan(baseImmutableState, nil, map[string]tftypes.Value{"immutable": f}, map[string]tftypes.Value{"immutable": f})
		if !reflect.DeepEqual(got, path.Paths{path.Root("immutable")}) {
			t.Errorf("RequiresReplace = %v, want [immutable]", got)
		}
	})

	t.Run("unchanged immutable and revisions stays in place", func(t *testing.T) {
		got := runModifyPlan(baseImmutableState, nil, nil, nil)
		if len(got) != 0 {
			t.Errorf("RequiresReplace = %v, want empty", got)
		}
	})
}

func TestSecretV1PatchOps(t *testing.T) {
	baseMeta := []common.NamespacedMetadataModel{{
		MetadataModel: common.MetadataModel{
			MetadataBase: common.MetadataBase{
				Name:        types.StringValue("creds"),
				Labels:      types.MapNull(types.StringType),
				Annotations: types.MapNull(types.StringType),
			},
		},
		Namespace: types.StringValue("team"),
	}}
	strMap := func(m map[string]string) types.Map {
		elems := make(map[string]attr.Value, len(m))
		for k, v := range m {
			elems[k] = types.StringValue(v)
		}
		return types.MapValueMust(types.StringType, elems)
	}

	t.Run("stale data scrub with unchanged data_wo_revision sends no patch", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:       baseMeta,
				Data:           strMap(map[string]string{"old": "val"}),
				DataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:       baseMeta,
				Data:           types.MapNull(types.StringType),
				DataWORevision: types.Int64Value(1),
			},
		}
		if ops := secretV1PatchOps(in); len(ops) != 0 {
			t.Errorf("ops = %v, want empty", ops)
		}
	})

	t.Run("sdkv2 0 to null revision sends no patch", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:       baseMeta,
				Data:           strMap(map[string]string{"k": "v"}),
				DataWORevision: types.Int64Value(0),
			},
			Plan: SecretV1Model{
				Metadata:       baseMeta,
				Data:           strMap(map[string]string{"k": "v"}),
				DataWORevision: types.Int64Null(),
			},
		}
		if ops := secretV1PatchOps(in); len(ops) != 0 {
			t.Errorf("ops = %v, want empty", ops)
		}
	})

	t.Run("data_wo to data converges in one patch", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:       baseMeta,
				Data:           types.MapNull(types.StringType),
				DataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:       baseMeta,
				Data:           strMap(map[string]string{"password": "plain"}),
				DataWORevision: types.Int64Null(),
			},
		}
		ops := secretV1PatchOps(in)
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{
				Path:  "/data",
				Value: map[string]any{"password": base64.StdEncoding.EncodeToString([]byte("plain"))},
			},
		}
		if !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})

	t.Run("rotating one write-only map keeps the other's keys", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				DataWORevision:       types.Int64Value(1),
				BinaryDataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				DataWORevision:       types.Int64Value(2),
				BinaryDataWORevision: types.Int64Value(1),
			},
			DataWO:       strMap(map[string]string{"text": "two"}),
			BinaryDataWO: strMap(map[string]string{"frame": "AAEC"}),
		}
		ops := secretV1PatchOps(in)
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{
				Path: "/data",
				Value: map[string]any{
					"text":  base64.StdEncoding.EncodeToString([]byte("two")),
					"frame": "AAEC",
				},
			},
		}
		if !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})

	t.Run("removing data_wo clears the text keys", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:       baseMeta,
				Data:           types.MapNull(types.StringType),
				DataWORevision: types.Int64Value(1),
				BinaryData:     strMap(map[string]string{"frame": "AAEC"}),
			},
			Plan: SecretV1Model{
				Metadata:   baseMeta,
				Data:       types.MapUnknown(types.StringType),
				BinaryData: strMap(map[string]string{"frame": "AAEC"}),
			},
		}
		ops := secretV1PatchOps(in)
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{Path: "/data", Value: map[string]any{"frame": "AAEC"}},
		}
		if !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})
	t.Run("stale data cleared next to binary_data_wo sends no patch", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 strMap(map[string]string{"old": "val"}),
				BinaryDataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				BinaryDataWORevision: types.Int64Value(1),
			},
			BinaryDataWO: strMap(map[string]string{"frame": "AAEC"}),
		}
		if ops := secretV1PatchOps(in); len(ops) != 0 {
			t.Errorf("ops = %v, want empty", ops)
		}
	})

	t.Run("removing binary_data_wo does not write stale data back", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 strMap(map[string]string{"old": "secret"}),
				BinaryDataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:   baseMeta,
				Data:       types.MapUnknown(types.StringType),
				BinaryData: strMap(map[string]string{"frame": "AQID"}),
			},
		}
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{Path: "/data", Value: map[string]any{"frame": "AQID"}},
		}
		if ops := secretV1PatchOps(in); !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})

	t.Run("removing data_wo keeps binary_data_wo", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				DataWORevision:       types.Int64Value(1),
				BinaryDataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				BinaryDataWORevision: types.Int64Value(1),
			},
			BinaryDataWO: strMap(map[string]string{"frame": "AAEC"}),
		}
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{Path: "/data", Value: map[string]any{"frame": "AAEC"}},
		}
		if ops := secretV1PatchOps(in); !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})

	t.Run("label change with both write-only maps sends no data", func(t *testing.T) {
		labelled := []common.NamespacedMetadataModel{baseMeta[0]}
		labelled[0].Labels = strMap(map[string]string{"tier": "api"})
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata:             baseMeta,
				Data:                 types.MapNull(types.StringType),
				DataWORevision:       types.Int64Value(1),
				BinaryDataWORevision: types.Int64Value(1),
			},
			Plan: SecretV1Model{
				Metadata:             labelled,
				Data:                 types.MapNull(types.StringType),
				DataWORevision:       types.Int64Value(1),
				BinaryDataWORevision: types.Int64Value(1),
			},
			DataWO:       strMap(map[string]string{"text": "one"}),
			BinaryDataWO: strMap(map[string]string{"frame": "AAEC"}),
		}
		for _, op := range secretV1PatchOps(in) {
			if add, ok := op.(*kubernetes.AddOperation); ok && add.Path == "/data" {
				t.Fatalf("unexpected /data operation: %#v", add)
			}
		}
	})

	t.Run("key moving into binary_data keeps the other keys", func(t *testing.T) {
		in := secretV1PatchInput{
			State: SecretV1Model{
				Metadata: baseMeta,
				Data:     strMap(map[string]string{"cert": "pem", "user": "admin"}),
			},
			Plan: SecretV1Model{
				Metadata:   baseMeta,
				Data:       types.MapUnknown(types.StringType),
				BinaryData: strMap(map[string]string{"cert": "AQID"}),
			},
		}
		want := kubernetes.PatchOperations{
			&kubernetes.AddOperation{Path: "/data", Value: map[string]any{
				"cert": "AQID",
				"user": base64.StdEncoding.EncodeToString([]byte("admin")),
			}},
		}
		if ops := secretV1PatchOps(in); !reflect.DeepEqual(ops, want) {
			t.Errorf("ops = %#v, want %#v", ops, want)
		}
	})
}

// secretPlanDataWith runs secretDataPlanModifier with state and configuration derived from
// secretPlanTestState (data = {a = "old"}, data_wo_revision = 1), replacing the given top-level
// attributes, and returns the planned data.
func secretPlanDataWith(t *testing.T, stateSet, configSet map[string]tftypes.Value) types.Map {
	t.Helper()
	ctx := context.Background()
	var schemaResp fwresource.SchemaResponse
	(&SecretV1{}).Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	s := schemaResp.Schema
	typ := s.Type().TerraformType(ctx)

	state := tfsdk.State{Schema: s, Raw: secretPlanTestValue(t, ctx, typ, secretPlanTestState, stateSet)}
	configRaw := secretPlanTestValue(t, ctx, typ, secretPlanTestState, configSet)
	config := tfsdk.Config{Schema: s, Raw: configRaw}

	var stateData, configData types.Map
	if diags := state.GetAttribute(ctx, path.Root("data"), &stateData); diags.HasError() {
		t.Fatal(diags)
	}
	if diags := config.GetAttribute(ctx, path.Root("data"), &configData); diags.HasError() {
		t.Fatal(diags)
	}
	req := planmodifier.MapRequest{
		Path: path.Root("data"), Config: config, ConfigValue: configData,
		Plan: tfsdk.Plan{Schema: s, Raw: configRaw}, PlanValue: configData,
		State: state, StateValue: stateData,
	}
	resp := planmodifier.MapResponse{PlanValue: req.PlanValue}
	secretDataPlanModifier{}.PlanModifyMap(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.PlanValue
}

// TestSecretV1DataPlanOmitted covers the plan for an omitted data with no write-only revision
// configured: the prior value, unless the apply changes the Secret's keys.
func TestSecretV1DataPlanOmitted(t *testing.T) {
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	binary := func(elems map[string]tftypes.Value) tftypes.Value {
		return tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, elems)
	}
	nullData := tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, nil)
	nullRev := tftypes.NewValue(tftypes.Number, nil)
	noRevision := map[string]tftypes.Value{"data_wo_revision": nullRev}
	config := func(set map[string]tftypes.Value) map[string]tftypes.Value {
		out := map[string]tftypes.Value{"data": nullData, "data_wo_revision": nullRev, "data_wo": nullData}
		for k, v := range set {
			out[k] = v
		}
		return out
	}

	for name, tc := range map[string]struct {
		state, config map[string]tftypes.Value
		wantUnknown   bool
	}{
		"nothing changes the keys": {state: noRevision, config: config(nil)},
		"stored revision removed":  {state: nil, config: config(nil), wantUnknown: true},
		"key moves into binary_data": {
			state: noRevision, config: config(map[string]tftypes.Value{"binary_data": binary(map[string]tftypes.Value{"a": str("AQID")})}),
			wantUnknown: true,
		},
		"key moves with a value unknown at plan": {
			state: noRevision, config: config(map[string]tftypes.Value{"binary_data": binary(map[string]tftypes.Value{
				"a": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
			})}),
			wantUnknown: true,
		},
		"null element does not move the key": {
			state: noRevision, config: config(map[string]tftypes.Value{"binary_data": binary(map[string]tftypes.Value{
				"a": tftypes.NewValue(tftypes.String, nil),
			})}),
		},
		"other binary_data key": {
			state: noRevision, config: config(map[string]tftypes.Value{"binary_data": binary(map[string]tftypes.Value{"b": str("AQID")})}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := secretPlanDataWith(t, tc.state, tc.config)
			if tc.wantUnknown {
				if !got.IsUnknown() {
					t.Errorf("planned data %s, want unknown", got)
				}
				return
			}
			want := types.MapValueMust(types.StringType, map[string]attr.Value{"a": types.StringValue("old")})
			if !got.Equal(want) {
				t.Errorf("planned data %s, want the prior %s", got, want)
			}
		})
	}
}

// TestSecretV1ValidateDataMaps covers the combinations of data, binary_data, data_wo and
// binary_data_wo that the configuration may not use.
func TestSecretV1ValidateDataMaps(t *testing.T) {
	ctx := context.Background()
	var schemaResp fwresource.SchemaResponse
	(&SecretV1{}).Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	s := schemaResp.Schema
	typ := s.Type().TerraformType(ctx)

	mapType := tftypes.Map{ElementType: tftypes.String}
	m := func(elems map[string]tftypes.Value) tftypes.Value { return tftypes.NewValue(mapType, elems) }
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	null := tftypes.NewValue(mapType, nil)
	unknown := tftypes.NewValue(mapType, tftypes.UnknownValue)

	for name, tc := range map[string]struct {
		data, binaryData, dataWO, binaryDataWO tftypes.Value
		wantSummary                            string
	}{
		"data and binary_data":               {data: m(map[string]tftypes.Value{"a": str("x")}), binaryData: m(map[string]tftypes.Value{"b": str("AQID")}), dataWO: null, binaryDataWO: null},
		"data_wo and binary_data_wo":         {data: null, binaryData: null, dataWO: m(map[string]tftypes.Value{"a": str("x")}), binaryDataWO: m(map[string]tftypes.Value{"b": str("AQID")})},
		"data with binary_data_wo":           {data: m(map[string]tftypes.Value{"a": str("x")}), binaryData: null, dataWO: null, binaryDataWO: m(map[string]tftypes.Value{"b": str("AQID")}), wantSummary: "Write-only and normal data cannot be mixed"},
		"binary_data with data_wo":           {data: null, binaryData: m(map[string]tftypes.Value{"b": str("AQID")}), dataWO: m(map[string]tftypes.Value{"a": str("x")}), binaryDataWO: null, wantSummary: "Write-only and normal data cannot be mixed"},
		"unknown map skips the mixing check": {data: unknown, binaryData: null, dataWO: null, binaryDataWO: m(map[string]tftypes.Value{"b": str("AQID")})},
		"same key in data maps":              {data: m(map[string]tftypes.Value{"dup": str("x")}), binaryData: m(map[string]tftypes.Value{"dup": str("AQID")}), dataWO: null, binaryDataWO: null, wantSummary: "Duplicate Secret data key"},
		"same key with null element":         {data: m(map[string]tftypes.Value{"dup": tftypes.NewValue(tftypes.String, nil)}), binaryData: m(map[string]tftypes.Value{"dup": str("AQID")}), dataWO: null, binaryDataWO: null, wantSummary: "Duplicate Secret data key"},
		"same key in write-only maps":        {data: null, binaryData: null, dataWO: m(map[string]tftypes.Value{"dup": str("x")}), binaryDataWO: m(map[string]tftypes.Value{"dup": str("AQID")}), wantSummary: "Duplicate Secret data key"},
		"unknown map skips key check":        {data: unknown, binaryData: m(map[string]tftypes.Value{"dup": str("AQID")}), dataWO: null, binaryDataWO: null},
	} {
		t.Run(name, func(t *testing.T) {
			raw := secretPlanTestValue(t, ctx, typ, secretPlanTestState, map[string]tftypes.Value{
				"data": tc.data, "binary_data": tc.binaryData, "data_wo": tc.dataWO, "binary_data_wo": tc.binaryDataWO,
			})
			diags := secretValidateDataMaps(ctx, tfsdk.Config{Schema: s, Raw: raw})
			if tc.wantSummary == "" {
				if diags.HasError() {
					t.Fatalf("unexpected error: %v", diags)
				}
				return
			}
			if !diags.HasError() || diags.Errors()[0].Summary() != tc.wantSummary {
				t.Fatalf("diagnostics %v, want %q", diags, tc.wantSummary)
			}
		})
	}
}

// TestSecretV1ModifyPlanRevalidates checks that ModifyPlan repeats the data map checks for
// values that were unknown when the configuration was validated.
func TestSecretV1ModifyPlanRevalidates(t *testing.T) {
	ctx := context.Background()
	r := &SecretV1{}
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	s := schemaResp.Schema
	typ := s.Type().TerraformType(ctx)
	mapType := tftypes.Map{ElementType: tftypes.String}
	m := func(elems map[string]tftypes.Value) tftypes.Value { return tftypes.NewValue(mapType, elems) }
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	null := tftypes.NewValue(mapType, nil)
	nullRev := tftypes.NewValue(tftypes.Number, nil)

	for name, tc := range map[string]struct {
		set         map[string]tftypes.Value
		wantSummary string
	}{
		"mixed once known": {set: map[string]tftypes.Value{
			"data": m(map[string]tftypes.Value{"a": str("x")}), "data_wo": null, "data_wo_revision": nullRev,
			"binary_data_wo": m(map[string]tftypes.Value{"b": str("AQID")}), "binary_data_wo_revision": tftypes.NewValue(tftypes.Number, 1),
		}, wantSummary: "Write-only and normal data cannot be mixed"},
		"conditional resolved to null": {set: map[string]tftypes.Value{
			"data": null, "data_wo": null, "data_wo_revision": nullRev,
			"binary_data_wo": m(map[string]tftypes.Value{"b": str("AQID")}), "binary_data_wo_revision": tftypes.NewValue(tftypes.Number, 1),
		}},
		"duplicate key once known": {set: map[string]tftypes.Value{
			"data": m(map[string]tftypes.Value{"dup": str("x")}), "data_wo": null, "data_wo_revision": nullRev,
			"binary_data": m(map[string]tftypes.Value{"dup": str("AQID")}),
		}, wantSummary: "Duplicate Secret data key"},
		"invalid base64 once known": {set: map[string]tftypes.Value{
			"data": null, "data_wo": null, "data_wo_revision": nullRev,
			"binary_data": m(map[string]tftypes.Value{"b": str("not base64!")}),
		}, wantSummary: "Invalid Attribute Value"},
	} {
		t.Run(name, func(t *testing.T) {
			raw := secretPlanTestValue(t, ctx, typ, secretPlanTestState, tc.set)
			resp := fwresource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: raw.Copy()}}
			r.ModifyPlan(ctx, fwresource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: raw},
				Plan:   tfsdk.Plan{Schema: s, Raw: raw},
				State:  tfsdk.State{Schema: s, Raw: tftypes.NewValue(typ, nil)},
			}, &resp)
			if tc.wantSummary == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected error: %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != tc.wantSummary {
				t.Fatalf("diagnostics %v, want %q", resp.Diagnostics, tc.wantSummary)
			}
		})
	}
}

// TestSecretV1MoveStateRevisions checks that MoveState turns the 0 SDKv2 stores for a removed
// write-only revision into null, keeps a set revision, and stores the default true for a
// wait_for_service_account_token that an SDKv2 import left null.
func TestSecretV1MoveStateRevisions(t *testing.T) {
	ctx := context.Background()
	r := &SecretV1{}
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	identitySchema := common.NamespacedIdentitySchema()
	raw := `{"id":"team/creds","metadata":[{"name":"creds","namespace":"team","uid":"uid-1","resource_version":"10",` +
		`"generation":0,"labels":null,"annotations":null,"generate_name":""}],"data":null,"binary_data":null,` +
		`"data_wo_revision":0,"binary_data_wo_revision":2,"immutable":false,"type":"Opaque","wait_for_service_account_token":null}`
	req := fwresource.MoveStateRequest{
		SourceTypeName:        "kubernetes_secret",
		SourceProviderAddress: "registry.terraform.io/hashicorp/kubernetes",
		SourceRawState:        &tfprotov6.RawState{JSON: []byte(raw)},
	}
	resp := fwresource.MoveStateResponse{
		TargetState:    tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil)},
		TargetIdentity: &tfsdk.ResourceIdentity{Schema: identitySchema, Raw: tftypes.NewValue(identitySchema.Type().TerraformType(ctx), nil)},
	}
	r.MoveState(ctx)[0].StateMover(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var state SecretV1Model
	if diags := resp.TargetState.Get(ctx, &state); diags.HasError() {
		t.Fatal(diags)
	}
	if !state.DataWORevision.IsNull() {
		t.Errorf("data_wo_revision = %s, want null", state.DataWORevision)
	}
	if state.BinaryDataWORevision.ValueInt64() != 2 {
		t.Errorf("binary_data_wo_revision = %s, want 2", state.BinaryDataWORevision)
	}
	if !state.WaitForServiceAccountToken.ValueBool() {
		t.Errorf("wait_for_service_account_token = %s, want true", state.WaitForServiceAccountToken)
	}
}
