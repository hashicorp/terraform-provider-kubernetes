// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package manifestv2

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/fluxcd/cli-utils/pkg/kstatus/status"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common/await"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/jsonpath"
)

type waitModel struct {
	Rollout    types.Bool       `tfsdk:"rollout"`
	Ready      types.Bool       `tfsdk:"ready"`
	Fields     types.Map        `tfsdk:"fields"`
	Conditions []conditionModel `tfsdk:"condition"`
}

type conditionModel struct {
	Type   types.String `tfsdk:"type"`
	Status types.String `tfsdk:"status"`
}

// expectations reads the wait argument. id may be incomplete while the
// manifest is not known.
func expectations(ctx context.Context, config types.Object, id identity) ([]await.Expectation, error) {
	if config.IsNull() || config.IsUnknown() {
		return nil, nil
	}
	var w waitModel
	if diags := config.As(ctx, &w, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true}); diags.HasError() {
		return nil, fmt.Errorf("%s", diags[0].Detail())
	}
	return w.expectations(id)
}

// expectations returns what the object must show for each condition of the
// wait block.
func (w waitModel) expectations(id identity) ([]await.Expectation, error) {
	var expected []await.Expectation
	if w.Rollout.ValueBool() {
		rollout, err := await.Rollout(schema.GroupKind{Group: id.group(), Kind: id.Kind})
		if err != nil && id.Kind != "" {
			return nil, err
		}
		expected = append(expected, rollout)
	}
	if w.Ready.ValueBool() {
		// The readiness rules of kstatus: per kind for built-in kinds, from
		// the status conditions for any other.
		var first time.Time
		expected = append(expected, await.Expectation{Description: "the object to be ready", Met: func(obj *unstructured.Unstructured) (bool, string, error) {
			if first.IsZero() {
				first = time.Now()
			}
			result, err := status.Compute(obj)
			switch {
			case err != nil:
				return false, "", nil
			case result.Status == status.FailedStatus:
				return false, result.Message, fmt.Errorf("the object failed: %s", result.Message)
			case result.Status != status.CurrentStatus, running(obj):
				return false, result.Message, nil
			case status.GetLegacyConditionsFn(obj) != nil, currentStatus(obj, time.Since(first)):
				return true, result.Message, nil
			}
			if ready := await.FindCondition(obj, "Ready"); ready != nil {
				return false, await.ConditionText("Ready", ready), nil
			}
			return false, fmt.Sprintf("the status does not describe generation %d yet", obj.GetGeneration()), nil
		}})
	}
	for _, condition := range w.Conditions {
		kind, status := condition.Type.ValueString(), condition.Status.ValueString()
		if status == "" {
			status = string(metav1.ConditionTrue)
		}
		expected = append(expected, await.Expectation{Description: fmt.Sprintf("condition %s to be %s", kind, status), Met: func(obj *unstructured.Unstructured) (bool, string, error) {
			c := await.FindCondition(obj, kind)
			return c != nil && fmt.Sprint(c["status"]) == status, await.ConditionText(kind, c), nil
		}})
	}
	for _, field := range sortedKeys(w.Fields) {
		value := w.Fields.Elements()[field].(types.String)
		if value.IsNull() {
			// Leaving the field out would end the wait without it.
			return nil, fmt.Errorf("the pattern for field %q is null", field)
		}
		pattern := value.ValueString()
		// kubernetes_manifest writes a map key in a path as ["key"]. JSONPath
		// takes it as a field name with its dots escaped.
		expression := mapKeys.ReplaceAllStringFunc(field, func(key string) string {
			return "." + strings.ReplaceAll(key[2:len(key)-2], ".", `\.`)
		})
		if !strings.HasPrefix(expression, "{") {
			expression = "{." + strings.TrimPrefix(expression, ".") + "}"
		}
		path := jsonpath.New(field).AllowMissingKeys(true)
		if err := path.Parse(expression); err != nil {
			return nil, fmt.Errorf("field path %q: %w", field, err)
		}
		var matcher *regexp.Regexp
		if pattern != "*" {
			var err error
			if matcher, err = regexp.Compile(pattern); err != nil {
				return nil, fmt.Errorf("pattern for field %q: %w", field, err)
			}
		}
		expected = append(expected, await.Expectation{Description: fmt.Sprintf("field %s to match %q", field, pattern), Met: func(obj *unstructured.Unstructured) (bool, string, error) {
			results, err := path.FindResults(obj.Object)
			if err != nil || len(results) == 0 || len(results[0]) == 0 || results[0][0].Interface() == nil {
				return false, field + " is not set", nil
			}
			text := fmt.Sprint(results[0][0].Interface())
			seen := fmt.Sprintf("%s is %q", field, text)
			if isSecret(obj) {
				seen = field + " does not match"
			}
			if matcher == nil {
				return text != "", seen, nil
			}
			return matcher.MatchString(text), seen, nil
		}})
	}
	return expected, nil
}

// running reports a Job that has not completed. kstatus counts a Job as
// current from the moment it starts.
func running(obj *unstructured.Unstructured) bool {
	if obj.GroupVersionKind().GroupKind() != (schema.GroupKind{Group: "batch", Kind: "Job"}) {
		return false
	}
	complete := await.FindCondition(obj, "Complete")
	return complete == nil || complete["status"] != string(metav1.ConditionTrue)
}

var mapKeys = regexp.MustCompile(`\["([^"]*)"\]`)

// settle is how long a status that does not tell which generation it describes
// is given to change, so that the controller can act on the apply first.
const settle = 10 * time.Second

// currentStatus adds to kstatus for kinds without rules of their own, which it
// reads as ready without a status: a Ready condition must be True, no
// condition may describe an older generation, and a status that names no
// generation counts only after the controller had time to act.
func currentStatus(obj *unstructured.Unstructured, waited time.Duration) bool {
	_, generational, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		if observed, found, _ := unstructured.NestedInt64(condition, "observedGeneration"); found {
			if observed < obj.GetGeneration() {
				return false
			}
			generational = true
		}
		if condition["type"] == "Ready" && condition["status"] != string(metav1.ConditionTrue) {
			return false
		}
	}
	return generational || waited >= settle
}

func sortedKeys(m types.Map) []string {
	keys := make([]string, 0, len(m.Elements()))
	for key, value := range m.Elements() {
		if !value.IsUnknown() {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}
