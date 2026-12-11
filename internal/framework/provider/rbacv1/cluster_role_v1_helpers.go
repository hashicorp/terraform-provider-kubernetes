// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package rbacv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	rbacv1api "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func expandClusterRoleRules(rules []ClusterRoleRuleModel) ([]rbacv1api.PolicyRule, diag.Diagnostics) {
	var allDiags diag.Diagnostics
	result := make([]rbacv1api.PolicyRule, len(rules))

	for i, rule := range rules {
		apiGroups, diags := expandStringList(rule.APIGroups)
		allDiags.Append(diags...)
		nonResourceURLs, diags := expandStringList(rule.NonResourceURLs)
		allDiags.Append(diags...)
		resourceNames, diags := expandStringList(rule.ResourceNames)
		allDiags.Append(diags...)
		resources, diags := expandStringList(rule.Resources)
		allDiags.Append(diags...)
		verbs, diags := expandStringList(rule.Verbs)
		allDiags.Append(diags...)

		result[i] = rbacv1api.PolicyRule{
			APIGroups:       apiGroups,
			NonResourceURLs: nonResourceURLs,
			ResourceNames:   resourceNames,
			Resources:       resources,
			Verbs:           verbs,
		}
	}
	return result, allDiags
}

func flattenClusterRoleRules(rules []rbacv1api.PolicyRule) ([]ClusterRoleRuleModel, diag.Diagnostics) {
	var allDiags diag.Diagnostics
	result := make([]ClusterRoleRuleModel, len(rules))

	for i, rule := range rules {
		apiGroups, diags := flattenStringList(rule.APIGroups)
		allDiags.Append(diags...)
		nonResourceURLs, diags := flattenStringList(rule.NonResourceURLs)
		allDiags.Append(diags...)
		resourceNames, diags := flattenStringList(rule.ResourceNames)
		allDiags.Append(diags...)
		resources, diags := flattenStringList(rule.Resources)
		allDiags.Append(diags...)
		verbs, diags := flattenStringList(rule.Verbs)
		allDiags.Append(diags...)

		result[i] = ClusterRoleRuleModel{
			APIGroups:       apiGroups,
			NonResourceURLs: nonResourceURLs,
			ResourceNames:   resourceNames,
			Resources:       resources,
			Verbs:           verbs,
		}
	}
	return result, allDiags
}

// expandStringList mirrors expandStringSet for the ordered rule attributes, which stay lists
// as in SDKv2. Null elements are rejected by the schema and by Terraform core, so none reach this point.
func expandStringList(list types.List) ([]string, diag.Diagnostics) {
	if list.IsNull() || list.IsUnknown() {
		return nil, nil
	}

	elements := list.Elements()
	result := make([]string, 0, len(elements))
	for _, element := range elements {
		v, ok := element.(types.String)
		if !ok {
			return nil, diag.Diagnostics{diag.NewErrorDiagnostic(
				"Unexpected List Element Type", "Expected a string element.",
			)}
		}
		if !v.IsNull() && !v.IsUnknown() {
			result = append(result, v.ValueString())
		}
	}
	return result, nil
}

func flattenStringList(slice []string) (types.List, diag.Diagnostics) {
	elements := make([]attr.Value, len(slice))
	for i, v := range slice {
		elements[i] = types.StringValue(v)
	}
	return types.ListValue(types.StringType, elements)
}

// clusterRoleRulesEqual reports whether two rule lists send the same rules to the API.
// State written by SDKv2 holds null for an omitted list attribute, where the plan holds
// the schema default []. Both are the same rule, so they must not produce a PATCH that
// changes nothing (guide §4.1, Update: one op per changed field).
func clusterRoleRulesEqual(a, b []ClusterRoleRuleModel) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !stringListsEqual(a[i].APIGroups, b[i].APIGroups) ||
			!stringListsEqual(a[i].NonResourceURLs, b[i].NonResourceURLs) ||
			!stringListsEqual(a[i].ResourceNames, b[i].ResourceNames) ||
			!stringListsEqual(a[i].Resources, b[i].Resources) ||
			!stringListsEqual(a[i].Verbs, b[i].Verbs) {
			return false
		}
	}
	return true
}

func stringListsEqual(a, b types.List) bool {
	if len(a.Elements()) == 0 && len(b.Elements()) == 0 && !a.IsUnknown() && !b.IsUnknown() {
		return true
	}
	return a.Equal(b)
}

// expandAggregationRule returns nil when the block is absent. A present but empty block
// yields an empty AggregationRule, as SDKv2's expandClusterRoleAggregationRule does.
func expandAggregationRule(ctx context.Context, in []AggregationRuleModel) (*rbacv1api.AggregationRule, diag.Diagnostics) {
	if len(in) == 0 {
		return nil, nil
	}
	var allDiags diag.Diagnostics
	out := &rbacv1api.AggregationRule{}

	for _, sel := range in[0].ClusterRoleSelectors {
		ls := metav1.LabelSelector{}

		if !sel.MatchLabels.IsNull() && !sel.MatchLabels.IsUnknown() {
			labels := map[string]string{}
			allDiags.Append(sel.MatchLabels.ElementsAs(ctx, &labels, false)...)
			if len(labels) > 0 {
				ls.MatchLabels = labels
			}
		}

		for _, expr := range sel.MatchExpressions {
			values, diags := expandStringSet(expr.Values)
			allDiags.Append(diags...)
			ls.MatchExpressions = append(ls.MatchExpressions, metav1.LabelSelectorRequirement{
				Key:      expr.Key.ValueString(),
				Operator: metav1.LabelSelectorOperator(expr.Operator.ValueString()),
				Values:   values,
			})
		}
		out.ClusterRoleSelectors = append(out.ClusterRoleSelectors, ls)
	}
	return out, allDiags
}

// flattenAggregationRule converts the API aggregation rule to the model. prior is the
// aggregation_rule from state, or nil when there is none (import). SDKv2 stores an
// unset match_labels or values as null, so an empty API value becomes null, unless the
// prior state held a known empty value at the same position: that is a configured
// `{}` or `[]`, and rewriting it to null would be a perpetual diff.
func flattenAggregationRule(in *rbacv1api.AggregationRule, prior []AggregationRuleModel) ([]AggregationRuleModel, diag.Diagnostics) {
	if in == nil {
		return []AggregationRuleModel{}, nil
	}
	var allDiags diag.Diagnostics

	var priorSelectors []ClusterRoleSelectorModel
	if len(prior) > 0 {
		priorSelectors = prior[0].ClusterRoleSelectors
	}

	selectors := make([]ClusterRoleSelectorModel, len(in.ClusterRoleSelectors))
	for i, ls := range in.ClusterRoleSelectors {
		var priorSel ClusterRoleSelectorModel
		if i < len(priorSelectors) {
			priorSel = priorSelectors[i]
		}

		matchLabels := types.MapNull(types.StringType)
		if len(ls.MatchLabels) > 0 {
			elems := make(map[string]attr.Value, len(ls.MatchLabels))
			for k, v := range ls.MatchLabels {
				elems[k] = types.StringValue(v)
			}
			m, diags := types.MapValue(types.StringType, elems)
			allDiags.Append(diags...)
			matchLabels = m
		} else if isKnownEmptyMap(priorSel.MatchLabels) {
			matchLabels = priorSel.MatchLabels
		}

		exprs := make([]MatchExpressionModel, len(ls.MatchExpressions))
		for j, req := range ls.MatchExpressions {
			var priorExpr MatchExpressionModel
			if j < len(priorSel.MatchExpressions) {
				priorExpr = priorSel.MatchExpressions[j]
			}

			values := types.SetNull(types.StringType)
			if len(req.Values) > 0 {
				v, diags := flattenStringSet(req.Values)
				allDiags.Append(diags...)
				values = v
			} else if isKnownEmptySet(priorExpr.Values) {
				values = priorExpr.Values
			}
			exprs[j] = MatchExpressionModel{
				Key:      types.StringValue(req.Key),
				Operator: types.StringValue(string(req.Operator)),
				Values:   values,
			}
		}

		selectors[i] = ClusterRoleSelectorModel{
			MatchLabels:      matchLabels,
			MatchExpressions: exprs,
		}
	}
	return []AggregationRuleModel{{ClusterRoleSelectors: selectors}}, allDiags
}

func isKnownEmptySet(s types.Set) bool {
	return !s.IsNull() && !s.IsUnknown() && len(s.Elements()) == 0
}

func isKnownEmptyMap(m types.Map) bool {
	return !m.IsNull() && !m.IsUnknown() && len(m.Elements()) == 0
}

func aggregationRulesEqual(a, b []AggregationRuleModel) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	as, bs := a[0].ClusterRoleSelectors, b[0].ClusterRoleSelectors
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if !as[i].MatchLabels.Equal(bs[i].MatchLabels) || len(as[i].MatchExpressions) != len(bs[i].MatchExpressions) {
			return false
		}
		for j := range as[i].MatchExpressions {
			x, y := as[i].MatchExpressions[j], bs[i].MatchExpressions[j]
			if !x.Key.Equal(y.Key) || !x.Operator.Equal(y.Operator) || !x.Values.Equal(y.Values) {
				return false
			}
		}
	}
	return true
}
