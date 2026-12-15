// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package policyv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const (
	podDisruptionBudgetKind       = "PodDisruptionBudget"
	podDisruptionBudgetAPIVersion = "policy/v1"
)

var (
	_ resource.ResourceWithIdentity        = (*PodDisruptionBudgetV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*PodDisruptionBudgetV1)(nil)
)

func (r *PodDisruptionBudgetV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}

// UpgradeIdentity accepts the empty version 0 identity that Terraform records
// for resources written before the resource had an identity.
func (r *PodDisruptionBudgetV1) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeNamespacedIdentity(podDisruptionBudgetKind, podDisruptionBudgetAPIVersion)
}

func podDisruptionBudgetIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			APIVersion: types.StringValue(podDisruptionBudgetAPIVersion),
			Kind:       types.StringValue(podDisruptionBudgetKind),
			Name:       types.StringValue(name),
		},
		Namespace: types.StringValue(namespace),
	}
}

// podDisruptionBudgetImportID returns the import ID, built from the resource
// identity when the import gives one; an omitted namespace means default.
func podDisruptionBudgetImportID(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) string {
	if req.Identity == nil || req.Identity.Raw.IsNull() {
		return req.ID
	}
	var identity common.NamespacedResourceIdentity
	resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
	if resp.Diagnostics.HasError() {
		return ""
	}
	if identity.Kind.ValueString() != podDisruptionBudgetKind || identity.APIVersion.ValueString() != podDisruptionBudgetAPIVersion ||
		identity.Name.IsUnknown() || identity.Name.ValueString() == "" || identity.Namespace.IsUnknown() {
		resp.Diagnostics.AddError("Invalid import identity", "Import requires api_version = \"policy/v1\", kind = \"PodDisruptionBudget\" and a known, nonempty name.")
		return ""
	}
	namespace := identity.Namespace.ValueString()
	if namespace == "" {
		namespace = "default"
	}
	return namespace + "/" + identity.Name.ValueString()
}
