// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

var (
	_ resource.Resource                    = (*ConfigMapV1)(nil)
	_ resource.ResourceWithConfigure       = (*ConfigMapV1)(nil)
	_ resource.ResourceWithIdentity        = (*ConfigMapV1)(nil)
	_ resource.ResourceWithImportState     = (*ConfigMapV1)(nil)
	_ resource.ResourceWithModifyPlan      = (*ConfigMapV1)(nil)
	_ resource.ResourceWithMoveState       = (*ConfigMapV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*ConfigMapV1)(nil)
)

const (
	configMapAPIVersion = "v1"
	configMapKind       = "ConfigMap"

	deprecatedConfigMapTypeName      = "kubernetes_config_map"
	deprecatedConfigMapSchemaVersion = 0

	configMapMoveStateErrSummary = "Unable to move kubernetes_config_map state"
)

type ConfigMapV1 struct {
	SDKv2Meta func() any
}

func NewConfigMapV1() resource.Resource {
	return &ConfigMapV1{}
}

// Metadata implements [resource.Resource].
func (c *ConfigMapV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config_map_v1"
}

// Configure implements [resource.ResourceWithConfigure].
func (c *ConfigMapV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	c.SDKv2Meta = req.ProviderData.(func() any)
}

// ModifyPlan implements [resource.ResourceWithModifyPlan]. It ports the SDKv2
// CustomizeDiff: once the object is immutable in state, any change to data, binary_data or
// immutable requires replacement, because the API server rejects such updates. Metadata
// stays mutable.
//
// The test is on the *prior* value of immutable, as in SDKv2 (`diff.GetChange` old side), so
// turning immutable on is an ordinary update while changing anything afterwards replaces.
// Unknown planned values count as changes, as in SDKv2.
// Null and {} compare equal: SDKv2 state cannot distinguish them, and replacing an
// immutable ConfigMap because of that would destroy data the user did not touch.
func (c *ConfigMapV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Create or destroy: nothing to compare.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	// Read only the attributes compared here. The full model holds metadata as a slice,
	// which cannot hold an unknown block (a dynamic metadata block whose for_each is not
	// yet known), so decoding the whole plan would fail where SDKv2 planned.
	var stateImmutable, planImmutable types.Bool
	var stateData, planData, stateBinaryData, planBinaryData types.Map
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("immutable"), &stateImmutable)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("immutable"), &planImmutable)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("data"), &stateData)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("data"), &planData)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("binary_data"), &stateBinaryData)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("binary_data"), &planBinaryData)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !stateImmutable.ValueBool() {
		return
	}

	if !configMapMapsEquivalent(stateData, planData) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("data"))
	}
	if !configMapMapsEquivalent(stateBinaryData, planBinaryData) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("binary_data"))
	}
	// An unknown immutable counts as a change, as in SDKv2 (HasChange) and the framework's own
	// RequiresReplace. Planning it in place would fail the final plan once it resolves to
	// false, with "Provider produced inconsistent final plan".
	if planImmutable.IsUnknown() || planImmutable.ValueBool() != stateImmutable.ValueBool() {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("immutable"))
	}
}

// ImportState implements [resource.ResourceWithImportState]. It accepts "namespace/name" or
// a resource identity (namespace defaults to "default" when omitted). Read validates the ID
// and populates state and identity.
func (c *ConfigMapV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" {
		var identityData common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identityData.Kind.ValueString() != configMapKind || identityData.APIVersion.ValueString() != configMapAPIVersion {
			resp.Diagnostics.AddError("invalid identity import",
				fmt.Sprintf("Expected kind %q and api_version %q, got kind %q and api_version %q.",
					configMapKind, configMapAPIVersion, identityData.Kind.ValueString(), identityData.APIVersion.ValueString()))
			return
		}
		namespace := identityData.Namespace.ValueString()
		if namespace == "" {
			namespace = metav1.NamespaceDefault
		}
		name := identityData.Name.ValueString()
		if name == "" {
			resp.Diagnostics.AddError("invalid identity import", "Identity attribute \"name\" must not be empty.")
			return
		}
		id = kubernetes.BuildId(metav1.ObjectMeta{Namespace: namespace, Name: name})
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// UpgradeIdentity implements [resource.ResourceWithUpgradeIdentity].
//
// Without this, any ConfigMap created by provider 2.36.0 or older fails its first plan with
// "Unable to Upgrade Resource Identity": ConfigMap identity shipped in 2.37.0, so older state
// carries identity_schema_version 0 and no identity. SDKv2 answers that generically; the
// framework requires each resource to supply it.
func (c *ConfigMapV1) UpgradeIdentity(_ context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeNamespacedIdentity(configMapKind, configMapAPIVersion)
}

// MoveState implements [resource.ResourceWithMoveState] for
//
//	moved {
//	  from = kubernetes_config_map.example
//	  to   = kubernetes_config_map_v1.example
//	}
//
// the supported route off the deprecated alias, which stays on SDKv2. The source is decoded
// from raw JSON into a frozen struct rather than through a SourceSchema, so it does not
// follow this resource's schema as that changes.
func (c *ConfigMapV1) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{{StateMover: c.moveFromDeprecatedConfigMap}}
}

func (c *ConfigMapV1) moveFromDeprecatedConfigMap(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	// Do not guard on req.SourceIdentitySchemaVersion: terraform-plugin-go never copies it
	// off the wire, so it is always 0.
	if req.SourceTypeName != deprecatedConfigMapTypeName ||
		req.SourceSchemaVersion != deprecatedConfigMapSchemaVersion ||
		!strings.HasSuffix(req.SourceProviderAddress, sdkv2ProviderAddressSuffix) {
		// Skipping returns no state and no diagnostics; leave a reason in the log.
		tflog.Debug(ctx, "MoveState: not a kubernetes_config_map v0 source, skipping", map[string]any{
			"source_type_name":        req.SourceTypeName,
			"source_schema_version":   req.SourceSchemaVersion,
			"source_provider_address": req.SourceProviderAddress,
		})
		return
	}
	if req.SourceRawState == nil || len(req.SourceRawState.JSON) == 0 {
		resp.Diagnostics.AddError(configMapMoveStateErrSummary,
			"The source state has no JSON data. Flatmap state predates Terraform 0.12 and is not supported.")
		return
	}

	var src sdkv2ConfigMapStateV0
	if err := json.Unmarshal(req.SourceRawState.JSON, &src); err != nil {
		resp.Diagnostics.AddError(configMapMoveStateErrSummary, fmt.Sprintf("Could not decode the source state: %s", err))
		return
	}
	if src.ID == "" {
		resp.Diagnostics.AddError(configMapMoveStateErrSummary, "The source state has an empty id.")
		return
	}
	if len(src.Metadata) != 1 {
		resp.Diagnostics.AddError(configMapMoveStateErrSummary,
			fmt.Sprintf("Expected exactly 1 metadata element in the source state, got %d.", len(src.Metadata)))
		return
	}
	m := src.Metadata[0]

	annotations, d := common.SDKv2MapToFramework(ctx, m.Annotations)
	resp.Diagnostics.Append(d...)
	labels, d := common.SDKv2MapToFramework(ctx, m.Labels)
	resp.Diagnostics.Append(d...)
	data, d := common.SDKv2MapToFramework(ctx, src.Data)
	resp.Diagnostics.Append(d...)
	binaryData, d := common.SDKv2MapToFramework(ctx, src.BinaryData)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	// SDKv2 writes "" for an unset generate_name, where the framework needs null. Left as
	// "", a plan with -refresh=false compares "" against null and recreates the object.
	generateName := types.StringNull()
	if m.GenerateName != "" {
		generateName = types.StringValue(m.GenerateName)
	}

	target := ConfigMapV1Model{
		ID: types.StringValue(src.ID),
		Metadata: []common.NamespacedMetadataModel{{
			MetadataModel: common.MetadataModel{
				MetadataBase: common.MetadataBase{
					Annotations:     annotations,
					Generation:      types.Int64Value(m.Generation),
					Labels:          labels,
					Name:            types.StringValue(m.Name),
					ResourceVersion: types.StringValue(m.ResourceVersion),
					UID:             types.StringValue(m.UID),
				},
				GenerateName: generateName,
			},
			Namespace: types.StringValue(m.Namespace),
		}},
		BinaryData: binaryData,
		Data:       data,
		Immutable:  types.BoolValue(src.Immutable),
	}

	resp.Diagnostics.Append(resp.TargetState.Set(ctx, &target)...)
	if resp.Diagnostics.HasError() || resp.TargetIdentity == nil {
		return
	}
	resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, configMapIdentity(m.Namespace, m.Name))...)
}
