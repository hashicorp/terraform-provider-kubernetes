// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	arv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRefreshValidatingAdmissionPolicyBindingSpec(t *testing.T) {
	equivalent, allScopes, deny := arv1.Equivalent, arv1.AllScopes, arv1.DenyAction
	// What the API server stores for a binding that sets one resource rule and
	// leaves every defaulted field out.
	live := arv1.ValidatingAdmissionPolicyBindingSpec{
		PolicyName:        "policy",
		ValidationActions: []arv1.ValidationAction{arv1.Warn, arv1.Audit},
		ParamRef:          &arv1.ParamRef{Selector: &metav1.LabelSelector{}, ParameterNotFoundAction: &deny},
		MatchResources: &arv1.MatchResources{
			MatchPolicy:       &equivalent,
			NamespaceSelector: &metav1.LabelSelector{},
			ObjectSelector:    &metav1.LabelSelector{},
			ResourceRules: []arv1.NamedRuleWithOperations{{RuleWithOperations: arv1.RuleWithOperations{
				Operations: []arv1.OperationType{arv1.Create},
				Rule:       arv1.Rule{APIGroups: []string{"apps"}, APIVersions: []string{"v1"}, Resources: []string{"deployments"}, Scope: &allScopes},
			}}},
		},
	}
	state := func(actions []string, rule RuleWithOperationsModel, matchResources MatchResourcesModel) ValidatingAdmissionPolicyBindingSpecModel {
		rule.APIGroups = []types.String{types.StringValue("apps")}
		rule.APIVersions = []types.String{types.StringValue("v1")}
		rule.Operations = []types.String{types.StringValue("CREATE")}
		rule.Resources = []types.String{types.StringValue("deployments")}
		matchResources.ResourceRules = []RuleWithOperationsModel{rule}
		spec := ValidatingAdmissionPolicyBindingSpecModel{
			PolicyName:     types.StringValue("policy"),
			MatchResources: &matchResources,
			ParamRef: &ParamRefModel{
				ParameterNotFoundAction: types.StringValue("Deny"),
				Selector:                &LabelSelectorModel{MatchLabels: types.MapNull(types.StringType)},
			},
		}
		for _, action := range actions {
			spec.ValidationActions = append(spec.ValidationActions, types.StringValue(action))
		}
		return spec
	}
	emptySelector := &LabelSelectorModel{MatchLabels: types.MapNull(types.StringType)}

	cases := map[string]struct {
		state  ValidatingAdmissionPolicyBindingSpecModel
		inSync bool
	}{
		"defaults omitted": {
			state:  state([]string{"Audit", "Warn"}, RuleWithOperationsModel{}, MatchResourcesModel{}),
			inSync: true,
		},
		"defaults configured": {
			state: state([]string{"Audit", "Warn"}, RuleWithOperationsModel{Scope: types.StringValue("*"), ResourceNames: []types.String{}},
				MatchResourcesModel{MatchPolicy: types.StringValue("Equivalent"), NamespaceSelector: emptySelector, ObjectSelector: emptySelector}),
			inSync: true,
		},
		"validation actions changed": {
			state: state([]string{"Deny"}, RuleWithOperationsModel{}, MatchResourcesModel{}),
		},
		"match policy changed": {
			state: state([]string{"Audit", "Warn"}, RuleWithOperationsModel{}, MatchResourcesModel{MatchPolicy: types.StringValue("Exact")}),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := refreshValidatingAdmissionPolicyBindingSpec(tc.state, live)
			if tc.inSync {
				if !reflect.DeepEqual(got, tc.state) {
					t.Fatalf("state changed although the live object matches it:\n got: %+v\nwant: %+v", got, tc.state)
				}
				return
			}
			// A refreshed spec describes the live object without its defaults.
			want := state([]string{"Audit", "Warn"}, RuleWithOperationsModel{}, MatchResourcesModel{})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("unexpected refreshed spec:\n got: %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestWithUnmanagedMetadata(t *testing.T) {
	ignore := []string{`^argocd\.argoproj\.io/`}
	keys := func(names ...string) map[string]types.String {
		m := map[string]types.String{}
		for _, name := range names {
			m[name] = types.StringValue("v")
		}
		return m
	}
	live := map[string]string{"app": "v", "argocd.argoproj.io/instance": "v", "kubernetes.io/managed": "v", "other": "v"}
	for name, tc := range map[string]struct {
		planned, prior map[string]types.String
		want           []string
	}{
		"keeps ignored and internal keys":              {keys("app"), keys("app", "other"), []string{"app", "argocd.argoproj.io/instance", "kubernetes.io/managed"}},
		"removes a managed ignored key from config":    {keys("app"), keys("app", "argocd.argoproj.io/instance"), []string{"app", "kubernetes.io/managed"}},
		"removes an unignored key missing from config": {keys("app"), keys("app"), []string{"app", "argocd.argoproj.io/instance", "kubernetes.io/managed"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := withUnmanagedMetadata(live, tc.planned, tc.prior, ignore)
			want := map[string]string{}
			for _, key := range tc.want {
				want[key] = "v"
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
