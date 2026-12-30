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

const secretV1DataDefaultFieldManager = "Terraform"

// SecretV1Data is kubernetes_secret_v1_data. It does not own a Secret: it manages data keys of an
// existing one through server-side apply, and releases them on destroy. It does not support import.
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
