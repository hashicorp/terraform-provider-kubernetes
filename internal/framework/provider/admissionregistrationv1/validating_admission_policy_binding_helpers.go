// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	arv1 "k8s.io/api/admissionregistration/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func expandValidatingAdmissionPolicyBindingSpec(spec ValidatingAdmissionPolicyBindingSpecModel) arv1.ValidatingAdmissionPolicyBindingSpec {
	result := arv1.ValidatingAdmissionPolicyBindingSpec{
		PolicyName: spec.PolicyName.ValueString(),
	}

	for _, action := range spec.ValidationActions {
		result.ValidationActions = append(result.ValidationActions, arv1.ValidationAction(action.ValueString()))
	}

	if spec.ParamRef != nil {
		result.ParamRef = &arv1.ParamRef{
			Name:      spec.ParamRef.Name.ValueString(),
			Namespace: spec.ParamRef.Namespace.ValueString(),
		}
		if !spec.ParamRef.ParameterNotFoundAction.IsNull() && !spec.ParamRef.ParameterNotFoundAction.IsUnknown() {
			action := arv1.ParameterNotFoundActionType(spec.ParamRef.ParameterNotFoundAction.ValueString())
			result.ParamRef.ParameterNotFoundAction = &action
		}
		if spec.ParamRef.Selector != nil {
			result.ParamRef.Selector = expandLabelSelector(*spec.ParamRef.Selector)
		}
	}

	if spec.MatchResources != nil {
		result.MatchResources = expandMatchResources(*spec.MatchResources)
	}

	return result
}

func expandMatchResources(mr MatchResourcesModel) *arv1.MatchResources {
	result := &arv1.MatchResources{}

	for _, rule := range mr.ResourceRules {
		result.ResourceRules = append(result.ResourceRules, expandNamedRuleWithOperations(rule))
	}
	for _, rule := range mr.ExcludeResourceRules {
		result.ExcludeResourceRules = append(result.ExcludeResourceRules, expandNamedRuleWithOperations(rule))
	}

	if !mr.MatchPolicy.IsNull() && !mr.MatchPolicy.IsUnknown() {
		mp := arv1.MatchPolicyType(mr.MatchPolicy.ValueString())
		result.MatchPolicy = &mp
	}
	if mr.NamespaceSelector != nil {
		result.NamespaceSelector = expandLabelSelector(*mr.NamespaceSelector)
	}
	if mr.ObjectSelector != nil {
		result.ObjectSelector = expandLabelSelector(*mr.ObjectSelector)
	}

	return result
}

// refreshValidatingAdmissionPolicyBindingSpec keeps the spec in state while the
// live object still matches it, so the values the API server defaults and
// null versus empty collections are not reported as drift.
func refreshValidatingAdmissionPolicyBindingSpec(state ValidatingAdmissionPolicyBindingSpecModel, live arv1.ValidatingAdmissionPolicyBindingSpec) ValidatingAdmissionPolicyBindingSpecModel {
	live = withoutServerDefaults(live)
	if apiequality.Semantic.DeepEqual(withoutServerDefaults(expandValidatingAdmissionPolicyBindingSpec(state)), live) {
		return state
	}
	return flattenValidatingAdmissionPolicyBindingSpec(live)
}

// withoutServerDefaults returns a copy of spec without the matchResources
// values the API server fills in, and with validationActions, which the API
// treats as a set, in sorted order.
func withoutServerDefaults(spec arv1.ValidatingAdmissionPolicyBindingSpec) arv1.ValidatingAdmissionPolicyBindingSpec {
	spec = *spec.DeepCopy()
	slices.Sort(spec.ValidationActions)

	mr := spec.MatchResources
	if mr == nil {
		return spec
	}
	if mr.MatchPolicy != nil && *mr.MatchPolicy == arv1.Equivalent {
		mr.MatchPolicy = nil
	}
	if isEmptyLabelSelector(mr.NamespaceSelector) {
		mr.NamespaceSelector = nil
	}
	if isEmptyLabelSelector(mr.ObjectSelector) {
		mr.ObjectSelector = nil
	}
	for _, rules := range [][]arv1.NamedRuleWithOperations{mr.ResourceRules, mr.ExcludeResourceRules} {
		for i := range rules {
			if rules[i].Scope != nil && *rules[i].Scope == arv1.AllScopes {
				rules[i].Scope = nil
			}
		}
	}
	return spec
}

func isEmptyLabelSelector(ls *metav1.LabelSelector) bool {
	return ls != nil && len(ls.MatchLabels) == 0 && len(ls.MatchExpressions) == 0
}

func flattenValidatingAdmissionPolicyBindingSpec(spec arv1.ValidatingAdmissionPolicyBindingSpec) ValidatingAdmissionPolicyBindingSpecModel {
	result := ValidatingAdmissionPolicyBindingSpecModel{
		PolicyName: types.StringValue(spec.PolicyName),
	}

	for _, action := range spec.ValidationActions {
		result.ValidationActions = append(result.ValidationActions, types.StringValue(string(action)))
	}

	if spec.ParamRef != nil {
		result.ParamRef = &ParamRefModel{}
		if spec.ParamRef.Name != "" {
			result.ParamRef.Name = types.StringValue(spec.ParamRef.Name)
		}
		if spec.ParamRef.Namespace != "" {
			result.ParamRef.Namespace = types.StringValue(spec.ParamRef.Namespace)
		}
		if spec.ParamRef.ParameterNotFoundAction != nil {
			result.ParamRef.ParameterNotFoundAction = types.StringValue(string(*spec.ParamRef.ParameterNotFoundAction))
		}
		if spec.ParamRef.Selector != nil {
			selector := flattenLabelSelector(spec.ParamRef.Selector)
			result.ParamRef.Selector = &selector
		}
	}

	if spec.MatchResources != nil {
		result.MatchResources = flattenMatchResources(spec.MatchResources)
	}

	return result
}

func flattenMatchResources(mr *arv1.MatchResources) *MatchResourcesModel {
	result := &MatchResourcesModel{}

	for _, rule := range mr.ResourceRules {
		result.ResourceRules = append(result.ResourceRules, flattenNamedRuleWithOperations(rule))
	}
	for _, rule := range mr.ExcludeResourceRules {
		result.ExcludeResourceRules = append(result.ExcludeResourceRules, flattenNamedRuleWithOperations(rule))
	}

	if mr.MatchPolicy != nil {
		result.MatchPolicy = types.StringValue(string(*mr.MatchPolicy))
	}
	if mr.NamespaceSelector != nil {
		selector := flattenLabelSelector(mr.NamespaceSelector)
		result.NamespaceSelector = &selector
	}
	if mr.ObjectSelector != nil {
		selector := flattenLabelSelector(mr.ObjectSelector)
		result.ObjectSelector = &selector
	}

	return result
}

// managedMetadata returns the live labels or annotations Terraform manages:
// internal keys and the provider's ignore patterns are dropped unless declared.
func managedMetadata(live map[string]string, declared map[string]types.String, ignore []string) map[string]string {
	keep := make(map[string]interface{}, len(declared))
	for k := range declared {
		keep[k] = nil
	}
	managed := maps.Clone(live)
	kubernetes.RemoveInternalKeys(managed, keep)
	kubernetes.RemoveKeys(managed, keep, ignore)
	return managed
}

// withUnmanagedMetadata returns the planned map plus the live keys Terraform
// does not manage, so an update does not remove them. A key in prior state is
// managed, so removing it from the configuration removes it from the object.
func withUnmanagedMetadata(live map[string]string, planned, prior map[string]types.String, ignore []string) map[string]string {
	result := expandStringMap(planned)
	declared := maps.Clone(prior)
	if declared == nil {
		declared = map[string]types.String{}
	}
	maps.Copy(declared, planned)
	managed := managedMetadata(live, declared, ignore)
	for k, v := range live {
		if _, ok := managed[k]; !ok {
			if result == nil {
				result = map[string]string{}
			}
			result[k] = v
		}
	}
	return result
}
