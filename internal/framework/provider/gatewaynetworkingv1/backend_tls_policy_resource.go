// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	kvalidation "k8s.io/apimachinery/pkg/util/validation"
)

// BackendTLSPolicyResource manages a namespaced Gateway API v1 BackendTLSPolicy.
type BackendTLSPolicyResource struct{ clientProvider }

var (
	_ resource.ResourceWithConfigure      = (*BackendTLSPolicyResource)(nil)
	_ resource.ResourceWithImportState    = (*BackendTLSPolicyResource)(nil)
	_ resource.ResourceWithIdentity       = (*BackendTLSPolicyResource)(nil)
	_ resource.ResourceWithValidateConfig = (*BackendTLSPolicyResource)(nil)
)

// NewBackendTLSPolicy returns the factory for the kubernetes_gateway_backend_tls_policy_v1 resource.
func NewBackendTLSPolicy() resource.Resource { return &BackendTLSPolicyResource{} }

func (r *BackendTLSPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_backend_tls_policy_v1"
}

func (r *BackendTLSPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *BackendTLSPolicyResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a namespaced Gateway API v1 BackendTLSPolicy. Requires preinstalled Gateway API CRDs. Creation waits for API persistence, not for a controller to accept the policy.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "BackendTLSPolicy identity in namespace/name format.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": backendTLSPolicySpecSchema(),
			"status": schema.ObjectAttribute{
				Computed: true, AttributeTypes: backendTLSPolicyStatusTypes,
				Description: "Controller-reported policy ancestors and their conditions.",
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("BackendTLSPolicy", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

func (r *BackendTLSPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var specValue types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("spec"), &specValue)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !specValue.IsNull() && !specValue.IsUnknown() {
		var spec backendTLSPolicySpec
		resp.Diagnostics.Append(specValue.As(ctx, &spec, basetypes.ObjectAsOptions{})...)
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(validateBackendTLSPolicySpec(ctx, spec)...)
	}
	var metadata types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("metadata"), &metadata)...)
	if resp.Diagnostics.HasError() || metadata.IsNull() || metadata.IsUnknown() {
		return
	}
	var values []common.NamespacedMetadataModel
	resp.Diagnostics.Append(metadata.ElementsAs(ctx, &values, false)...)
	if resp.Diagnostics.HasError() || len(values) != 1 {
		return
	}
	if values[0].Name.IsNull() && values[0].GenerateName.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("metadata"), "Missing BackendTLSPolicy name", "Set metadata.name or metadata.generate_name.")
	}
	if !values[0].Namespace.IsNull() && !values[0].Namespace.IsUnknown() {
		if errors := kvalidation.IsDNS1123Label(values[0].Namespace.ValueString()); len(errors) > 0 {
			resp.Diagnostics.AddAttributeError(path.Root("metadata").AtListIndex(0).AtName("namespace"), "Invalid BackendTLSPolicy namespace", strings.Join(errors, "; "))
		}
	}
}

func (r *BackendTLSPolicyResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
	resp.IdentitySchema.Version = 0
}

func backendTLSPolicyIDParts(id string) (string, string, error) {
	return namespacedGatewayAPIIDParts(id, "BackendTLSPolicy")
}

func backendTLSPolicyIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			Name: types.StringValue(name), Kind: types.StringValue("BackendTLSPolicy"), APIVersion: types.StringValue(apiVersion),
		},
		Namespace: types.StringValue(namespace),
	}
}

func (r *BackendTLSPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" && req.Identity != nil {
		var imported common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &imported)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if imported.APIVersion.ValueString() != apiVersion || imported.Kind.ValueString() != "BackendTLSPolicy" {
			resp.Diagnostics.AddError("Invalid BackendTLSPolicy identity", "Expected api_version gateway.networking.k8s.io/v1 and kind BackendTLSPolicy.")
			return
		}
		namespace := imported.Namespace.ValueString()
		if imported.Namespace.IsNull() {
			namespace = "default"
		}
		id = namespace + "/" + imported.Name.ValueString()
	}
	if _, _, err := backendTLSPolicyIDParts(id); err != nil {
		resp.Diagnostics.AddError("Invalid BackendTLSPolicy import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
