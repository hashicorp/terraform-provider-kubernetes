// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package authenticationv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource              = (*TokenRequestV1)(nil)
	_ resource.ResourceWithConfigure = (*TokenRequestV1)(nil)
)

// TokenRequestV1 issues a token for a service account. The API server stores no
// TokenRequest object, so there is nothing to read back, update or delete: Create is the only
// method that calls the API, as in SDKv2. For the same reason the resource has no import, no
// resource identity, and no MoveState (SDKv2 never served an unversioned alias for it).
type TokenRequestV1 struct {
	SDKv2Meta func() any
}

func NewTokenRequestV1() resource.Resource {
	return &TokenRequestV1{}
}

func (r *TokenRequestV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_token_request_v1"
}

func (r *TokenRequestV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}
