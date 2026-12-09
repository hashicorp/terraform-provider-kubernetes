// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource              = (*SecretV1Data)(nil)
	_ resource.ResourceWithConfigure = (*SecretV1Data)(nil)
)

// secretV1DataDefaultFieldManager is the SDKv2 defaultFieldManagerName
// (kubernetes/provider.go), which is unexported there.
const secretV1DataDefaultFieldManager = "Terraform"

// SecretV1Data is kubernetes_secret_v1_data. It does not own a Secret: it server-side applies
// the configured data keys into an existing Secret under its field manager, and on destroy
// applies an empty data map, which releases those keys and leaves the Secret in place.
//
// SDKv2 declares no importer and no resource identity for this type, so neither does this
// resource.
type SecretV1Data struct {
	SDKv2Meta func() any
}

func NewSecretV1Data() resource.Resource {
	return &SecretV1Data{}
}

// Metadata implements [resource.Resource].
func (r *SecretV1Data) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_v1_data"
}

// Configure implements [resource.ResourceWithConfigure].
func (r *SecretV1Data) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}
