// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource              = (*ConfigMapV1Data)(nil)
	_ resource.ResourceWithConfigure = (*ConfigMapV1Data)(nil)
)

const configMapV1DataDefaultFieldManager = "Terraform"

type ConfigMapV1Data struct {
	SDKv2Meta func() any
}

func NewConfigMapV1Data() resource.Resource {
	return &ConfigMapV1Data{}
}

func (r *ConfigMapV1Data) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config_map_v1_data"
}

func (r *ConfigMapV1Data) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}
