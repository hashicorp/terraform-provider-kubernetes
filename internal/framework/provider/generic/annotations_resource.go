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
	_ resource.Resource                     = (*Annotations)(nil) // compile-time check: Annotations must implement all interface methods
	_ resource.ResourceWithConfigure        = (*Annotations)(nil)
	_ resource.ResourceWithConfigValidators = (*Annotations)(nil)
)

// defaultFieldManagerName matches the SDKv2 provider's default field manager, so objects
// annotated before the migration keep the same owner.
const defaultFieldManagerName = "Terraform"

// Annotations is kubernetes_annotations. Like the SDKv2 implementation it declares no
// resource identity and no importer: creating it adopts annotations on an existing object,
// which is already the equivalent of an import. With no deprecated alias there is nothing to
// move from, so it implements no MoveState either.
type Annotations struct {
	SDKv2Meta func() any
}

func NewAnnotations() resource.Resource {
	return &Annotations{}
}

func (r *Annotations) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_annotations"
}

func (r *Annotations) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}

// ConfigValidators carries SDKv2's AtLeastOneOf on annotations and template_annotations.
// An empty map counts as set, as it did in SDKv2.
func (r *Annotations) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.AtLeastOneOf(
			path.MatchRoot("annotations"),
			path.MatchRoot("template_annotations"),
		),
	}
}
