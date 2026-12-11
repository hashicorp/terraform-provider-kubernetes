// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

var (
	_ resource.Resource                = (*VolumeAttributesClassV1)(nil)
	_ resource.ResourceWithConfigure   = (*VolumeAttributesClassV1)(nil)
	_ resource.ResourceWithIdentity    = (*VolumeAttributesClassV1)(nil)
	_ resource.ResourceWithImportState = (*VolumeAttributesClassV1)(nil)
)

const (
	volumeAttributesClassAPIVersion = "storage.k8s.io/v1"
	volumeAttributesClassKind       = "VolumeAttributesClass"
)

// VolumeAttributesClassV1 manages a cluster-scoped VolumeAttributesClass: a
// named set of CSI driver parameters that a PersistentVolumeClaim selects to
// have its volume modified.
type VolumeAttributesClassV1 struct {
	SDKv2Meta func() any
}

func NewVolumeAttributesClassV1() resource.Resource {
	return &VolumeAttributesClassV1{}
}

func (r *VolumeAttributesClassV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_volume_attributes_class_v1"
}

func (r *VolumeAttributesClassV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	meta, ok := req.ProviderData.(func() any)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("Expected func() any, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.SDKv2Meta = meta
}

// IdentitySchema starts at version 0: unlike the resources that
// common.IdentitySchema was written for, this one has no SDKv2 identity in
// existing state to match.
func (r *VolumeAttributesClassV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
	resp.IdentitySchema.Version = 0
}

func volumeAttributesClassIdentity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(volumeAttributesClassAPIVersion),
		Kind:       types.StringValue(volumeAttributesClassKind),
		Name:       types.StringValue(name),
	}
}

// ImportState accepts the name of the class, or an identity for this kind.
// Read fills in the rest.
func (r *VolumeAttributesClassV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := req.ID
	if name == "" && req.Identity != nil {
		var identity common.ResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identity.APIVersion.ValueString() != volumeAttributesClassAPIVersion || identity.Kind.ValueString() != volumeAttributesClassKind {
			resp.Diagnostics.AddError("Invalid VolumeAttributesClass import identity",
				fmt.Sprintf("Expected api_version %q and kind %q.", volumeAttributesClassAPIVersion, volumeAttributesClassKind))
			return
		}
		name = identity.Name.ValueString()
	}
	if name == "" {
		resp.Diagnostics.AddError("Invalid VolumeAttributesClass import", "Import using the name of the VolumeAttributesClass.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), name)...)
}
