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

// ReferenceGrantDataSource reads an existing namespaced Gateway API v1
// ReferenceGrant without managing its permissions.
type ReferenceGrantDataSource struct{ clientProvider }

// referenceGrantDataModel stores the lookup key and observed object values.
type referenceGrantDataModel struct {
	ID       types.String                    `tfsdk:"id"`
	Metadata []common.NamespacedMetadataBase `tfsdk:"metadata"`
	Spec     *referenceGrantSpec             `tfsdk:"spec"`
}

var _ datasource.DataSourceWithConfigure = (*ReferenceGrantDataSource)(nil)

// NewReferenceGrantDataSource constructs the registered Gateway API v1
// ReferenceGrant data source.
func NewReferenceGrantDataSource() datasource.DataSource { return &ReferenceGrantDataSource{} }

// Metadata uses the resource's type name in the separate data-source registry.
func (d *ReferenceGrantDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_reference_grant_v1"
}

// Configure shares provider authentication without creating a separate client
// configuration.
func (d *ReferenceGrantDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	resp.Diagnostics.Append(d.configure(req.ProviderData)...)
}

// Schema reuses the resource permission types; labels and annotations are
// computed because the data source manages no metadata.
func (d *ReferenceGrantDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	metadata := common.NamespacedDataSourceMetadataSchema("ReferenceGrant")
	metadata.NestedObject.Attributes["labels"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed labels."}
	metadata.NestedObject.Attributes["annotations"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed annotations."}
	resp.Schema = schema.Schema{
		Description: "Reads an existing Gateway API v1 ReferenceGrant without managing its permissions. Requires preinstalled CRDs.",
		Blocks:      map[string]schema.Block{"metadata": metadata},
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "ReferenceGrant identity in namespace/name format."},
			"spec": schema.ObjectAttribute{
				Computed: true, AttributeTypes: referenceGrantSpecSchema().GetType().(types.ObjectType).AttrTypes,
				Description: "Observed permission lists. An omitted target name permits all objects of the given group and kind in the grant's namespace.",
			},
		},
	}
}

// Read returns the requested grant as observed state. A NotFound error triggers
// discovery so a missing CRD is distinguished from a missing grant.
func (d *ReferenceGrantDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model referenceGrantDataModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("metadata"), &model.Metadata)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(model.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid ReferenceGrant lookup", "Exactly one metadata block with a name is required.")
		return
	}
	meta := &model.Metadata[0]
	if meta.Name.IsUnknown() || meta.Namespace.IsUnknown() {
		resp.Diagnostics.AddError("Unknown ReferenceGrant lookup", "The name and namespace must be known before reading.")
		return
	}
	if !meta.Namespace.IsNull() && meta.Namespace.ValueString() == "" {
		resp.Diagnostics.AddError("Invalid ReferenceGrant namespace", "The namespace must not be empty. Omit it to use default.")
		return
	}
	meta.Namespace = common.ResolveDataSourceNamespace(meta.Namespace)
	namespace, name := meta.Namespace.ValueString(), meta.Name.ValueString()
	if _, _, err := namespacedGatewayAPIIDParts(namespace+"/"+name, "ReferenceGrant"); err != nil {
		resp.Diagnostics.AddError("Invalid ReferenceGrant lookup", err.Error())
		return
	}
	client, discover, _, diags := d.gatewayClients()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	object, err := client.ReferenceGrants(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if endpointErr := gatewayEndpoint(ctx, discover, "referencegrants", "ReferenceGrant"); endpointErr != nil {
				resp.Diagnostics.AddError("ReferenceGrant API unavailable", endpointErr.Error())
				return
			}
		}
		resp.Diagnostics.AddError("Error reading ReferenceGrant", err.Error())
		return
	}
	metadata, diags := common.FlattenNamespacedMetadataFields(ctx, object.ObjectMeta)
	resp.Diagnostics.Append(diags...)
	model.Metadata = []common.NamespacedMetadataBase{metadata}
	model.ID = types.StringValue(namespace + "/" + name)
	model.Spec, diags = flattenReferenceGrantSpec(ctx, object.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
