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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientset "k8s.io/client-go/kubernetes"
)

var (
	_ resource.Resource                    = (*ServiceAccountV1)(nil)
	_ resource.ResourceWithConfigure       = (*ServiceAccountV1)(nil)
	_ resource.ResourceWithIdentity        = (*ServiceAccountV1)(nil)
	_ resource.ResourceWithImportState     = (*ServiceAccountV1)(nil)
	_ resource.ResourceWithMoveState       = (*ServiceAccountV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*ServiceAccountV1)(nil)
)

const (
	serviceAccountKind       = "ServiceAccount"
	serviceAccountAPIVersion = "v1"
)

// ServiceAccountV1 also implements kubernetes_default_service_account_v1, which
// embeds it with defaultAccount set.
type ServiceAccountV1 struct {
	SDKv2Meta      func() any
	defaultAccount bool
}

func NewServiceAccountV1() resource.Resource {
	return &ServiceAccountV1{}
}

func (r *ServiceAccountV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account_v1"
}

func (r *ServiceAccountV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	callback, ok := req.ProviderData.(func() any)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected func() any, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.SDKv2Meta = callback
}

func serviceAccountClient(callback func() any) (*clientset.Clientset, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(callback)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
	} else if conn == nil {
		diags.AddError("Kubernetes client error", "The main clientset is unavailable.")
	}
	return conn, filters, diags
}

func (r *ServiceAccountV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}

func (r *ServiceAccountV1) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeNamespacedIdentity(serviceAccountKind, serviceAccountAPIVersion)
}

func (r *ServiceAccountV1) MoveState(ctx context.Context) []resource.StateMover {
	sourceType := "kubernetes_service_account"
	if r.defaultAccount {
		sourceType = "kubernetes_default_service_account"
	}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	timeoutTypes := timeoutsAttributeTypes(schemaResp.Schema)
	return []resource.StateMover{{StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
		if req.SourceTypeName != sourceType || req.SourceSchemaVersion != 0 ||
			!strings.HasSuffix(req.SourceProviderAddress, sdkv2ProviderAddressSuffix) {
			tflog.Debug(ctx, "MoveState: unsupported ServiceAccount source, skipping", map[string]any{
				"source_type_name":        req.SourceTypeName,
				"source_schema_version":   req.SourceSchemaVersion,
				"source_provider_address": req.SourceProviderAddress,
			})
			return
		}
		summary := "Unable to move " + sourceType + " state"
		if req.SourceIdentitySchemaVersion < 0 || req.SourceIdentitySchemaVersion > common.IdentitySchemaVersion {
			resp.Diagnostics.AddError(summary, fmt.Sprintf("Unsupported source identity schema version %d.", req.SourceIdentitySchemaVersion))
			return
		}
		if req.SourceRawState == nil || len(req.SourceRawState.JSON) == 0 {
			resp.Diagnostics.AddError(summary, "The source state has no JSON data; legacy flatmap state is not supported.")
			return
		}
		var prior serviceAccountSDKStateV0
		if err := json.Unmarshal(req.SourceRawState.JSON, &prior); err != nil {
			resp.Diagnostics.AddError(summary, fmt.Sprintf("Could not decode the source state: %s", err))
			return
		}
		namespace, name, err := serviceAccountIDParts(prior.ID, r.defaultAccount)
		if err != nil {
			resp.Diagnostics.AddError(summary, err.Error())
			return
		}
		if len(prior.Metadata) != 1 {
			resp.Diagnostics.AddError(summary, "Expected exactly one metadata element in the source state.")
			return
		}
		m := prior.Metadata[0]
		if m.Name != name || m.Namespace != namespace {
			resp.Diagnostics.AddError(summary, "The source metadata name and namespace do not match its identifier.")
			return
		}
		if req.SourceIdentity != nil && len(req.SourceIdentity.JSON) > 0 &&
			strings.TrimSpace(string(req.SourceIdentity.JSON)) != "null" {
			var identity struct {
				Name       string `json:"name"`
				Namespace  string `json:"namespace"`
				Kind       string `json:"kind"`
				APIVersion string `json:"api_version"`
			}
			if err := json.Unmarshal(req.SourceIdentity.JSON, &identity); err != nil {
				resp.Diagnostics.AddError(summary, fmt.Sprintf("Could not decode the source identity: %s", err))
				return
			}
			if identity.Name != name || identity.Namespace != namespace ||
				(identity.Kind != "" && identity.Kind != serviceAccountKind) ||
				(identity.APIVersion != "" && identity.APIVersion != serviceAccountAPIVersion) ||
				(req.SourceIdentitySchemaVersion == common.IdentitySchemaVersion &&
					(identity.Kind == "" || identity.APIVersion == "")) {
				resp.Diagnostics.AddError(summary, "The source identity does not match its ServiceAccount state.")
				return
			}
		}
		if r.defaultAccount && m.GenerateName != "" {
			resp.Diagnostics.AddError(summary, "Default service account state must not contain generate_name.")
			return
		}
		metadata := common.NamespacedMetadataModel{
			MetadataModel: common.MetadataModel{
				MetadataBase: common.MetadataBase{
					Name: types.StringValue(m.Name), Generation: types.Int64Value(m.Generation),
					UID: types.StringValue(m.UID), ResourceVersion: types.StringValue(m.ResourceVersion),
				},
				// SDKv2 stores an unset prefix as "", which this schema keeps.
				GenerateName: types.StringValue(m.GenerateName),
			},
			Namespace: types.StringValue(m.Namespace),
		}
		labels, diags := common.SDKv2MapToFramework(ctx, m.Labels)
		resp.Diagnostics.Append(diags...)
		metadata.Labels = labels
		annotations, diags := common.SDKv2MapToFramework(ctx, m.Annotations)
		resp.Diagnostics.Append(diags...)
		metadata.Annotations = annotations
		model := ServiceAccountV1Model{
			ID:                           types.StringValue(prior.ID),
			Metadata:                     []common.NamespacedMetadataModel{metadata},
			AutomountServiceAccountToken: types.BoolPointerValue(prior.Automount),
			DefaultSecretName:            types.StringPointerValue(prior.DefaultSecretName),
			Timeouts:                     timeouts.Value{Object: types.ObjectNull(timeoutTypes)},
		}
		model.Secret, diags = serviceAccountSDKReferences(ctx, prior.Secret)
		resp.Diagnostics.Append(diags...)
		model.ImagePullSecret, diags = serviceAccountSDKReferences(ctx, prior.ImagePullSecret)
		resp.Diagnostics.Append(diags...)
		if prior.Timeouts != nil {
			value, d := types.ObjectValue(timeoutTypes, map[string]attr.Value{"create": types.StringPointerValue(prior.Timeouts.Create)})
			resp.Diagnostics.Append(d...)
			model.Timeouts = timeouts.Value{Object: value}
		}
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(serviceAccountWriteModel(ctx, &resp.TargetState, model, r.defaultAccount)...)
		if !resp.Diagnostics.HasError() && resp.TargetIdentity != nil {
			resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, serviceAccountIdentity(metav1.ObjectMeta{Name: name, Namespace: namespace}))...)
		}
	}}}
}
