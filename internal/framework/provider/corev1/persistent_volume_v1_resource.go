// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

var (
	_ resource.Resource                   = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithConfigure      = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithIdentity       = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithImportState    = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithModifyPlan     = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithMoveState      = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithUpgradeState   = (*PersistentVolumeV1)(nil)
	_ resource.ResourceWithValidateConfig = (*PersistentVolumeV1)(nil)
)

type PersistentVolumeV1 struct {
	SDKv2Meta func() any
}

type PersistentVolumeV1Model struct {
	ID       types.String          `tfsdk:"id"`
	Metadata []common.MetadataBase `tfsdk:"metadata"`
	Spec     types.List            `tfsdk:"spec"`
	Timeouts timeouts.Value        `tfsdk:"timeouts"`
}

func NewPersistentVolumeV1() resource.Resource {
	return &PersistentVolumeV1{}
}

func (r *PersistentVolumeV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_persistent_volume_v1"
}

func (r *PersistentVolumeV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.SDKv2Meta = configureSDKv2Meta(req, resp)
}

func (r *PersistentVolumeV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
}

func (r *PersistentVolumeV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, diags := importIDFromIdentity(ctx, req, persistentVolumeKind, false)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if id == "" {
		resp.Diagnostics.AddError("Invalid persistent volume import ID", "The import ID is the name of the persistent volume.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeIdentity(id))...)
}
