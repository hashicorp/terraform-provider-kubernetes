// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package openapi

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNewFoundryFromSpecV3(t *testing.T) {
	sampleSchema := map[string]interface{}{
		"properties": map[string]interface{}{
			"foo": map[string]interface{}{
				"type": "string",
			},
			"bar": map[string]interface{}{
				"type": "number",
			},
		},
		"type": "object",
	}

	spec := SchemaToSpec("com.hashicorp.v1.TestCrd", sampleSchema)
	j, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("Error: %+v", err)
	}

	f, err := NewFoundryFromSpecV3(j)
	if err != nil {
		t.Fatalf("Error: %+v", err)
	}

	if f.(*foapiv3).doc == nil {
		t.Fail()
	}
	if f.(*foapiv3).doc.Components.Schemas == nil {
		t.Fail()
	}
	crd, ok := f.(*foapiv3).doc.Components.Schemas["com.hashicorp.v1.TestCrd"]
	if !ok {
		t.Fail()
	}
	if crd == nil || crd.Value == nil {
		t.Fail()
	}
	if !crd.Value.Type.Is("object") {
		t.Fail()
	}
	if crd.Value.Properties == nil {
		t.Fail()
	}
	foo, ok := crd.Value.Properties["foo"]
	if !ok {
		t.Fail()
	}
	if !foo.Value.Type.Is("string") {
		t.Fail()
	}
	bar, ok := crd.Value.Properties["bar"]
	if !ok {
		t.Fail()
	}
	if !bar.Value.Type.Is("number") {
		t.Fail()
	}
}

func TestFoundrySchemaTypesAndHints(t *testing.T) {
	crdSchema := map[string]interface{}{
		"type": "object",
		"x-kubernetes-group-version-kind": []interface{}{
			map[string]interface{}{"group": "example.com", "version": "v1", "kind": "Example"},
		},
		"properties": map[string]interface{}{
			"labels": map[string]interface{}{"type": "object", "additionalProperties": map[string]interface{}{"type": "string"}},
			"freeform": map[string]interface{}{"type": "object", "additionalProperties": map[string]interface{}{
				"x-kubernetes-preserve-unknown-fields": true,
			}},
			"values":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "number"}},
			"unknown": map[string]interface{}{"x-kubernetes-preserve-unknown-fields": true},
			"choice":  map[string]interface{}{"x-kubernetes-int-or-string": true},
			"opaque":  map[string]interface{}{"type": "object", "additionalProperties": true},
			"empty":   map[string]interface{}{"type": ""},
		},
	}
	gvk := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Example"}
	want := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"labels":   tftypes.Map{ElementType: tftypes.String},
		"freeform": tftypes.Map{ElementType: tftypes.DynamicPseudoType},
		"values":   tftypes.List{ElementType: tftypes.Number},
		"unknown":  tftypes.DynamicPseudoType,
		"choice":   tftypes.String,
		"opaque":   tftypes.DynamicPseudoType,
		"empty":    tftypes.DynamicPseudoType,
	}}
	wantHints := map[string]string{
		`AttributeName("unknown")`:                        manifest.PreserveUnknownFieldsLabel,
		`AttributeName("choice")`:                         "io.k8s.apimachinery.pkg.util.intstr.IntOrString",
		`AttributeName("freeform").ElementKeyString("#")`: manifest.PreserveUnknownFieldsLabel,
	}

	tests := map[string]struct {
		spec map[string]interface{}
		new  func([]byte) (Foundry, error)
	}{
		"v2": {
			spec: map[string]interface{}{"swagger": "2.0", "definitions": map[string]interface{}{"Example": crdSchema}},
			new:  NewFoundryFromSpecV2,
		},
		"v3": {
			spec: SchemaToSpec("", crdSchema),
			new:  NewFoundryFromSpecV3,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			foundry, err := tc.new(data)
			if err != nil {
				t.Fatal(err)
			}
			got, hints, err := foundry.GetTypeByGVK(gvk)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Is(want) {
				t.Fatalf("got type %#v; want %#v", got, want)
			}
			if !reflect.DeepEqual(hints, wantHints) {
				t.Fatalf("got hints %#v; want %#v", hints, wantHints)
			}
		})
	}
}
