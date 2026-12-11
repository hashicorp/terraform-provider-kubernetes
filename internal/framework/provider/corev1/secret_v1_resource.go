// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

var (
	_ resource.Resource                    = (*SecretV1)(nil) // compile-time check: SecretV1 must implement all interface methods
	_ resource.ResourceWithConfigure       = (*SecretV1)(nil)
	_ resource.ResourceWithImportState     = (*SecretV1)(nil)
	_ resource.ResourceWithIdentity        = (*SecretV1)(nil)
	_ resource.ResourceWithModifyPlan      = (*SecretV1)(nil)
	_ resource.ResourceWithMoveState       = (*SecretV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*SecretV1)(nil)
	_ resource.ResourceWithValidateConfig  = (*SecretV1)(nil)
)

const (
	secretAPIVersion = "v1"
	secretKind       = "Secret"
)

type SecretV1 struct {
	SDKv2Meta func() any
}

func NewSecretV1() resource.Resource {
	return &SecretV1{}
}

// Metadata implements [resource.Resource].
func (r *SecretV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_v1"
}

// Configure implements [resource.ResourceWithConfigure].
func (r *SecretV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}

// IdentitySchema implements [resource.ResourceWithIdentity].
//
// common.NamespacedIdentitySchema reproduces resourceIdentitySchemaNamespaced() from
// kubernetes/resourceidentity.go, including Version 1: state written by the SDKv2 resource
// records identity schema version 1, and declaring 0 asks Terraform to downgrade.
func (r *SecretV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}

// UpgradeIdentity implements [resource.ResourceWithUpgradeIdentity].
//
// Identity shipped in 2.38.0, so a Secret created by 2.37.x or older carries
// identity_schema_version 0 and no identity, and Terraform asks for an upgrade whenever the
// stored version differs from the declared one, even when nothing is stored. SDKv2 answers
// that generically in its gRPC server; the framework requires each resource to supply it.
// common.UpgradeNamespacedIdentity returns an all-null identity when none is stored, which
// Read then fills in.
func (r *SecretV1) UpgradeIdentity(_ context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeNamespacedIdentity(secretKind, secretAPIVersion)
}

const secretMoveStateErrSummary = "Unable to move kubernetes_secret state"

// MoveState implements [resource.ResourceWithMoveState] for
//
//	moved {
//	  from = kubernetes_secret.example
//	  to   = kubernetes_secret_v1.example
//	}
//
// the supported route off the deprecated alias, which stays on SDKv2. Terraform allows a
// cross-type move only when the destination provider implements this.
//
// The source is decoded from raw JSON into the frozen sdkv2SecretStateV0 rather than through a
// SourceSchema, so it does not follow this resource's schema as that changes. A future SDKv2
// schema version needs its own struct and a SourceSchemaVersion branch, not edits to this one.
func (r *SecretV1) MoveState(ctx context.Context) []resource.StateMover {
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)
	timeoutsAttrTypes := timeoutsAttributeTypes(schemaResp.Schema)

	return []resource.StateMover{
		{
			// No SourceSchema: the framework would decode against it before calling us.
			StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
				// Do not guard on req.SourceIdentitySchemaVersion. terraform-plugin-go never
				// copies it off the wire, so it is always 0.
				if req.SourceTypeName != "kubernetes_secret" ||
					req.SourceSchemaVersion != 0 ||
					!strings.HasSuffix(req.SourceProviderAddress, sdkv2ProviderAddressSuffix) {
					// Skipping means returning no state and no diagnostics, and the framework
					// then fails the move without saying why. Leave a reason in the log.
					tflog.Debug(ctx, "MoveState: not a kubernetes_secret v0 source, skipping", map[string]any{
						"source_type_name":        req.SourceTypeName,
						"source_schema_version":   req.SourceSchemaVersion,
						"source_provider_address": req.SourceProviderAddress,
					})
					return
				}

				if req.SourceRawState == nil || len(req.SourceRawState.JSON) == 0 {
					resp.Diagnostics.AddError(secretMoveStateErrSummary,
						"The source state has no JSON data. Flatmap state predates Terraform 0.12 and is not supported.")
					return
				}

				var prior sdkv2SecretStateV0
				if err := json.Unmarshal(req.SourceRawState.JSON, &prior); err != nil {
					resp.Diagnostics.AddError(secretMoveStateErrSummary, fmt.Sprintf("Could not decode the source state: %s", err))
					return
				}
				if prior.ID == "" {
					resp.Diagnostics.AddError(secretMoveStateErrSummary, "The source state has an empty id.")
					return
				}
				if len(prior.Metadata) != 1 {
					resp.Diagnostics.AddError(secretMoveStateErrSummary,
						fmt.Sprintf("Expected exactly 1 metadata element in the source state, got %d.", len(prior.Metadata)))
					return
				}
				m := prior.Metadata[0]

				// Read and the identity follow the id, so take the namespace and name from it.
				// The metadata block can lag behind: SDKv2's Create sets the id right after the
				// POST, and when the service-account-token wait then fails it returns before
				// Read, so a generate_name Secret keeps an empty metadata.name in state. An
				// identity built from that empty name fails the next refresh with "Unexpected
				// Identity Change". An id that does not parse falls back to the metadata block.
				idNamespace, idName := m.Namespace, m.Name
				if ns, n, err := kubernetes.IdParts(prior.ID); err == nil && ns != "" && n != "" {
					idNamespace, idName = ns, n
				}
				if m.Name == "" {
					m.Name = idName
				}

				var diags diag.Diagnostics
				meta := common.NamespacedMetadataModel{
					MetadataModel: common.MetadataModel{
						MetadataBase: common.MetadataBase{
							Name:            types.StringValue(m.Name),
							Generation:      types.Int64Value(m.Generation),
							ResourceVersion: types.StringValue(m.ResourceVersion),
							UID:             types.StringValue(m.UID),
						},
						// SDKv2 writes "" for an unset generate_name, where the framework needs
						// null. Left as "", a plan with -refresh=false compares "" against null
						// and RequiresReplace recreates the Secret.
						GenerateName: types.StringNull(),
					},
					Namespace: types.StringValue(m.Namespace),
				}
				if m.GenerateName != "" {
					meta.GenerateName = types.StringValue(m.GenerateName)
				}
				// SDKv2 stores null for empty labels and annotations when it creates the Secret,
				// and {} after the Read at the end of an Update. Move both as null, the form
				// SDKv2 creates, so an omitted map does not plan a {} -> null update after the
				// move. A configured {} plans the same one-time state-only update as after an
				// SDKv2 create.
				if len(m.Labels) == 0 {
					m.Labels = nil
				}
				if len(m.Annotations) == 0 {
					m.Annotations = nil
				}
				meta.Labels, diags = common.SDKv2MapToFramework(ctx, m.Labels)
				resp.Diagnostics.Append(diags...)
				meta.Annotations, diags = common.SDKv2MapToFramework(ctx, m.Annotations)
				resp.Diagnostics.Append(diags...)

				// data and binary_data move as SDKv2 stored them: null stays null (a Secret
				// created through the write-only arguments, whose Read never set data), {}
				// stays {}.
				data, diags := common.SDKv2MapToFramework(ctx, prior.Data)
				resp.Diagnostics.Append(diags...)
				binaryData, diags := common.SDKv2MapToFramework(ctx, prior.BinaryData)
				resp.Diagnostics.Append(diags...)

				timeoutsValue, diags := sdkv2SecretTimeoutsToFramework(timeoutsAttrTypes, prior.Timeouts)
				resp.Diagnostics.Append(diags...)
				if resp.Diagnostics.HasError() {
					return
				}

				// SDKv2's Read never sets wait_for_service_account_token, so state that came from
				// an SDKv2 import holds null. Read stores false for that null (see Read), and the
				// moved state does the same, so a plan with -refresh=false matches a refreshed one.
				waitForToken := types.BoolValue(false)
				if prior.WaitForServiceAccountToken != nil {
					waitForToken = types.BoolValue(*prior.WaitForServiceAccountToken)
				}

				// Normalize leftover SDKv2 0 revisions (stored when a revision was removed) to null.
				dataWORev := types.Int64Null()
				if prior.DataWORevision != nil && *prior.DataWORevision > 0 {
					dataWORev = types.Int64Value(*prior.DataWORevision)
				}
				binaryDataWORev := types.Int64Null()
				if prior.BinaryDataWORevision != nil && *prior.BinaryDataWORevision > 0 {
					binaryDataWORev = types.Int64Value(*prior.BinaryDataWORevision)
				}

				state := SecretV1Model{
					ID:       types.StringValue(prior.ID),
					Metadata: []common.NamespacedMetadataModel{meta},
					Data:     data,
					// Write-only: never in state.
					DataWO:     types.MapNull(types.StringType),
					BinaryData: binaryData,
					// Write-only: never in state.
					BinaryDataWO:               types.MapNull(types.StringType),
					DataWORevision:             dataWORev,
					BinaryDataWORevision:       binaryDataWORev,
					Immutable:                  types.BoolValue(prior.Immutable),
					Type:                       types.StringValue(prior.Type),
					WaitForServiceAccountToken: waitForToken,
					Timeouts:                   timeoutsValue,
				}

				resp.Diagnostics.Append(resp.TargetState.Set(ctx, &state)...)
				if resp.Diagnostics.HasError() || resp.TargetIdentity == nil {
					return
				}

				// Build the identity rather than decoding req.SourceIdentity: api_version and
				// kind are constants, and the namespace and name come from the id (see above).
				// This also covers state written before identity existed (2.37.x and older).
				resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, secretV1Identity(idNamespace, idName))...)
			},
		},
	}
}

// sdkv2SecretTimeoutsToFramework rebuilds the timeouts block from SDKv2 state. attrTypes comes
// from the schema (timeoutsAttributeTypes), so the value follows the schema rather than a
// hardcoded list; SDKv2 declares only create.
func sdkv2SecretTimeoutsToFramework(attrTypes map[string]attr.Type, t *sdkv2SecretTimeoutsV0) (timeouts.Value, diag.Diagnostics) {
	var diags diag.Diagnostics
	if attrTypes == nil {
		diags.AddError(secretMoveStateErrSummary, "The timeouts block has no attribute types. This is a bug in the provider.")
		return timeouts.Value{}, diags
	}
	if t == nil {
		return timeouts.Value{Object: types.ObjectNull(attrTypes)}, nil
	}

	attrs := make(map[string]attr.Value, len(attrTypes))
	for k := range attrTypes {
		attrs[k] = types.StringNull()
	}
	// A null create (an empty `timeouts {}` block) decodes as nil and stays null; "" also
	// means unset, as in the namespace mover.
	if t.Create != nil && *t.Create != "" {
		attrs["create"] = types.StringValue(*t.Create)
	}
	obj, d := types.ObjectValue(attrTypes, attrs)
	diags.Append(d...)
	return timeouts.Value{Object: obj}, diags
}
