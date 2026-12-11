// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// Compile-time checks: AllNamespacesDataSource must satisfy both interfaces.
var (
	_ datasource.DataSource              = (*AllNamespacesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*AllNamespacesDataSource)(nil)
)

// AllNamespacesDataSource is the framework implementation of the
// kubernetes_all_namespaces data source.
type AllNamespacesDataSource struct {
	// Resolve the configured Kubernetes clients when the data source is read.
	SDKv2Meta func() any
}

// NewAllNamespacesDataSource is the constructor registered in provider.go.
func NewAllNamespacesDataSource() datasource.DataSource {
	return &AllNamespacesDataSource{}
}

func (d *AllNamespacesDataSource) Metadata(
	_ context.Context,
	req datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_all_namespaces"
}

func (d *AllNamespacesDataSource) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse,
) {
	if req.ProviderData == nil {
		return
	}
	d.SDKv2Meta = req.ProviderData.(func() any)
}
