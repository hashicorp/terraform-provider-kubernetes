// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

var (
	_ resource.Resource                    = (*APIServiceV1)(nil)
	_ resource.ResourceWithConfigure       = (*APIServiceV1)(nil)
	_ resource.ResourceWithImportState     = (*APIServiceV1)(nil)
	_ resource.ResourceWithIdentity        = (*APIServiceV1)(nil)
	_ resource.ResourceWithMoveState       = (*APIServiceV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*APIServiceV1)(nil)
)

const (
	apiServiceAPIVersion = "apiregistration.k8s.io/v1"
	apiServiceKind       = "APIService"

	deprecatedAPIServiceTypeName      = "kubernetes_api_service"
	deprecatedAPIServiceSchemaVersion = 0
	moveStateErrSummary               = "Unable to move kubernetes_api_service state"

	// The source provider address is HOSTNAME/NAMESPACE/TYPE. The hostname is ignored so
	// mirrors and private registries work; the leading slash anchors a whole segment so a
	// fork such as nothashicorp/kubernetes does not match.
	providerAddressSuffix = "/hashicorp/kubernetes"
)

// APIServiceV1 is the Plugin Framework implementation of kubernetes_api_service_v1. It is
// served through the mux alongside the SDKv2 provider, which keeps the deprecated
// kubernetes_api_service alias. Blocks (not nested attributes) keep the HCL syntax and
// state layout of the SDKv2 version.
type APIServiceV1 struct {
	// SDKv2Meta returns the provider meta configured by the SDKv2 provider, shared through
	// the mux server.
	SDKv2Meta func() any
}

func NewAPIServiceV1() resource.Resource {
	return &APIServiceV1{}
}

func (r *APIServiceV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_service_v1"
}

func (r *APIServiceV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// UpgradeIdentity implements [resource.ResourceWithUpgradeIdentity].
//
// No SDKv2 release declared resource identity for this type, so SDKv2 state carries
// identity schema version 0 and no identity. Terraform still asks for an upgrade because
// the stored version differs from the declared one. common.UpgradeIdentity returns an
// all-null identity, which Read then fills in.
func (r *APIServiceV1) UpgradeIdentity(_ context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeIdentity(apiServiceKind, apiServiceAPIVersion)
}

func apiServiceIdentity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(apiServiceAPIVersion),
		Kind:       types.StringValue(apiServiceKind),
		Name:       types.StringValue(name),
	}
}

// MoveState implements [resource.ResourceWithMoveState] for
//
//	moved {
//	  from = kubernetes_api_service.example
//	  to   = kubernetes_api_service_v1.example
//	}
//
// the supported route off the deprecated alias, which stays on SDKv2. Cross-type moves need
// Terraform 1.8 or later.
//
// The source is decoded from raw JSON into the frozen sdkv2APIServiceStateV0 rather than
// through a SourceSchema, so it does not follow this resource's schema as that changes.
func (r *APIServiceV1) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{{
		StateMover: moveStateFromDeprecatedAPIService,
	}}
}

func moveStateFromDeprecatedAPIService(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	if req.SourceTypeName != deprecatedAPIServiceTypeName ||
		req.SourceSchemaVersion != deprecatedAPIServiceSchemaVersion ||
		!strings.HasSuffix(req.SourceProviderAddress, providerAddressSuffix) {
		// Skipping returns no state and no diagnostics, and the framework then fails the
		// move without saying why, so leave a reason in the log.
		tflog.Debug(ctx, "MoveState: not a kubernetes_api_service v0 source, skipping", map[string]any{
			"source_type_name":        req.SourceTypeName,
			"source_schema_version":   req.SourceSchemaVersion,
			"source_provider_address": req.SourceProviderAddress,
		})
		return
	}
	if req.SourceRawState == nil || len(req.SourceRawState.JSON) == 0 {
		resp.Diagnostics.AddError(moveStateErrSummary, "The source state has no JSON data. Flatmap state is not supported.")
		return
	}

	var src sdkv2APIServiceStateV0
	if err := json.Unmarshal(req.SourceRawState.JSON, &src); err != nil {
		resp.Diagnostics.AddError(moveStateErrSummary,
			"The prior state of the source resource could not be decoded: "+err.Error())
		return
	}
	if src.ID == "" {
		resp.Diagnostics.AddError(moveStateErrSummary, "The source state must have a non-empty id.")
		return
	}
	if len(src.Metadata) != 1 {
		resp.Diagnostics.AddError(moveStateErrSummary,
			fmt.Sprintf("Expected exactly 1 metadata element in the source state, got %d.", len(src.Metadata)))
		return
	}
	if len(src.Spec) != 1 {
		resp.Diagnostics.AddError(moveStateErrSummary,
			fmt.Sprintf("Expected exactly 1 spec element in the source state, got %d.", len(src.Spec)))
		return
	}
	if len(src.Spec[0].Service) > 1 {
		resp.Diagnostics.AddError(moveStateErrSummary,
			fmt.Sprintf("Expected at most 1 spec.service element in the source state, got %d.", len(src.Spec[0].Service)))
		return
	}

	m := src.Metadata[0]
	annotations, diags := common.SDKv2MapToFramework(ctx, m.Annotations)
	resp.Diagnostics.Append(diags...)
	labels, diags := common.SDKv2MapToFramework(ctx, m.Labels)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// SDKv2 stores an unset generate_name as "", where the framework holds null. Left as
	// "", a plan that skips refresh sees a change on a RequiresReplace attribute and would
	// recreate the APIService.
	generateName := types.StringNull()
	if m.GenerateName != "" {
		generateName = types.StringValue(m.GenerateName)
	}

	spec := src.Spec[0]
	// Empty, not nil, for the same reason as in flattenAPIServiceV1Spec.
	services := []APIServiceV1ServiceModel{}
	for _, svc := range spec.Service {
		port := types.Int64Null()
		if svc.Port != nil {
			port = types.Int64Value(*svc.Port)
		}
		services = append(services, APIServiceV1ServiceModel{
			Name:      types.StringValue(svc.Name),
			Namespace: types.StringValue(svc.Namespace),
			Port:      port,
		})
	}

	// ca_bundle is kept as stored: SDKv2 wrote "" when unset, which is also this
	// resource's default, so no normalisation is needed.
	target := APIServiceV1Model{
		ID: types.StringValue(src.ID),
		Metadata: []common.MetadataModel{{
			MetadataBase: common.MetadataBase{
				Annotations:     annotations,
				Generation:      types.Int64Value(m.Generation),
				Labels:          labels,
				Name:            types.StringValue(m.Name),
				ResourceVersion: types.StringValue(m.ResourceVersion),
				UID:             types.StringValue(m.UID),
			},
			GenerateName: generateName,
		}},
		Spec: []APIServiceV1SpecModel{{
			CABundle:              types.StringValue(spec.CABundle),
			Group:                 types.StringValue(spec.Group),
			GroupPriorityMinimum:  types.Int64Value(spec.GroupPriorityMinimum),
			InsecureSkipTLSVerify: types.BoolValue(spec.InsecureSkipTLSVerify),
			Service:               services,
			Version:               types.StringValue(spec.Version),
			VersionPriority:       types.Int64Value(spec.VersionPriority),
		}},
	}

	resp.Diagnostics.Append(resp.TargetState.Set(ctx, &target)...)
	if resp.Diagnostics.HasError() || resp.TargetIdentity == nil {
		return
	}

	// Build the identity rather than decoding req.SourceIdentity: the SDKv2 alias never had
	// one, api_version and kind are constants, and the name is in the moved state.
	resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, apiServiceIdentity(m.Name))...)
}
