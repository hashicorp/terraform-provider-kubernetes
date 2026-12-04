// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource                    = (*DefaultServiceAccountV1)(nil)
	_ resource.ResourceWithConfigure       = (*DefaultServiceAccountV1)(nil)
	_ resource.ResourceWithIdentity        = (*DefaultServiceAccountV1)(nil)
	_ resource.ResourceWithImportState     = (*DefaultServiceAccountV1)(nil)
	_ resource.ResourceWithMoveState       = (*DefaultServiceAccountV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*DefaultServiceAccountV1)(nil)
)

// DefaultServiceAccountV1 adopts the namespace's existing "default" ServiceAccount.
// As in SDKv2, it is the ServiceAccount resource with its own metadata block and
// an adopting Create; every method other than Metadata comes from ServiceAccountV1.
type DefaultServiceAccountV1 struct {
	ServiceAccountV1
}

func NewDefaultServiceAccountV1() resource.Resource {
	return &DefaultServiceAccountV1{ServiceAccountV1{defaultAccount: true}}
}

func (r *DefaultServiceAccountV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_default_service_account_v1"
}
