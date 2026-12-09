// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// gatewayMoveState moves Gateway API state types released in v4.0.0-beta1,
// before all Gateway API types used the kubernetes_gateway_ prefix. The schema
// did not change, so state moves as stored.
func gatewayMoveState(targetSchema schema.Schema, sourceTypeName string, identity func(namespace, name string) common.NamespacedResourceIdentity) []resource.StateMover {
	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if req.SourceTypeName != sourceTypeName ||
				req.SourceSchemaVersion != 0 ||
				!strings.HasSuffix(req.SourceProviderAddress, "/hashicorp/kubernetes") {
				return
			}

			var namespace, name string
			converted, err := common.DecodeLegacyState(ctx, req.SourceRawState, targetSchema, func(values map[string]any) error {
				var err error
				namespace, name, err = common.LegacyStateName(values)
				return err
			})
			if err != nil {
				resp.Diagnostics.AddError("Unable to move "+sourceTypeName+" state", err.Error())
				return
			}

			resp.TargetState.Raw = converted
			if resp.TargetIdentity != nil {
				resp.Diagnostics.Append(resp.TargetIdentity.Set(ctx, identity(namespace, name))...)
			}
		},
	}}
}

// MoveState supports moved blocks from the v4.0.0-beta1 HTTPRoute type name.
func (r *HTTPRouteResource) MoveState(ctx context.Context) []resource.StateMover {
	var schemaResponse resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	return gatewayMoveState(schemaResponse.Schema, "kubernetes_http_route_v1", httpRouteIdentity)
}

// MoveState supports moved blocks from the v4.0.0-beta1 ReferenceGrant type name.
func (r *ReferenceGrantResource) MoveState(ctx context.Context) []resource.StateMover {
	var schemaResponse resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	return gatewayMoveState(schemaResponse.Schema, "kubernetes_reference_grant_v1", referenceGrantIdentity)
}
