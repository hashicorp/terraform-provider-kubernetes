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

// ListenerSetDataSource reads a namespaced ListenerSet without managing its lifecycle.
type ListenerSetDataSource struct{ clientProvider }

type listenerSetDataModel struct {
	ID       types.String                    `tfsdk:"id"`
	Metadata []common.NamespacedMetadataBase `tfsdk:"metadata"`
	Spec     *listenerSetSpec                `tfsdk:"spec"`
	Status   types.Object                    `tfsdk:"status"`
}

var _ datasource.DataSourceWithConfigure = (*ListenerSetDataSource)(nil)

// NewListenerSetDataSource returns the factory for the kubernetes_gateway_listener_set_v1
// data source.
func NewListenerSetDataSource() datasource.DataSource { return &ListenerSetDataSource{} }

// Metadata implements [datasource.DataSource] so lookups use the same v1 type
// suffix as the managed resource.
func (d *ListenerSetDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gateway_listener_set_v1"
}

// Configure implements [datasource.DataSourceWithConfigure] and defers client
// resolution until Read runs.
func (d *ListenerSetDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	resp.Diagnostics.Append(d.configure(req.ProviderData)...)
}

// Schema implements [datasource.DataSource]. Lookup metadata is input; spec
// and status are computed so reads do not imply ownership.
func (d *ListenerSetDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	metadata := common.NamespacedDataSourceMetadataSchema("ListenerSet")
	metadata.NestedObject.Attributes["labels"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed labels."}
	metadata.NestedObject.Attributes["annotations"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "All observed annotations."}
	resp.Schema = schema.Schema{
		Description: "Reads an existing namespaced Gateway API v1 ListenerSet without managing it. Requires preinstalled Gateway API CRDs.",
		Blocks:      map[string]schema.Block{"metadata": metadata},
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "ListenerSet identity in namespace/name format."},
			"spec": schema.ObjectAttribute{
				Computed: true, AttributeTypes: listenerSetSpecSchema().GetType().(types.ObjectType).AttrTypes,
				Description: "Observed ListenerSet specification, including API defaults.",
			},
			"status": schema.ObjectAttribute{Computed: true, AttributeTypes: listenerSetStatusTypes, Description: "Controller-reported ListenerSet status."},
		},
	}
}

// Read implements [datasource.DataSource]. It resolves an omitted namespace to
// default; after NotFound, discovery distinguishes an absent object from an
// unavailable Gateway API endpoint.
func (d *ListenerSetDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model listenerSetDataModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("metadata"), &model.Metadata)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(model.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid ListenerSet lookup", "Exactly one metadata block with a name is required.")
		return
	}
	meta := &model.Metadata[0]
	if meta.Name.IsUnknown() || meta.Namespace.IsUnknown() {
		resp.Diagnostics.AddError("Unknown ListenerSet lookup", "The ListenerSet name and namespace must be known before reading.")
		return
	}
	if !meta.Namespace.IsNull() && meta.Namespace.ValueString() == "" {
		resp.Diagnostics.AddError("Invalid ListenerSet namespace", "The ListenerSet namespace must not be empty. Omit it to use default.")
		return
	}
	meta.Namespace = common.ResolveDataSourceNamespace(meta.Namespace)
	namespace, name := meta.Namespace.ValueString(), meta.Name.ValueString()
	if _, _, err := listenerSetIDParts(namespace + "/" + name); err != nil {
		resp.Diagnostics.AddError("Invalid ListenerSet lookup", err.Error())
		return
	}
	client, discover, _, diags := d.gatewayClients()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	object, err := client.ListenerSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if endpointErr := gatewayEndpoint(ctx, discover, "listenersets", "ListenerSet"); endpointErr != nil {
				resp.Diagnostics.AddError("ListenerSet API unavailable", endpointErr.Error())
				return
			}
		}
		resp.Diagnostics.AddError("Error reading ListenerSet", err.Error())
		return
	}
	flattened, diags := common.FlattenNamespacedMetadataFields(ctx, object.ObjectMeta)
	resp.Diagnostics.Append(diags...)
	model.Metadata = []common.NamespacedMetadataBase{flattened}
	model.ID = types.StringValue(namespace + "/" + name)
	spec, diags := flattenListenerSetSpec(ctx, object.Spec, nil)
	resp.Diagnostics.Append(diags...)
	model.Spec = &spec
	model.Status, diags = flattenListenerSetStatus(ctx, object.Status)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
