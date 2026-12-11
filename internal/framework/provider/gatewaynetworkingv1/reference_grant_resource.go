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
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	kvalidation "k8s.io/apimachinery/pkg/util/validation"
)

// ReferenceGrantResource manages permissions in a namespaced Gateway API v1
// ReferenceGrant.
type ReferenceGrantResource struct{ clientProvider }

var (
	_ resource.ResourceWithConfigure      = (*ReferenceGrantResource)(nil)
	_ resource.ResourceWithImportState    = (*ReferenceGrantResource)(nil)
	_ resource.ResourceWithIdentity       = (*ReferenceGrantResource)(nil)
	_ resource.ResourceWithValidateConfig = (*ReferenceGrantResource)(nil)
	_ resource.ResourceWithMoveState      = (*ReferenceGrantResource)(nil)
)

// NewReferenceGrant constructs the resource registered as
// kubernetes_gateway_reference_grant_v1.
func NewReferenceGrant() resource.Resource { return &ReferenceGrantResource{} }

// Metadata names the Terraform resource type, not the Kubernetes object.
func (r *ReferenceGrantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_reference_grant_v1"
}

// Configure retains the shared provider callback; API clients are resolved
// when an operation runs.
func (r *ReferenceGrantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

// Schema combines namespaced metadata with mutable permissions; ReferenceGrant
// has no status.
func (r *ReferenceGrantResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Gateway API v1 ReferenceGrant authorizing supported cross-namespace references into its namespace. Requires preinstalled CRDs. Does not wait for controller reconciliation.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "ReferenceGrant identity in namespace/name format.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": referenceGrantSpecSchema(),
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("ReferenceGrant", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

// ValidateConfig checks known metadata without rejecting values that may
// resolve during apply.
func (r *ReferenceGrantResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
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
		resp.Diagnostics.AddAttributeError(path.Root("metadata"), "Missing ReferenceGrant name", "Set metadata.name or metadata.generate_name.")
	}
	if !values[0].Namespace.IsNull() && !values[0].Namespace.IsUnknown() {
		if errors := kvalidation.IsDNS1123Label(values[0].Namespace.ValueString()); len(errors) > 0 {
			resp.Diagnostics.AddAttributeError(path.Root("metadata").AtListIndex(0).AtName("namespace"), "Invalid ReferenceGrant namespace", strings.Join(errors, "; "))
		}
	}
}

// IdentitySchema starts at version zero because this resource is new, not a
// state migration.
func (r *ReferenceGrantResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
	resp.IdentitySchema.Version = 0
}

// referenceGrantIdentity builds the v1 identity from the object namespace and
// name, including the API kind and version.
func referenceGrantIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			Name: types.StringValue(name), Kind: types.StringValue("ReferenceGrant"), APIVersion: types.StringValue(apiVersion),
		},
		Namespace: types.StringValue(namespace),
	}
}

// ImportState accepts namespace/name IDs or a v1 identity; an identity without
// namespace uses default. The subsequent Read fills metadata and permissions.
func (r *ReferenceGrantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" && req.Identity != nil {
		var imported common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &imported)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if imported.APIVersion.ValueString() != apiVersion || imported.Kind.ValueString() != "ReferenceGrant" {
			resp.Diagnostics.AddError("Invalid ReferenceGrant identity", "Expected api_version gateway.networking.k8s.io/v1 and kind ReferenceGrant.")
			return
		}
		namespace := imported.Namespace.ValueString()
		if imported.Namespace.IsNull() {
			namespace = "default"
		}
		id = namespace + "/" + imported.Name.ValueString()
	}
	if _, _, err := namespacedGatewayAPIIDParts(id, "ReferenceGrant"); err != nil {
		resp.Diagnostics.AddError("Invalid ReferenceGrant import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
