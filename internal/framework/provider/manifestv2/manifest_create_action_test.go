// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package manifestv2

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestManifestCreateRequested(t *testing.T) {
	manifest := func(text string) types.Dynamic {
		value, err := fromJSON(context.Background(), decodeJSON(t, text))
		if err != nil {
			t.Fatal(err)
		}
		return types.DynamicValue(value)
	}
	none, noYAML := types.DynamicNull(), types.StringNull()
	for name, tc := range map[string]struct {
		config createModel
		want   string // the generated name prefix or the name, or the error
	}{
		"manifest":      {createModel{Manifest: manifest(`{"apiVersion":"example.com/v1","kind":"Backup","metadata":{"generateName":"orders-"}}`), YAMLBody: noYAML}, "orders-"},
		"yaml":          {createModel{Manifest: none, YAMLBody: types.StringValue("apiVersion: v1\nkind: Pod\nmetadata:\n  name: once\n")}, "once"},
		"both":          {createModel{Manifest: manifest(`{"kind":"Pod"}`), YAMLBody: types.StringValue("kind: Pod")}, "exactly one"},
		"neither":       {createModel{Manifest: none, YAMLBody: noYAML}, "exactly one"},
		"no kind":       {createModel{Manifest: manifest(`{"apiVersion":"v1","metadata":{"name":"x"}}`), YAMLBody: noYAML}, "apiVersion and kind"},
		"no name":       {createModel{Manifest: manifest(`{"apiVersion":"v1","kind":"Pod","metadata":{"labels":{"a":"b"}}}`), YAMLBody: noYAML}, "generateName or metadata.name"},
		"text":          {createModel{Manifest: types.DynamicValue(types.StringValue("kind: Pod")), YAMLBody: noYAML}, "yaml_body"},
		"not known yet": {createModel{Manifest: types.DynamicUnknown(), YAMLBody: noYAML}, errNotKnown.Error()},
	} {
		obj, err := tc.config.requested()
		switch {
		case err != nil && !strings.Contains(err.Error(), tc.want):
			t.Errorf("%s: %v", name, err)
		case err == nil && obj.GetGenerateName()+obj.GetName() != tc.want:
			t.Errorf("%s: created %s%s", name, obj.GetGenerateName(), obj.GetName())
		}
	}
}

// The wait ends as soon as the object shows a failure, and only succeeds on
// the state it waits for.
func TestManifestCreateExpectations(t *testing.T) {
	conditionType := types.ObjectType{AttrTypes: map[string]attr.Type{"type": types.StringType, "status": types.StringType}}
	block := func(ready bool, field, pattern string, condition ...string) types.Object {
		fields := types.MapNull(types.StringType)
		if field != "" {
			fields = types.MapValueMust(types.StringType, map[string]attr.Value{field: types.StringValue(pattern)})
		}
		var conditions []attr.Value
		if len(condition) == 2 {
			conditions = append(conditions, types.ObjectValueMust(conditionType.AttrTypes, map[string]attr.Value{
				"type": types.StringValue(condition[0]), "status": types.StringValue(condition[1]),
			}))
		}
		attrs := map[string]attr.Value{"fields": fields, "condition": types.ListValueMust(conditionType, conditions)}
		attrTypes := map[string]attr.Type{"fields": types.MapType{ElemType: types.StringType}, "condition": types.ListType{ElemType: conditionType}}
		if ready {
			attrs["ready"], attrTypes["ready"] = types.BoolNull(), types.BoolType
		}
		return types.ObjectValueMust(attrTypes, attrs)
	}
	outcome := func(config createModel, status string) (bool, error) {
		expected, err := config.expectations(context.Background(), identity{})
		if err != nil {
			return false, err
		}
		obj := &unstructured.Unstructured{Object: decodeJSON(t, `{"status":`+status+`}`)}
		for _, e := range expected {
			if met, _, err := e.Met(obj); err != nil || !met {
				return false, err
			}
		}
		return true, nil
	}
	phase := createModel{Wait: block(true, "status.phase", "^completed$"), Failure: block(false, "status.phase", "^failed$")}
	condition := createModel{Wait: block(true, "", "", "Succeeded", "True"), Failure: block(false, "", "", "Succeeded", "False")}
	for name, tc := range map[string]struct {
		config createModel
		status string
		done   bool
		failed bool
	}{
		"phase running":     {phase, `{"phase":"running"}`, false, false},
		"phase completed":   {phase, `{"phase":"completed"}`, true, false},
		"phase failed":      {phase, `{"phase":"failed"}`, false, true},
		"no status yet":     {phase, `{}`, false, false},
		"condition unknown": {condition, `{"conditions":[{"type":"Succeeded","status":"Unknown"}]}`, false, false},
		"condition true":    {condition, `{"conditions":[{"type":"Succeeded","status":"True"}]}`, true, false},
		"condition false":   {condition, `{"conditions":[{"type":"Succeeded","status":"False","reason":"Timeout"}]}`, false, true},
	} {
		done, err := outcome(tc.config, tc.status)
		if done != tc.done || (err != nil) != tc.failed {
			t.Errorf("%s: done %t, error %v", name, done, err)
		}
	}
	null := types.ObjectNull(nil)
	if _, err := (createModel{Wait: null, Failure: block(false, "status.phase", "^failed$")}).expectations(context.Background(), identity{}); err == nil {
		t.Error("a failure block without a wait block was accepted")
	}
	if _, err := (createModel{Wait: block(true, "status.phase", "("), Failure: null}).expectations(context.Background(), identity{}); err == nil || errors.Is(err, errNotKnown) {
		t.Errorf("an invalid pattern was accepted: %v", err)
	}

	// A block that asks for nothing is refused, unless that cannot be told yet.
	fields := func(value attr.Value) types.Object {
		wait := block(true, "", "").Attributes()
		wait["fields"] = value
		return types.ObjectValueMust(block(true, "", "").AttributeTypes(context.Background()), wait)
	}
	nullPattern := types.MapValueMust(types.StringType, map[string]attr.Value{"status.phase": types.StringNull()})
	for name, tc := range map[string]struct {
		config createModel
		want   string
	}{
		"empty wait block":    {createModel{Wait: block(true, "", ""), Failure: null}, "wait block has no condition"},
		"empty failure block": {createModel{Wait: block(true, "status.phase", "x"), Failure: block(false, "", "")}, "failure block has no condition"},
		"null pattern":        {createModel{Wait: fields(nullPattern), Failure: null}, "is null"},
		"fields not known":    {createModel{Wait: fields(types.MapUnknown(types.StringType)), Failure: block(false, "status.phase", "^failed$")}, ""},
	} {
		_, err := tc.config.expectations(context.Background(), identity{})
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
