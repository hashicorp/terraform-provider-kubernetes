// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type ValidatingAdmissionPolicyBindingModel struct {
	Timeouts timeouts.Value                            `tfsdk:"timeouts"`
	ID       types.String                              `tfsdk:"id"`
	Metadata ClusterScopedMetadataModel                `tfsdk:"metadata"`
	Spec     ValidatingAdmissionPolicyBindingSpecModel `tfsdk:"spec"`
}

// ClusterScopedMetadataModel is MetadataModel without the namespace a
// cluster-scoped object does not have.
type ClusterScopedMetadataModel struct {
	Annotations     map[string]types.String `tfsdk:"annotations"`
	GenerateName    types.String            `tfsdk:"generate_name"`
	Generation      types.Int64             `tfsdk:"generation"`
	Labels          map[string]types.String `tfsdk:"labels"`
	Name            types.String            `tfsdk:"name"`
	ResourceVersion types.String            `tfsdk:"resource_version"`
	UID             types.String            `tfsdk:"uid"`
}

type ValidatingAdmissionPolicyBindingSpecModel struct {
	MatchResources    *MatchResourcesModel `tfsdk:"match_resources"`
	ParamRef          *ParamRefModel       `tfsdk:"param_ref"`
	PolicyName        types.String         `tfsdk:"policy_name"`
	ValidationActions []types.String       `tfsdk:"validation_actions"`
}

// MatchResourcesModel follows the Kubernetes MatchResources type: object_selector
// is the label selector itself, not the wrapper MatchConstraintsModel uses.
type MatchResourcesModel struct {
	ExcludeResourceRules []RuleWithOperationsModel `tfsdk:"exclude_resource_rules"`
	MatchPolicy          types.String              `tfsdk:"match_policy"`
	NamespaceSelector    *LabelSelectorModel       `tfsdk:"namespace_selector"`
	ObjectSelector       *LabelSelectorModel       `tfsdk:"object_selector"`
	ResourceRules        []RuleWithOperationsModel `tfsdk:"resource_rules"`
}

type ParamRefModel struct {
	Name                    types.String        `tfsdk:"name"`
	Namespace               types.String        `tfsdk:"namespace"`
	ParameterNotFoundAction types.String        `tfsdk:"parameter_not_found_action"`
	Selector                *LabelSelectorModel `tfsdk:"selector"`
}
