// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package rbacv1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	rbacv1api "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// applySubjectComputedFields fills the subject values the plan left unknown,
// api_group and namespace, from the API response. Extra API subjects are
// ignored: the applied block count must match the plan, so they surface as
// drift on the next Read.
func applySubjectComputedFields(plan *[]SubjectModel, apiSubjects []rbacv1api.Subject) {
	for i := range *plan {
		if i >= len(apiSubjects) {
			break
		}
		s := &(*plan)[i]
		api := apiSubjects[i]

		if s.APIGroup.IsUnknown() {
			s.APIGroup = types.StringValue(api.APIGroup)
		}
		if s.Namespace.IsUnknown() {
			s.Namespace = types.StringValue(api.Namespace)
		}
	}
}

// subjectsChanged mirrors SDKv2 d.HasChange("subject"). An unknown planned value comes from an unconfigured computed
// field and keeps the state value, so it does not count as a change.
func subjectsChanged(state, plan []SubjectModel) bool {
	if len(state) != len(plan) {
		return true
	}
	for i := range plan {
		if !subjectFieldUnchanged(state[i].APIGroup, plan[i].APIGroup) ||
			!subjectFieldUnchanged(state[i].Kind, plan[i].Kind) ||
			!subjectFieldUnchanged(state[i].Name, plan[i].Name) ||
			!subjectFieldUnchanged(state[i].Namespace, plan[i].Namespace) {
			return true
		}
	}
	return false
}

func roleBindingIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			APIVersion: types.StringValue(rbacAPIVersion),
			Kind:       types.StringValue(roleBindingKind),
			Name:       types.StringValue(name),
		},
		Namespace: types.StringValue(namespace),
	}
}

// Seed only empty managed maps from the API, so adding the first managed key
// does not replace a map containing keys owned by another controller.
func roleBindingMetadataPatchOps(state, plan common.MetadataModel, current metav1.ObjectMeta) kubernetes.PatchOperations {
	ops := make(kubernetes.PatchOperations, 0)
	for _, field := range []struct {
		name        string
		state, plan types.Map
		current     map[string]string
	}{
		{"annotations", state.Annotations, plan.Annotations, current.Annotations},
		{"labels", state.Labels, plan.Labels, current.Labels},
	} {
		oldValues := common.ExpandMapForPatch(field.state)
		newValues := common.ExpandMapForPatch(field.plan)
		if len(oldValues) == 0 && len(newValues) == 0 {
			continue
		}
		if len(oldValues) == 0 {
			for key, value := range field.current {
				oldValues[key] = value
				if _, configured := newValues[key]; !configured {
					newValues[key] = value
				}
			}
		}
		ops = append(ops, kubernetes.DiffStringMap("/metadata/"+field.name, oldValues, newValues)...)
	}
	return ops
}

func subjectFieldUnchanged(state, plan types.String) bool {
	return plan.IsUnknown() || plan.Equal(state)
}
