// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// Opaque driver parameters are arbitrary JSON, held as a string because a
// dynamic attribute cannot be nested in a list. Kubernetes stores the bytes it
// is sent. A configured document that holds the same value as the stored one
// plans no change, and state keeps its spelling.

// canonicalJSON returns the document as the API server encodes it: without
// insignificant whitespace and with <, > and & escaped. Key order and number
// spelling stay. The API server applies a patch to that encoding and compares
// the result with the stored bytes to enforce an immutable spec, so a claim
// stored in any other form rejects every later patch, even of its labels.
func canonicalJSON(document string) []byte {
	canonical, err := json.Marshal(json.RawMessage(document))
	if err != nil {
		return []byte(document)
	}
	return canonical
}

// sameJSON reports whether two documents hold the same value. Key order,
// whitespace and escapes do not matter. Numbers compare as written: the API
// server stores them so, and a driver may read 4 and 4.0 differently.
func sameJSON(a, b string) bool {
	left, leftErr := decodeJSON(a)
	right, rightErr := decodeJSON(b)
	return leftErr == nil && rightErr == nil && sameJSONValue(left, right)
}

func decodeJSON(document string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(document))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

func sameJSONValue(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for key, value := range a {
			if other, ok := b[key]; !ok || !sameJSONValue(value, other) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !sameJSONValue(a[i], b[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// jsonObjectValidator requires a JSON object, the only form the API accepts.
type jsonObjectValidator struct{}

func (jsonObjectValidator) Description(context.Context) string { return "must be a JSON object" }
func (v jsonObjectValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (jsonObjectValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	decoder := json.NewDecoder(strings.NewReader(req.ConfigValue.ValueString()))
	decoder.UseNumber()
	var object map[string]any
	err := decoder.Decode(&object)
	if _, end := decoder.Token(); err == nil && end != io.EOF {
		err = errors.New("unexpected data after the object")
	}
	if err != nil || object == nil {
		detail := "The value must be a JSON object, such as the result of jsonencode({ ... })."
		if err != nil {
			detail += " " + err.Error()
		}
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid driver parameters", detail)
	}
}

// jsonKeepsState plans the state's document when the configured one holds the
// same value, as common.QuantityMapKeepsState does for quantities.
type jsonKeepsState struct{}

func (jsonKeepsState) Description(context.Context) string {
	return "Key order, whitespace and escapes in the JSON document are not a change."
}
func (m jsonKeepsState) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (jsonKeepsState) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.PlanValue.IsNull() || req.PlanValue.IsUnknown() || req.StateValue.IsNull() || req.StateValue.IsUnknown() {
		return
	}
	if sameJSON(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}
