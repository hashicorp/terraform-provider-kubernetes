// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                     = (*NodeTaint)(nil) // compile-time check: NodeTaint must implement all interface methods
	_ resource.ResourceWithConfigure        = (*NodeTaint)(nil)
	_ resource.ResourceWithConfigValidators = (*NodeTaint)(nil)
)

const (
	nodeAPIVersion = "v1"
	nodeKind       = "Node"

	defaultFieldManagerName = "Terraform"
)

// NodeTaint is kubernetes_node_taint. Like the SDKv2 implementation it declares no resource
// identity and no importer: creating it adopts the taints of an existing node, which is
// already the equivalent of an import. With no deprecated alias there is nothing to move
// from, so it implements no MoveState either.
type NodeTaint struct {
	SDKv2Meta func() any
}

func NewNodeTaint() resource.Resource {
	return &NodeTaint{}
}

func (r *NodeTaint) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_taint"
}

func (r *NodeTaint) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}

// ConfigValidators carries over the SDKv2 CustomizeDiff that rejected duplicate taint keys.
func (r *NodeTaint) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		&uniqueTaintKeysValidator{},
	}
}

type uniqueTaintKeysValidator struct{}

func (v *uniqueTaintKeysValidator) Description(_ context.Context) string {
	return "taint keys must be unique"
}

func (v *uniqueTaintKeysValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v *uniqueTaintKeysValidator) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var taintList types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("taint"), &taintList)...)
	if resp.Diagnostics.HasError() || taintList.IsNull() || taintList.IsUnknown() {
		return
	}

	var taints []NodeTaintTaintModel
	resp.Diagnostics.Append(taintList.ElementsAs(ctx, &taints, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A key not known until validation cannot be compared yet.
	seen := map[string]bool{}
	for _, t := range taints {
		if t.Key.IsUnknown() || t.Key.IsNull() {
			continue
		}
		key := t.Key.ValueString()
		if seen[key] {
			resp.Diagnostics.AddAttributeError(path.Root("taint"), "Duplicate taint key",
				fmt.Sprintf("taint: duplicate taint key %q: taint keys must be unique", key))
			return
		}
		seen[key] = true
	}
}
