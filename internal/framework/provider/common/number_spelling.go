// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Kubernetes stores numbers, so a string argument configured as "01" reads
// back as "1". These keep the configured or prior spelling when it denotes the
// value Kubernetes holds, and otherwise return the value read from Kubernetes.

// KeepIntSpelling keeps prior when both are base-10 integers of equal value.
func KeepIntSpelling(prior, current types.String) types.String {
	return keepSpelling(prior, current, func(a, b string) bool {
		x, err := strconv.ParseInt(a, 10, 64)
		y, err2 := strconv.ParseInt(b, 10, 64)
		return err == nil && err2 == nil && x == y
	})
}

// KeepOctalSpelling keeps prior when both are octal numerals of equal value,
// such as a file mode "00644" that Kubernetes reads back as "0644".
func KeepOctalSpelling(prior, current types.String) types.String {
	return keepSpelling(prior, current, func(a, b string) bool {
		x, err := strconv.ParseInt(a, 8, 64)
		y, err2 := strconv.ParseInt(b, 8, 64)
		return err == nil && err2 == nil && x == y
	})
}

// KeepIntOrStringSpelling keeps prior when both parse to the same IntOrString.
func KeepIntOrStringSpelling(prior, current types.String) types.String {
	return keepSpelling(prior, current, func(a, b string) bool {
		return intstr.Parse(a) == intstr.Parse(b)
	})
}

func keepSpelling(prior, current types.String, same func(a, b string) bool) types.String {
	if prior.IsNull() || prior.IsUnknown() || current.IsNull() || current.IsUnknown() {
		return current
	}
	if same(prior.ValueString(), current.ValueString()) {
		return prior
	}
	return current
}

// QuantityStringsEqual reports whether two strings are the same Kubernetes
// quantity, such as "1024Mi" and "1Gi".
func QuantityStringsEqual(a, b string) bool {
	if a == b {
		return true
	}
	left, err := k8sresource.ParseQuantity(a)
	if err != nil {
		return false
	}
	right, err := k8sresource.ParseQuantity(b)
	return err == nil && left.Cmp(right) == 0
}

// QuantityMapsEqual reports whether two known maps hold the same quantities
// under the same keys.
func QuantityMapsEqual(a, b types.Map) bool {
	left, right := a.Elements(), b.Elements()
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		other, ok := right[key]
		if !ok || !quantitiesEqual(value, other) {
			return false
		}
	}
	return true
}

// QuantityMapKeepsState plans the state's map when the configured quantities
// equal it, so that "1024Mi" configured and "1Gi" stored plan no change.
type QuantityMapKeepsState struct{}

func (QuantityMapKeepsState) Description(context.Context) string {
	return "Keeps the stored spelling of equal Kubernetes quantities."
}
func (m QuantityMapKeepsState) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (QuantityMapKeepsState) PlanModifyMap(_ context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.PlanValue.IsNull() || req.PlanValue.IsUnknown() || req.StateValue.IsNull() || req.StateValue.IsUnknown() {
		return
	}
	// Core accepts the whole prior map, not a mixture of prior and configured entries.
	if QuantityMapsEqual(req.PlanValue, req.StateValue) {
		resp.PlanValue = req.StateValue
	}
}
