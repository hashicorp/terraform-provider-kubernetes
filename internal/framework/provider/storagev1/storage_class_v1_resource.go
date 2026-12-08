// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	corev1 "k8s.io/api/core/v1"
	storagev1api "k8s.io/api/storage/v1"
)

const (
	storageClassKind       = "StorageClass"
	storageClassAPIVersion = "storage.k8s.io/v1"
)

// StorageClassV1 is the Plugin Framework resource for kubernetes_storage_class_v1.
type StorageClassV1 struct {
	SDKv2Meta func() any
}

var (
	_ resource.Resource                    = (*StorageClassV1)(nil)
	_ resource.ResourceWithConfigure       = (*StorageClassV1)(nil)
	_ resource.ResourceWithImportState     = (*StorageClassV1)(nil)
	_ resource.ResourceWithIdentity        = (*StorageClassV1)(nil)
	_ resource.ResourceWithMoveState       = (*StorageClassV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*StorageClassV1)(nil)
)

func NewStorageClassV1() resource.Resource {
	return &StorageClassV1{}
}

func (r *StorageClassV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_storage_class_v1"
}

func (r *StorageClassV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.SDKv2Meta = req.ProviderData.(func() any)
}

func (r *StorageClassV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
}

// UpgradeIdentity implements [resource.ResourceWithUpgradeIdentity].
//
// Identity shipped in SDKv2 provider 2.38.0, so state written by an older release carries
// identity_schema_version 0 and no identity. Terraform asks for an upgrade whenever the
// stored version differs from the declared one, even when nothing is stored. SDKv2 answers
// that generically in its gRPC server; the framework requires each resource to supply it.
// common.UpgradeIdentity returns an all-null identity, which Read then fills in.
func (r *StorageClassV1) UpgradeIdentity(_ context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeIdentity(storageClassKind, storageClassAPIVersion)
}

// The source provider address is HOSTNAME/NAMESPACE/TYPE, and the hostname is ignored: it is
// the public registry for most users and a mirror or private registry for others. The leading
// slash anchors the match to a whole segment, so a fork such as nothashicorp/kubernetes does
// not match.
const sdkv2ProviderAddressSuffix = "/hashicorp/kubernetes"

const moveStateErrSummary = "Unable to move kubernetes_storage_class state"

// MoveState implements [resource.ResourceWithMoveState] for
//
//	moved {
//	  from = kubernetes_storage_class.example
//	  to   = kubernetes_storage_class_v1.example
//	}
//
// the supported route off the deprecated alias, which stays on SDKv2. Terraform allows a
// cross-type move only when the destination provider implements this.
//
// The source is decoded from raw JSON into a frozen struct rather than through a
// SourceSchema, so it does not follow this resource's schema as that changes. A future SDKv2
// schema version needs its own struct and a SourceSchemaVersion branch, not edits to this one.
func (r *StorageClassV1) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{
		{
			// No SourceSchema: the framework would decode against it before calling us.
			StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
				if req.SourceTypeName != "kubernetes_storage_class" ||
					req.SourceSchemaVersion != 0 ||
					!strings.HasSuffix(req.SourceProviderAddress, sdkv2ProviderAddressSuffix) {
					// Skipping means returning no state and no diagnostics, and the framework
					// then fails the move without saying why. Leave a reason in the log.
					tflog.Debug(ctx, "MoveState: not a kubernetes_storage_class v0 source, skipping", map[string]any{
						"source_type_name":        req.SourceTypeName,
						"source_schema_version":   req.SourceSchemaVersion,
						"source_provider_address": req.SourceProviderAddress,
					})
					return
				}

				if req.SourceRawState == nil || len(req.SourceRawState.JSON) == 0 {
					resp.Diagnostics.AddError(moveStateErrSummary,
						"The source state has no JSON data. Flatmap state predates Terraform 0.12 and is not supported.")
					return
				}

				var prior sdkv2StorageClassStateV0
				if err := json.Unmarshal(req.SourceRawState.JSON, &prior); err != nil {
					resp.Diagnostics.AddError(moveStateErrSummary, fmt.Sprintf("Could not decode the source state: %s", err))
					return
				}
				if prior.ID == "" {
					resp.Diagnostics.AddError(moveStateErrSummary, "The source state has an empty id.")
					return
				}
				if len(prior.Metadata) != 1 {
					resp.Diagnostics.AddError(moveStateErrSummary,
						fmt.Sprintf("Expected exactly 1 metadata element in the source state, got %d.", len(prior.Metadata)))
					return
				}
				m := prior.Metadata[0]

				var diags diag.Diagnostics
				meta := common.MetadataModel{
					MetadataBase: common.MetadataBase{
						Name:            types.StringValue(m.Name),
						Generation:      types.Int64Value(m.Generation),
						ResourceVersion: types.StringValue(m.ResourceVersion),
						UID:             types.StringValue(m.UID),
					},
				}
				meta.Labels, diags = common.SDKv2MapToFramework(ctx, m.Labels)
				resp.Diagnostics.Append(diags...)
				meta.Annotations, diags = common.SDKv2MapToFramework(ctx, m.Annotations)
				resp.Diagnostics.Append(diags...)
				if resp.Diagnostics.HasError() {
					return
				}

				// SDKv2 writes "" for an unset generate_name, where the framework needs null.
				// Left as "", a plan with -refresh=false compares "" against null and
				// RequiresReplace recreates the storage class.
				meta.GenerateName = types.StringNull()
				if m.GenerateName != "" {
					meta.GenerateName = types.StringValue(m.GenerateName)
				}

				// SDKv2 stores its defaults, so "" only appears in hand-edited state.
				reclaimPolicy := prior.ReclaimPolicy
				if reclaimPolicy == "" {
					reclaimPolicy = string(corev1.PersistentVolumeReclaimDelete)
				}
				volumeBindingMode := prior.VolumeBindingMode
				if volumeBindingMode == "" {
					volumeBindingMode = string(storagev1api.VolumeBindingImmediate)
				}

				// SDKv2 stores an unset map or set as empty, so null is the value that
				// matches a configuration that omits the attribute.
				parameters := types.MapNull(types.StringType)
				if len(prior.Parameters) > 0 {
					parameters, diags = types.MapValueFrom(ctx, types.StringType, prior.Parameters)
					resp.Diagnostics.Append(diags...)
					if resp.Diagnostics.HasError() {
						return
					}
				}

				state := StorageClassModel{
					ID:                   types.StringValue(prior.ID),
					Metadata:             []common.MetadataModel{meta},
					StorageProvisioner:   types.StringValue(prior.StorageProvisioner),
					Parameters:           parameters,
					ReclaimPolicy:        types.StringValue(reclaimPolicy),
					VolumeBindingMode:    types.StringValue(volumeBindingMode),
					AllowVolumeExpansion: types.BoolValue(prior.AllowVolumeExpansion),
					MountOptions:         stringsToSet(prior.MountOptions),
					AllowedTopologies:    moveAllowedTopologies(prior.AllowedTopologies),
				}

				resp.Diagnostics.Append(resp.TargetState.Set(ctx, &state)...)
				if resp.Diagnostics.HasError() || resp.TargetIdentity == nil {
					return
				}

				// Build the identity rather than decoding req.SourceIdentity: the SDKv2 alias
				// never had one, api_version and kind are constants, and the name is in the
				// state just moved.
				resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, storageClassIdentity(m.Name))...)
			},
		},
	}
}

// stringsToSet converts a slice to a set. An empty slice becomes a null set, which is what
// a configuration that omits the attribute plans.
func stringsToSet(ss []string) types.Set {
	if len(ss) == 0 {
		return types.SetNull(types.StringType)
	}
	elems := make([]attr.Value, len(ss))
	for i, s := range ss {
		elems[i] = types.StringValue(s)
	}
	return types.SetValueMust(types.StringType, elems)
}

func moveAllowedTopologies(in []sdkv2AllowedTopologyV0) []AllowedTopologyModel {
	if len(in) == 0 {
		return nil
	}
	result := make([]AllowedTopologyModel, 0, len(in))
	for _, t := range in {
		exprs := make([]MatchLabelExpressionModel, 0, len(t.MatchLabelExpressions))
		for _, e := range t.MatchLabelExpressions {
			exprs = append(exprs, MatchLabelExpressionModel{
				Key:    types.StringValue(e.Key),
				Values: stringsToSet(e.Values),
			})
		}
		result = append(result, AllowedTopologyModel{MatchLabelExpressions: exprs})
	}
	return result
}

// storageClassIdentity returns the identity model for a given StorageClass name.
func storageClassIdentity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(storageClassAPIVersion),
		Kind:       types.StringValue(storageClassKind),
		Name:       types.StringValue(name),
	}
}
