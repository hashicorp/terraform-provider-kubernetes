// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BackendTLSPolicyDataSource reads a namespaced BackendTLSPolicy without managing its lifecycle.
type BackendTLSPolicyDataSource struct{ clientProvider }

var _ datasource.DataSourceWithConfigure = (*BackendTLSPolicyDataSource)(nil)

// NewBackendTLSPolicyDataSource returns the factory for the kubernetes_gateway_backend_tls_policy_v1 data source.
func NewBackendTLSPolicyDataSource() datasource.DataSource { return &BackendTLSPolicyDataSource{} }

func (d *BackendTLSPolicyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_backend_tls_policy_v1"
}

func (d *BackendTLSPolicyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	resp.Diagnostics.Append(d.configure(req.ProviderData)...)
}

func (d *BackendTLSPolicyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	metadata := common.NamespacedDataSourceMetadataSchema("BackendTLSPolicy")
	metadata.NestedObject.Attributes["labels"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed labels."}
	metadata.NestedObject.Attributes["annotations"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed annotations."}
	resp.Schema = schema.Schema{
		Description: "Reads an existing namespaced Gateway API v1 BackendTLSPolicy without managing it. Requires preinstalled Gateway API CRDs.",
		Blocks:      map[string]schema.Block{"metadata": metadata},
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "BackendTLSPolicy identity in namespace/name format."},
			"spec": schema.ObjectAttribute{
				Computed: true, AttributeTypes: backendTLSPolicySpecTypes(),
				Description: "Observed BackendTLSPolicy specification, including API defaults.",
			},
			"status": schema.ObjectAttribute{
				Computed: true, AttributeTypes: backendTLSPolicyStatusTypes,
				Description: "Controller-reported BackendTLSPolicy ancestors and their conditions.",
			},
		},
	}
}

func (d *BackendTLSPolicyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model backendTLSPolicyDataModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("metadata"), &model.Metadata)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(model.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid BackendTLSPolicy lookup", "Exactly one metadata block with a name is required.")
		return
	}
	meta := &model.Metadata[0]
	if meta.Name.IsUnknown() || meta.Namespace.IsUnknown() {
		resp.Diagnostics.AddError("Unknown BackendTLSPolicy lookup", "The BackendTLSPolicy name and namespace must be known before reading.")
		return
	}
	if !meta.Namespace.IsNull() && meta.Namespace.ValueString() == "" {
		resp.Diagnostics.AddError("Invalid BackendTLSPolicy namespace", "The BackendTLSPolicy namespace must not be empty. Omit it to use default.")
		return
	}
	meta.Namespace = common.ResolveDataSourceNamespace(meta.Namespace)
	namespace, name := meta.Namespace.ValueString(), meta.Name.ValueString()
	if _, _, err := backendTLSPolicyIDParts(namespace + "/" + name); err != nil {
		resp.Diagnostics.AddError("Invalid BackendTLSPolicy lookup", err.Error())
		return
	}
	client, discover, _, diags := d.gatewayClients()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	object, err := client.BackendTLSPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if endpointErr := gatewayEndpoint(ctx, discover, "backendtlspolicies", "BackendTLSPolicy"); endpointErr != nil {
				resp.Diagnostics.AddError("BackendTLSPolicy API unavailable", endpointErr.Error())
				return
			}
		}
		resp.Diagnostics.AddError("Error reading BackendTLSPolicy", err.Error())
		return
	}
	flattened, diags := common.FlattenNamespacedMetadataFields(ctx, object.ObjectMeta)
	resp.Diagnostics.Append(diags...)
	model.Metadata = []common.NamespacedMetadataBase{flattened}
	model.ID = types.StringValue(namespace + "/" + name)
	spec, diags := flattenBackendTLSPolicySpec(ctx, object.Spec, nil)
	resp.Diagnostics.Append(diags...)
	model.Spec = &spec
	model.Status, diags = flattenBackendTLSPolicyStatus(ctx, object.Status)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
