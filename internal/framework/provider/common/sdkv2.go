// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

// ResolveSDKv2Meta defers client resolution until an RPC, after the mux has
// configured the SDKv2 provider independently.
func ResolveSDKv2Meta(getMeta func() any) (kubernetes.KubeClientsets, kubernetes.MetadataFilters, diag.Diagnostics) {
	var diags diag.Diagnostics
	if getMeta == nil {
		diags.AddError("Provider not configured",
			"The SDKv2 provider metadata is unavailable. This is a bug in the provider.")
		return nil, nil, diags
	}
	meta := getMeta()
	clients, ok := meta.(kubernetes.KubeClientsets)
	if !ok {
		diags.AddError("Unexpected provider data",
			fmt.Sprintf("Expected kubernetes.KubeClientsets, got %T. This is a bug in the provider.", meta))
		return nil, nil, diags
	}
	filters, ok := meta.(kubernetes.MetadataFilters)
	if !ok {
		diags.AddError("Unexpected provider data",
			fmt.Sprintf("Expected kubernetes.MetadataFilters, got %T. This is a bug in the provider.", meta))
		return nil, nil, diags
	}
	return clients, filters, diags
}

// SDKv2MapToFramework preserves the distinction between absent and empty maps.
func SDKv2MapToFramework(ctx context.Context, m map[string]string) (types.Map, diag.Diagnostics) {
	if m == nil {
		return types.MapNull(types.StringType), nil
	}
	return types.MapValueFrom(ctx, types.StringType, m)
}

// SDKv2NamespacedMetadataToFramework converts one metadata element of SDKv2 state, as read by a
// MoveState from the deprecated resource, into the framework model. Absent and empty label and
// annotation maps stay distinct. SDKv2 stores an unset generate_name as "", which becomes null:
// left as "", a plan with -refresh=false compares "" against null and RequiresReplace recreates
// the object.
func SDKv2NamespacedMetadataToFramework(ctx context.Context, m SDKv2NamespacedMetadataV0) (NamespacedMetadataModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	meta := NamespacedMetadataModel{
		MetadataModel: MetadataModel{
			MetadataBase: MetadataBase{
				Name:            types.StringValue(m.Name),
				Generation:      types.Int64Value(m.Generation),
				ResourceVersion: types.StringValue(m.ResourceVersion),
				UID:             types.StringValue(m.UID),
			},
			GenerateName: types.StringNull(),
		},
		Namespace: types.StringValue(m.Namespace),
	}
	if m.GenerateName != "" {
		meta.GenerateName = types.StringValue(m.GenerateName)
	}

	var d diag.Diagnostics
	meta.Labels, d = SDKv2MapToFramework(ctx, m.Labels)
	diags.Append(d...)
	meta.Annotations, d = SDKv2MapToFramework(ctx, m.Annotations)
	diags.Append(d...)
	return meta, diags
}
