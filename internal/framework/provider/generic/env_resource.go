// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource                     = (*Env)(nil)
	_ resource.ResourceWithConfigure        = (*Env)(nil)
	_ resource.ResourceWithConfigValidators = (*Env)(nil)
)

// Env is kubernetes_env. Like the SDKv2 implementation it declares no resource identity.
// It has no importer: the SDKv2 importer always failed, because Read needs the container
// name from configuration, and the documentation says import is not supported. With no
// deprecated alias there is nothing to move from, so it implements no MoveState either.
type Env struct {
	SDKv2Meta func() any
}

func NewEnv() resource.Resource {
	return &Env{}
}

func (r *Env) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_env"
}

func (r *Env) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}

// ConfigValidators carries SDKv2's ExactlyOneOf on container and init_container.
func (r *Env) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(
			path.MatchRoot("container"),
			path.MatchRoot("init_container"),
		),
	}
}
