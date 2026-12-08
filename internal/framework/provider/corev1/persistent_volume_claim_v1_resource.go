// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	k8sclient "k8s.io/client-go/kubernetes"
)

var (
	_ resource.Resource                 = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithConfigure    = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithIdentity     = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithImportState  = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithModifyPlan   = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithMoveState    = (*PersistentVolumeClaimV1)(nil)
	_ resource.ResourceWithUpgradeState = (*PersistentVolumeClaimV1)(nil)
)

type PersistentVolumeClaimV1 struct {
	SDKv2Meta func() any
}

type PersistentVolumeClaimV1Model struct {
	ID             types.String                     `tfsdk:"id"`
	Metadata       []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec           types.List                       `tfsdk:"spec"`
	WaitUntilBound types.Bool                       `tfsdk:"wait_until_bound"`
	Timeouts       timeouts.Value                   `tfsdk:"timeouts"`
}

func NewPersistentVolumeClaimV1() resource.Resource {
	return &PersistentVolumeClaimV1{}
}

func (r *PersistentVolumeClaimV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_persistent_volume_claim_v1"
}

func (r *PersistentVolumeClaimV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.SDKv2Meta = configureSDKv2Meta(req, resp)
}

func (r *PersistentVolumeClaimV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}

func (r *PersistentVolumeClaimV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, diags := importIDFromIdentity(ctx, req, persistentVolumeClaimKind, true)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(id)
	if err != nil || namespace == "" || name == "" {
		resp.Diagnostics.AddError("Invalid persistent volume claim import ID", "The import ID must have the form namespace/name.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeClaimIdentity(namespace, name))...)
	// This provider-only setting cannot be read from Kubernetes.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("wait_until_bound"), true)...)
}

// configureSDKv2Meta returns the provider data of a resource: the function
// that resolves the SDKv2 provider's clients once the mux has configured it.
func configureSDKv2Meta(req resource.ConfigureRequest, resp *resource.ConfigureResponse) func() any {
	if req.ProviderData == nil {
		return nil
	}
	meta, ok := req.ProviderData.(func() any)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("Expected func() any, got %T. This is a bug in the provider.", req.ProviderData))
		return nil
	}
	return meta
}

// mainClientset returns the Kubernetes client and metadata filters of the
// configured provider.
func mainClientset(getMeta func() any) (*k8sclient.Clientset, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(getMeta)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
		return nil, nil, diags
	}
	return conn, filters, diags
}
