// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

const (
	persistentVolumeKind      = "PersistentVolume"
	persistentVolumeClaimKind = "PersistentVolumeClaim"
)

func persistentVolumeIdentity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue("v1"),
		Kind:       types.StringValue(persistentVolumeKind),
		Name:       types.StringValue(name),
	}
}

func persistentVolumeClaimIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			APIVersion: types.StringValue("v1"),
			Kind:       types.StringValue(persistentVolumeClaimKind),
			Name:       types.StringValue(name),
		},
		Namespace: types.StringValue(namespace),
	}
}

// importIDFromIdentity returns the import ID, built from the resource identity
// when the import gives one: name, or namespace/name for a namespaced kind,
// with an omitted namespace meaning default.
func importIDFromIdentity(ctx context.Context, req resource.ImportStateRequest, kind string, namespaced bool) (string, diag.Diagnostics) {
	var diags diag.Diagnostics
	if req.Identity == nil || req.Identity.Raw.IsNull() {
		return req.ID, diags
	}
	var identity common.NamespacedResourceIdentity
	if namespaced {
		diags.Append(req.Identity.Get(ctx, &identity)...)
	} else {
		diags.Append(req.Identity.Get(ctx, &identity.ResourceIdentity)...)
	}
	if diags.HasError() {
		return "", diags
	}
	if identity.Kind.ValueString() != kind || identity.APIVersion.ValueString() != "v1" ||
		identity.Name.IsUnknown() || identity.Name.ValueString() == "" || identity.Namespace.IsUnknown() {
		diags.AddError("Invalid import identity", fmt.Sprintf("Import requires api_version = \"v1\", kind = %q and a known, nonempty name.", kind))
		return "", diags
	}
	if !namespaced {
		return identity.Name.ValueString(), diags
	}
	namespace := identity.Namespace.ValueString()
	if namespace == "" {
		namespace = "default"
	}
	return namespace + "/" + identity.Name.ValueString(), diags
}

// setMissingIdentity records the identity before Read removes a missing object:
// Terraform before 1.12 sends none on refresh, upgraded pre-identity state has
// only null fields, and the framework requires one.
func setMissingIdentity(ctx context.Context, identity *tfsdk.ResourceIdentity, value any) diag.Diagnostics {
	if identity == nil || !identity.Raw.IsFullyNull() {
		return nil
	}
	return identity.Set(ctx, value)
}

var (
	_ resource.ResourceWithUpgradeIdentity = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*PersistentVolumeClaimV1)(nil)
)

// UpgradeIdentity accepts the empty version 0 identity that Terraform records
// for resources written before the resource had an identity.
func (r *PersistentVolumeV1) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeIdentity(persistentVolumeKind, "v1")
}

func (r *PersistentVolumeClaimV1) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeNamespacedIdentity(persistentVolumeClaimKind, "v1")
}
