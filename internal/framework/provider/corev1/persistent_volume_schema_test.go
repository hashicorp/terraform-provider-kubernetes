// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"maps"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	sdkschema "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/corev1"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

// The Framework schemas keep the arguments of the SDKv2 schemas, which the
// deprecated resources still serve: names, required arguments, defaults and
// descriptions. claim_ref is an object instead of a block.
func TestPersistentVolumeSchemasMatchSDKv2(t *testing.T) {
	sdk := kubernetes.Provider().ResourcesMap
	for deprecated, migrated := range map[string]fwresource.Resource{
		"kubernetes_persistent_volume":       corev1.NewPersistentVolumeV1(),
		"kubernetes_persistent_volume_claim": corev1.NewPersistentVolumeClaimV1(),
	} {
		var resp fwresource.SchemaResponse
		migrated.Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
		fields := map[string]*sdkschema.Schema{}
		for name, field := range sdk[deprecated].Schema {
			// The metadata block has its own tests.
			if name != "metadata" {
				fields[name] = field
			}
		}
		// The schema is shared, so its maps are copied before trimming.
		attributes, blocks := maps.Clone(resp.Schema.Attributes), maps.Clone(resp.Schema.Blocks)
		delete(attributes, "id")
		delete(blocks, "metadata")
		delete(blocks, "timeouts")
		compareWithSDKv2(t, deprecated, fields, attributes, blocks)
	}
}

// frameworkOnlyFields are newer Kubernetes fields that only the Framework schemas have.
var frameworkOnlyFields = map[string]bool{
	"kubernetes_persistent_volume.spec.volume_attributes_class_name":       true,
	"kubernetes_persistent_volume_claim.spec.volume_attributes_class_name": true,
	"kubernetes_persistent_volume_claim.spec.data_source":                  true,
	"kubernetes_persistent_volume_claim.spec.data_source_ref":              true,
}

func compareWithSDKv2(t *testing.T, at string, fields map[string]*sdkschema.Schema, attributes map[string]schema.Attribute, blocks map[string]schema.Block) {
	t.Helper()
	for name := range attributes {
		if fields[name] == nil && !frameworkOnlyFields[at+"."+name] {
			t.Errorf("%s.%s is not in the SDKv2 schema", at, name)
		}
	}
	for name := range blocks {
		if fields[name] == nil {
			t.Errorf("%s.%s is not in the SDKv2 schema", at, name)
		}
	}
	for name, field := range fields {
		at := at + "." + name
		if nested, ok := field.Elem.(*sdkschema.Resource); ok {
			switch block := blocks[name].(type) {
			case schema.ListNestedBlock:
				compareWithSDKv2(t, at, nested.Schema, block.NestedObject.Attributes, block.NestedObject.Blocks)
			default:
				object, ok := attributes[name].(schema.SingleNestedAttribute)
				if !ok {
					t.Errorf("%s is neither a block nor an object", at)
					continue
				}
				compareWithSDKv2(t, at, nested.Schema, object.Attributes, nil)
			}
			continue
		}
		attribute := attributes[name]
		if attribute == nil {
			t.Errorf("%s is missing", at)
			continue
		}
		if attribute.IsRequired() != field.Required {
			t.Errorf("%s: required is %t, SDKv2 has %t", at, attribute.IsRequired(), field.Required)
		}
		if attribute.GetDescription() != field.Description {
			t.Errorf("%s: description differs from SDKv2", at)
		}
		// An optional scalar holds its SDKv2 default, or the zero value SDKv2
		// stored; one that Kubernetes fills in has none.
		want := ""
		switch {
		case field.Required || field.Computed:
		case field.Default != nil:
			want = fmt.Sprintf("%q", fmt.Sprint(field.Default))
		case field.Type == sdkschema.TypeString:
			want = `""`
		case field.Type == sdkschema.TypeBool:
			want = `"false"`
		case field.Type == sdkschema.TypeInt:
			want = `"0"`
		}
		if got := scalarDefault(attribute); got != want {
			t.Errorf("%s: default is %s, expected %s", at, got, want)
		}
	}
}

// scalarDefault returns the quoted default of a string, bool or number
// attribute, and "" for an attribute without one.
func scalarDefault(attribute schema.Attribute) string {
	ctx := context.Background()
	switch a := attribute.(type) {
	case schema.StringAttribute:
		if a.Default != nil {
			var resp defaults.StringResponse
			a.Default.DefaultString(ctx, defaults.StringRequest{}, &resp)
			return fmt.Sprintf("%q", resp.PlanValue.ValueString())
		}
	case schema.BoolAttribute:
		if a.Default != nil {
			var resp defaults.BoolResponse
			a.Default.DefaultBool(ctx, defaults.BoolRequest{}, &resp)
			return fmt.Sprintf("%q", fmt.Sprint(resp.PlanValue.ValueBool()))
		}
	case schema.Int64Attribute:
		if a.Default != nil {
			var resp defaults.Int64Response
			a.Default.DefaultInt64(ctx, defaults.Int64Request{}, &resp)
			return fmt.Sprintf("%q", fmt.Sprint(resp.PlanValue.ValueInt64()))
		}
	}
	return ""
}
