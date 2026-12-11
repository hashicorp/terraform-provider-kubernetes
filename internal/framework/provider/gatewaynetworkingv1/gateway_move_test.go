// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"strings"
	"testing"

	frameworkpath "github.com/hashicorp/terraform-plugin-framework/path"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/gatewaynetworkingv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

func TestGatewayBeta1MoveState(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name         string
		newResource  func() frameworkresource.Resource
		oldType      string
		stateJSON    string
		expectedKind string
	}{
		{
			name:         "HTTPRoute",
			newResource:  gatewaynetworkingv1.NewHTTPRoute,
			oldType:      "kubernetes_http_route_v1",
			stateJSON:    `{"id":"ns1/obj1","metadata":[{"name":"obj1","namespace":"ns1","uid":"uid-1"}],"spec":{"parent_refs":[],"hostnames":[],"rules":[]}}`,
			expectedKind: "HTTPRoute",
		},
		{
			name:         "ReferenceGrant",
			newResource:  gatewaynetworkingv1.NewReferenceGrant,
			oldType:      "kubernetes_reference_grant_v1",
			stateJSON:    `{"id":"ns1/obj1","metadata":[{"name":"obj1","namespace":"ns1","uid":"uid-1"}],"spec":{"from":[{"group":"gateway.networking.k8s.io","kind":"Gateway","namespace":"ns1"}],"to":[{"group":"","kind":"Secret"}]}}`,
			expectedKind: "ReferenceGrant",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			managed := tc.newResource()
			var schemaResponse frameworkresource.SchemaResponse
			managed.Schema(ctx, frameworkresource.SchemaRequest{}, &schemaResponse)

			identityResource := managed.(frameworkresource.ResourceWithIdentity)
			var identitySchemaResponse frameworkresource.IdentitySchemaResponse
			identityResource.IdentitySchema(ctx, frameworkresource.IdentitySchemaRequest{}, &identitySchemaResponse)
			identitySchema := identitySchemaResponse.IdentitySchema

			movers := managed.(frameworkresource.ResourceWithMoveState).MoveState(ctx)
			if len(movers) != 1 {
				t.Fatalf("MoveState returned %d movers, want 1", len(movers))
			}

			newResponse := func() frameworkresource.MoveStateResponse {
				return frameworkresource.MoveStateResponse{
					TargetState: tfsdk.State{
						Schema: schemaResponse.Schema,
						Raw:    tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(ctx), nil),
					},
					TargetIdentity: &tfsdk.ResourceIdentity{
						Schema: identitySchema,
						Raw:    tftypes.NewValue(identitySchema.Type().TerraformType(ctx), nil),
					},
				}
			}

			t.Run("moves beta1 state", func(t *testing.T) {
				response := newResponse()
				movers[0].StateMover(ctx, frameworkresource.MoveStateRequest{
					SourceTypeName:        tc.oldType,
					SourceSchemaVersion:   0,
					SourceProviderAddress: "registry.terraform.io/hashicorp/kubernetes",
					SourceRawState:        &tfprotov6.RawState{JSON: []byte(tc.stateJSON)},
				}, &response)
				if response.Diagnostics.HasError() {
					t.Fatal(response.Diagnostics)
				}
				if response.TargetState.Raw.IsNull() {
					t.Fatal("target state is null")
				}

				var id types.String
				response.Diagnostics.Append(response.TargetState.GetAttribute(ctx, frameworkpath.Root("id"), &id)...)
				var metadata types.List
				response.Diagnostics.Append(response.TargetState.GetAttribute(ctx, frameworkpath.Root("metadata"), &metadata)...)
				if response.Diagnostics.HasError() {
					t.Fatal(response.Diagnostics)
				}
				var metadataValues []common.NamespacedMetadataModel
				response.Diagnostics.Append(metadata.ElementsAs(ctx, &metadataValues, false)...)
				if response.Diagnostics.HasError() {
					t.Fatal(response.Diagnostics)
				}
				if id.ValueString() != "ns1/obj1" {
					t.Fatalf("state id = %q, want %q", id.ValueString(), "ns1/obj1")
				}
				if len(metadataValues) != 1 || metadataValues[0].Name.ValueString() != "obj1" {
					t.Fatalf("state metadata = %#v, want one block named obj1", metadataValues)
				}

				var identity common.NamespacedResourceIdentity
				response.Diagnostics.Append(response.TargetIdentity.Get(ctx, &identity)...)
				if response.Diagnostics.HasError() {
					t.Fatal(response.Diagnostics)
				}
				if identity.Namespace.ValueString() != "ns1" || identity.Name.ValueString() != "obj1" ||
					identity.Kind.ValueString() != tc.expectedKind || identity.APIVersion.ValueString() != "gateway.networking.k8s.io/v1" {
					t.Fatalf("target identity = %#v", identity)
				}
			})

			for _, negative := range []struct {
				name                  string
				sourceTypeName        string
				sourceProviderAddress string
				sourceSchemaVersion   int64
			}{
				{name: "another type name", sourceTypeName: "kubernetes_gateway_tls_route_v1"},
				{name: "another provider namespace", sourceProviderAddress: "registry.terraform.io/example/kubernetes"},
				{name: "unsupported schema version", sourceSchemaVersion: 1},
			} {
				t.Run(negative.name, func(t *testing.T) {
					sourceTypeName := negative.sourceTypeName
					if sourceTypeName == "" {
						sourceTypeName = tc.oldType
					}
					providerAddress := negative.sourceProviderAddress
					if providerAddress == "" {
						providerAddress = "registry.terraform.io/hashicorp/kubernetes"
					}
					response := newResponse()
					movers[0].StateMover(ctx, frameworkresource.MoveStateRequest{
						SourceTypeName:        sourceTypeName,
						SourceSchemaVersion:   negative.sourceSchemaVersion,
						SourceProviderAddress: providerAddress,
						SourceRawState:        &tfprotov6.RawState{JSON: []byte(tc.stateJSON)},
					}, &response)
					if response.Diagnostics.HasError() {
						t.Fatal(response.Diagnostics)
					}
					if !response.TargetState.Raw.IsNull() || !response.TargetIdentity.Raw.IsNull() {
						t.Fatal("mismatched source unexpectedly set target state or identity")
					}
				})
			}
		})
	}
}

func TestAccHTTPRouteV1_moveFromBeta1(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-move")
	config := httpRouteResourceConfig(name, "default", httpRouteMinimalSpec())
	testCase, client := testAccHTTPRouteResourceTestCase(t)
	// Each step names its own provider, so the TestCase must not set one.
	factories := testCase.ProtoV6ProviderFactories
	testCase.ProtoV6ProviderFactories = nil
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_http_route_v1",
		func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
			_, err := conn.GatewayV1().HTTPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
			return err
		})
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{
		tfversion.SkipBelow(tfversion.Version1_8_0),
	}
	testCase.Steps = []resource.TestStep{
		{
			ExternalProviders: kubetest.ReleasedProvider("4.0.0-beta1"),
			Config:            strings.ReplaceAll(config, "kubernetes_gateway_http_route_v1", "kubernetes_http_route_v1"),
		},
		{
			ProtoV6ProviderFactories: factories,
			Config: config + `
moved {
  from = kubernetes_http_route_v1.test
  to   = kubernetes_gateway_http_route_v1.test
}
`,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

func TestAccReferenceGrantV1_moveFromBeta1(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-reference-grant-move")
	config := referenceGrantResourceConfig(name, "default", "")
	testCase, client := testAccReferenceGrantTestCase(t)
	// Each step names its own provider, so the TestCase must not set one.
	factories := testCase.ProtoV6ProviderFactories
	testCase.ProtoV6ProviderFactories = nil
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_reference_grant_v1",
		func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
			_, err := conn.GatewayV1().ReferenceGrants(namespace).Get(ctx, name, metav1.GetOptions{})
			return err
		})
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{
		tfversion.SkipBelow(tfversion.Version1_8_0),
	}
	testCase.Steps = []resource.TestStep{
		{
			ExternalProviders: kubetest.ReleasedProvider("4.0.0-beta1"),
			Config:            strings.ReplaceAll(config, "kubernetes_gateway_reference_grant_v1", "kubernetes_reference_grant_v1"),
		},
		{
			ProtoV6ProviderFactories: factories,
			Config: config + `
moved {
  from = kubernetes_reference_grant_v1.test
  to   = kubernetes_gateway_reference_grant_v1.test
}
`,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}
