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

// ListenerSetResource manages a namespaced Gateway API v1 ListenerSet; the controller
// writes its status.
type ListenerSetResource struct{ clientProvider }

var (
	_ resource.ResourceWithConfigure      = (*ListenerSetResource)(nil)
	_ resource.ResourceWithImportState    = (*ListenerSetResource)(nil)
	_ resource.ResourceWithIdentity       = (*ListenerSetResource)(nil)
	_ resource.ResourceWithValidateConfig = (*ListenerSetResource)(nil)
)

// NewListenerSet returns the factory for the kubernetes_gateway_listener_set_v1 resource.
func NewListenerSet() resource.Resource { return &ListenerSetResource{} }

// Metadata implements [resource.Resource] with the versioned ListenerSet type name.
func (r *ListenerSetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_listener_set_v1"
}

// Configure implements [resource.ResourceWithConfigure] and defers client
// resolution until an operation runs.
func (r *ListenerSetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

// Schema implements [resource.Resource]. The spec is desired input, while
// controller status is computed; timeouts bound API calls.
func (r *ListenerSetResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a namespaced Gateway API v1 ListenerSet. Requires preinstalled Gateway API CRDs. Creation waits for API persistence, not controller readiness. A controller may provision external infrastructure.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "ListenerSet identity in namespace/name format.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"spec": listenerSetSpecSchema(),
			"status": schema.ObjectAttribute{
				Computed: true, AttributeTypes: listenerSetStatusTypes,
				Description: "Controller-reported conditions and per-listener status.",
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("ListenerSet", true),
			"timeouts": timeouts.BlockAll(ctx),
		},
	}
}

// ValidateConfig implements [resource.ResourceWithValidateConfig]. It checks
// cross-field rules and metadata name/namespace before client operations.
func (r *ListenerSetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var specValue types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("spec"), &specValue)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !specValue.IsNull() && !specValue.IsUnknown() {
		var spec listenerSetSpec
		resp.Diagnostics.Append(specValue.As(ctx, &spec, basetypes.ObjectAsOptions{})...)
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(validateListenerSetSpec(ctx, spec)...)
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
		resp.Diagnostics.AddAttributeError(path.Root("metadata"), "Missing ListenerSet name", "Set metadata.name or metadata.generate_name.")
	}
	if !values[0].Namespace.IsNull() && !values[0].Namespace.IsUnknown() {
		if errors := kvalidation.IsDNS1123Label(values[0].Namespace.ValueString()); len(errors) > 0 {
			resp.Diagnostics.AddAttributeError(path.Root("metadata").AtListIndex(0).AtName("namespace"), "Invalid ListenerSet namespace", strings.Join(errors, "; "))
		}
	}
}

// IdentitySchema implements [resource.ResourceWithIdentity] using the shared
// namespace/name shape. Version 0 is sufficient because this resource has no
// earlier identity format to upgrade.
func (r *ListenerSetResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
	resp.IdentitySchema.Version = 0
}

// listenerSetIDParts validates the namespace/name ID before any namespaced API
// request.
func listenerSetIDParts(id string) (string, string, error) {
	return namespacedGatewayAPIIDParts(id, "ListenerSet")
}

// listenerSetIdentity records the API version, kind, name and namespace needed to
// identify or re-import this ListenerSet.
func listenerSetIdentity(namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			Name: types.StringValue(name), Kind: types.StringValue("ListenerSet"), APIVersion: types.StringValue(apiVersion),
		},
		Namespace: types.StringValue(namespace),
	}
}

// ImportState implements [resource.ResourceWithImportState]. It accepts a
// namespace/name ID or a v1 ListenerSet identity; an omitted identity namespace
// resolves to default before the ID is validated.
func (r *ListenerSetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if id == "" && req.Identity != nil {
		var imported common.NamespacedResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &imported)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if imported.APIVersion.ValueString() != apiVersion || imported.Kind.ValueString() != "ListenerSet" {
			resp.Diagnostics.AddError("Invalid ListenerSet identity", "Expected api_version gateway.networking.k8s.io/v1 and kind ListenerSet.")
			return
		}
		namespace := imported.Namespace.ValueString()
		if imported.Namespace.IsNull() {
			namespace = "default"
		}
		id = namespace + "/" + imported.Name.ValueString()
	}
	if _, _, err := listenerSetIDParts(id); err != nil {
		resp.Diagnostics.AddError("Invalid ListenerSet import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
