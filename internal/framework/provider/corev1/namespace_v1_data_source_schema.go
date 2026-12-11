// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// Schema keeps metadata addressable as metadata[0]. Labels and annotations are configurable as
// well as computed. The spec list is a computed attribute so its value can remain unknown when
// the lookup is deferred.
func (d *NamespaceV1DataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		Description: "This data source provides a mechanism to query attributes of any specific namespace within a Kubernetes cluster. In Kubernetes, namespaces provide a scope for names and are intended as a way to divide cluster resources between multiple users.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true,
			},
			// A deferred data source read must leave spec unknown. A nested block would plan a
			// known empty list and conflict with finalizers returned at apply.
			"spec": schema.ListNestedAttribute{
				Description: "Spec defines the behavior of the Namespace.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"finalizers": schema.ListAttribute{
							Description: "Finalizers is an opaque list of values that must be empty to permanently remove object from storage.",
							ElementType: types.StringType,
							Computed:    true,
						},
					},
				},
			},
		},
		Blocks: map[string]schema.Block{
			// Namespace is cluster-scoped; there is no namespace attribute in its metadata.
			"metadata": common.DataSourceMetadataSchema("namespace"),
		},
	}
}
