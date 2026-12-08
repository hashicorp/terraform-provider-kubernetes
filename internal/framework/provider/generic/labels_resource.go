// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource              = (*Labels)(nil) // compile-time check: Labels must implement all interface methods
	_ resource.ResourceWithConfigure = (*Labels)(nil)
)

// Labels is kubernetes_labels. Like the SDKv2 implementation it declares no resource identity
// and no importer: creating it adopts labels on an existing object, which is already the
// equivalent of an import. With no deprecated alias there is nothing to move from, so it
// implements no MoveState either.
type Labels struct {
	SDKv2Meta func() any
}

func NewLabels() resource.Resource {
	return &Labels{}
}

func (r *Labels) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_labels"
}

func (r *Labels) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}
