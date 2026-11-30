// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	sdkschema "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func testSDKv2BlockAdapter() *SDKv2BlockAdapter {
	return NewSDKv2BlockAdapter("spec", schema.ListNestedBlock{NestedObject: schema.NestedBlockObject{
		Attributes: map[string]schema.Attribute{
			"assigned":  schema.StringAttribute{Optional: true, Computed: true},
			"defaulted": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"capacity":  schema.MapAttribute{Required: true, ElementType: types.StringType},
			"options":   schema.SetAttribute{Optional: true, ElementType: types.StringType},
			"reference": schema.SingleNestedAttribute{Optional: true, Computed: true, Attributes: map[string]schema.Attribute{
				"name": schema.StringAttribute{Required: true},
			}},
		},
		Blocks: map[string]schema.Block{
			"source": schema.ListNestedBlock{NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
				"path":      schema.StringAttribute{Required: true},
				"read_only": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false)},
			}}},
		},
	}}, "spec.capacity")
}

func testSDKv2BlockValue(t *testing.T, adapter *SDKv2BlockAdapter, state string) types.List {
	t.Helper()
	ctx := context.Background()
	raw, err := (&tfprotov6.RawState{JSON: []byte(state)}).Unmarshal(adapter.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	value, err := adapter.Type().ValueFromTerraform(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	return value.(types.List)
}

func TestSDKv2BlockAdapterFromSDKv2(t *testing.T) {
	adapter := testSDKv2BlockAdapter()
	bound := []interface{}{map[string]interface{}{
		"capacity":  map[string]string{"storage": "1Gi"},
		"reference": []interface{}{map[string]interface{}{"name": "claim"}},
		"source":    []interface{}{map[string]interface{}{"path": "/data"}},
	}}
	unbound := []interface{}{map[string]interface{}{"capacity": map[string]string{"storage": "1Gi"}}}

	cases := map[string]struct {
		raw   []interface{}
		prior string
		want  string
	}{
		"no prior: unset scalars are zero, collections and objects null, blocks empty": {
			raw:   unbound,
			prior: `null`,
			want:  `[{"assigned":"","defaulted":"","capacity":{"storage":"1Gi"},"options":null,"reference":null,"source":[]}]`,
		},
		"a prior empty set and an equal quantity keep their spelling": {
			raw:   unbound,
			prior: `[{"assigned":"","defaulted":"","capacity":{"storage":"1024Mi"},"options":[],"reference":null,"source":[]}]`,
			want:  `[{"assigned":"","defaulted":"","capacity":{"storage":"1024Mi"},"options":[],"reference":null,"source":[]}]`,
		},
		"a one-element list is a single object, and a changed quantity is recorded": {
			raw:   bound,
			prior: `[{"assigned":null,"defaulted":"","capacity":{"storage":"2Gi"},"options":null,"reference":null,"source":[{"path":"/data","read_only":false}]}]`,
			want:  `[{"assigned":"","defaulted":"","capacity":{"storage":"1Gi"},"options":null,"reference":{"name":"claim"},"source":[{"path":"/data","read_only":false}]}]`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, diags := adapter.FromSDKv2(c.raw, testSDKv2BlockValue(t, adapter, c.prior))
			if diags.HasError() {
				t.Fatal(diags)
			}
			if want := testSDKv2BlockValue(t, adapter, c.want); !got.Equal(want) {
				t.Fatalf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestSDKv2BlockAdapterToSDKv2(t *testing.T) {
	adapter := testSDKv2BlockAdapter()
	value := testSDKv2BlockValue(t, adapter, `[{"assigned":null,"defaulted":"","capacity":{"storage":"1Gi"},"options":["ro"],"reference":{"name":"claim"},"source":[]}]`)
	got := adapter.ToSDKv2(value)[0].(map[string]interface{})

	// The SDKv2 expanders read zero values for unset arguments and a list for an object.
	if got["assigned"] != "" || got["capacity"].(map[string]interface{})["storage"] != "1Gi" || len(got["source"].([]interface{})) != 0 {
		t.Fatalf("unexpected values: %#v", got)
	}
	if !got["options"].(*sdkschema.Set).Contains("ro") {
		t.Fatalf("options is not a set holding ro: %#v", got["options"])
	}
	reference := got["reference"].([]interface{})
	if len(reference) != 1 || reference[0].(map[string]interface{})["name"] != "claim" {
		t.Fatalf("reference is not a one-element list: %#v", reference)
	}
	unset := testSDKv2BlockValue(t, adapter, `[{"assigned":null,"defaulted":"","capacity":{},"options":null,"reference":null,"source":[]}]`)
	if reference := adapter.ToSDKv2(unset)[0].(map[string]interface{})["reference"].([]interface{}); len(reference) != 0 {
		t.Fatalf("a null object is not an empty list: %#v", reference)
	}
}
