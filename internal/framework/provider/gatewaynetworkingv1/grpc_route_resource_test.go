// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

const grpcRouteResourceName = "kubernetes_gateway_grpc_route_v1.test"

// grpcRouteMinimalRules is one rule with a method match, a header match and a
// Service backend whose API defaults are observable.
const grpcRouteMinimalRules = `
rules = [{
  matches = [{
    method  = { service = "echo.v1.Echo", method = "Ping" }
    headers = [{ name = "x-tenant", value = "acme" }]
  }]
  backend_refs = [{ name = "echo", port = 9000 }]
}]
`

// TestAccGRPCRouteV1_lifecycle attaches a GRPCRoute to a managed Gateway and
// imports it. It then adds a hostname, filters and weighted backends in place,
// and removes them in place again. Each apply is checked against the live
// object, with the same UID and an empty follow-up plan.
func TestAccGRPCRouteV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-grpc-route")
	namespace := "default"
	dataSourceName := "data.kubernetes_gateway_grpc_route_v1.test"
	testCase, client := testAccGRPCRouteTestCase(t)
	baseConfig := grpcRouteConfig(name, namespace, grpcRouteMinimalRules)
	updatedConfig := grpcRouteConfig(name, namespace, `
hostnames = ["grpc.example.test"]
rules = [{
  name = "echo"
  matches = [
    { method = { service = "echo.v1.Echo", method = "Ping" }, headers = [{ name = "x-tenant", value = "acme" }] },
    { method = { type = "RegularExpression", service = "echo\\.v[0-9]+\\..*" } },
  ]
  filters = [
    { type = "RequestHeaderModifier", request_header_modifier = { set = [{ name = "x-route", value = "grpc" }], remove = ["x-debug"] } },
    { type = "ResponseHeaderModifier", response_header_modifier = { add = [{ name = "x-served-by", value = "echo" }] } },
    { type = "RequestMirror", request_mirror = { backend_ref = { name = "shadow", port = 9000 }, percent = 10 } },
    { type = "ExtensionRef", extension_ref = { group = "example.com", kind = "GRPCFilter", name = "settings" } },
  ]
  backend_refs = [
    { name = "echo", port = 9000, weight = 90 },
    { name = "echo-canary", port = 9000, weight = 10, filters = [
      { type = "RequestHeaderModifier", request_header_modifier = { add = [{ name = "x-canary", value = "true" }] } },
    ] },
  ]
}]
`)
	parentRefs := fmt.Sprintf(`"parentRefs":[{"group":"gateway.networking.k8s.io","kind":"Gateway","name":%q,"sectionName":"http"}]`, name)
	exactMatch := `{"method":{"type":"Exact","service":"echo.v1.Echo","method":"Ping"},"headers":[{"type":"Exact","name":"x-tenant","value":"acme"}]}`
	checkBase := testAccGRPCRouteSpec(client, namespace, name, `{`+parentRefs+`,"rules":[{
		"matches":[`+exactMatch+`],
		"backendRefs":[{"group":"","kind":"Service","name":"echo","port":9000,"weight":1}]}]}`)
	checkUpdated := testAccGRPCRouteSpec(client, namespace, name, `{`+parentRefs+`,"hostnames":["grpc.example.test"],"rules":[{
		"name":"echo",
		"matches":[`+exactMatch+`,{"method":{"type":"RegularExpression","service":"echo\\.v[0-9]+\\..*"}}],
		"filters":[
			{"type":"RequestHeaderModifier","requestHeaderModifier":{"set":[{"name":"x-route","value":"grpc"}],"remove":["x-debug"]}},
			{"type":"ResponseHeaderModifier","responseHeaderModifier":{"add":[{"name":"x-served-by","value":"echo"}]}},
			{"type":"RequestMirror","requestMirror":{"backendRef":{"group":"","kind":"Service","name":"shadow","port":9000},"percent":10}},
			{"type":"ExtensionRef","extensionRef":{"group":"example.com","kind":"GRPCFilter","name":"settings"}}],
		"backendRefs":[
			{"group":"","kind":"Service","name":"echo","port":9000,"weight":90},
			{"group":"","kind":"Service","name":"echo-canary","port":9000,"weight":10,"filters":[
				{"type":"RequestHeaderModifier","requestHeaderModifier":{"add":[{"name":"x-canary","value":"true"}]}}]}]}]}`)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	rule := tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0)
	inPlace := func(check resource.TestCheckFunc, config string) resource.TestStep {
		return resource.TestStep{
			Config: config, Check: check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(grpcRouteResourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(grpcRouteResourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		}
	}
	testCase.Steps = []resource.TestStep{
		{
			Config: baseConfig,
			Check: resource.ComposeAggregateTestCheckFunc(
				checkBase,
				resource.TestCheckResourceAttr(grpcRouteResourceName, "id", namespace+"/"+name),
				resource.TestCheckResourceAttrPair(grpcRouteResourceName, "metadata.0.uid", dataSourceName, "metadata.0.uid"),
				resource.TestCheckResourceAttrPair(grpcRouteResourceName, "spec.rules.0.matches.0.method.service", dataSourceName, "spec.rules.0.matches.0.method.service"),
				resource.TestCheckResourceAttrPair(grpcRouteResourceName, "spec.rules.0.backend_refs.0.port", dataSourceName, "spec.rules.0.backend_refs.0.port"),
			),
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(grpcRouteResourceName, uidPath),
				statecheck.ExpectKnownValue(grpcRouteResourceName, rule.AtMapKey("matches").AtSliceIndex(0).AtMapKey("method").AtMapKey("type"), knownvalue.StringExact("Exact")),
				statecheck.ExpectKnownValue(grpcRouteResourceName, rule.AtMapKey("matches").AtSliceIndex(0).AtMapKey("headers").AtSliceIndex(0).AtMapKey("type"), knownvalue.StringExact("Exact")),
				statecheck.ExpectKnownValue(grpcRouteResourceName, rule.AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("weight"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue(grpcRouteResourceName, rule.AtMapKey("filters"), knownvalue.Null()),
				statecheck.ExpectKnownValue(grpcRouteResourceName, tfjsonpath.New("spec").AtMapKey("hostnames"), knownvalue.Null()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{ResourceName: grpcRouteResourceName, ImportState: true, ImportStateVerify: true},
		inPlace(checkUpdated, updatedConfig),
		inPlace(checkBase, baseConfig),
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGRPCRouteV1_identity verifies namespaced identity values and import by
// identity, followed by a plan with no changes.
func TestAccGRPCRouteV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-grpc-route-identity")
	namespace := "default"
	testCase, _ := testAccGRPCRouteTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := grpcRouteResourceConfig(name, namespace, fmt.Sprintf("parent_refs = [{ name = %q }]", httpRouteUnattachedGateway)+grpcRouteMinimalRules)
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(grpcRouteResourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("GRPCRoute"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: grpcRouteResourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGRPCRouteV1_invalidConfig proves the GRPCRoute method match rules,
// and one shared backend rule, are reported during planning. HTTPRoute covers
// the other shared rules.
func TestAccGRPCRouteV1_invalidConfig(t *testing.T) {
	for _, scenario := range []struct {
		name, rule, message string
	}{
		{"emptyMethodMatch", `matches = [{ method = {} }]`, `Missing\s+GRPCRoute\s+method\s+match`},
		{"invalidExactService", `matches = [{ method = { service = "echo/v1" } }]`, `Invalid\s+GRPCRoute\s+service`},
		{"invalidExactMethod", `matches = [{ method = { type = "Exact", method = "Ping.*" } }]`, `Invalid\s+GRPCRoute\s+method`},
		{"httpOnlyFilterType", `filters = [{ type = "URLRewrite" }]`, `value\s+must\s+be\s+one\s+of`},
		{"missingBackendPort", `backend_refs = [{ name = "echo" }]`, `Missing\s+GRPCRoute\s+backend\s+port`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-grpc-route-invalid")
			testCase, _ := testAccGRPCRouteTestCase(t)
			testCase.Steps = []resource.TestStep{{
				Config:   grpcRouteResourceConfig(name, "default", fmt.Sprintf("rules = [{ %s }]", scenario.rule)),
				PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// testAccGRPCRouteTestCase extends the Gateway TestCase destroy check to
// verify each managed GRPCRoute is absent from the API. PreCheck also needs
// the cluster to serve grpcroutes; see testAccPreCheckGatewayAPI.
func testAccGRPCRouteTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		precheckShared()
		testAccPreCheckGatewayAPI(t, "grpcroutes")
	}
	checkShared := testCase.CheckDestroy
	testCase.CheckDestroy = func(state *terraform.State) error {
		if err := checkShared(state); err != nil {
			return err
		}
		for address, rs := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || rs.Type != "kubernetes_gateway_grpc_route_v1" {
				continue
			}
			namespace, name, _ := strings.Cut(rs.Primary.ID, "/")
			conn, err := client()
			if err != nil {
				return err
			}
			_, err = conn.GatewayV1().GRPCRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			return fmt.Errorf("%s %s still exists", rs.Type, rs.Primary.ID)
		}
		return nil
	}
	return testCase, client
}

// testAccGRPCRouteSpec compares the live spec with the expected API JSON, so
// defaults sent by the provider and fields removed by an update are both
// checked against the API rather than state. It also compares the UIDs.
func testAccGRPCRouteSpec(client func() (gatewayclient.Interface, error), namespace, name, wantJSON string) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		var want gatewayv1.GRPCRouteSpec
		if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
			return err
		}
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().GRPCRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(object.Spec, want) {
			got, _ := json.Marshal(object.Spec)
			return fmt.Errorf("GRPCRoute API spec = %s, want %s", got, wantJSON)
		}
		if uid := state.RootModule().Resources[grpcRouteResourceName].Primary.Attributes["metadata.0.uid"]; uid == "" || uid != string(object.UID) {
			return fmt.Errorf("GRPCRoute API and state UIDs differ")
		}
		return nil
	}
}

// grpcRouteConfig builds a GatewayClass, a Gateway, a GRPCRoute attached to the
// Gateway's http listener, and a data source that reads the route by its
// resolved name and namespace. specHCL is raw HCL placed inside spec.
func grpcRouteConfig(name, namespace, specHCL string) string {
	parentRefs := `parent_refs = [{ name = kubernetes_gateway_v1.test.metadata[0].name, section_name = "http" }]`
	return gatewayResourceConfig(name, namespace, "", "") + grpcRouteResourceConfig(name, namespace, parentRefs+specHCL) + `
data "kubernetes_gateway_grpc_route_v1" "test" {
  metadata {
    name      = kubernetes_gateway_grpc_route_v1.test.metadata[0].name
    namespace = kubernetes_gateway_grpc_route_v1.test.metadata[0].namespace
  }
}
`
}

// grpcRouteResourceConfig builds an explicitly named GRPCRoute in a namespace.
func grpcRouteResourceConfig(name, namespace, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_grpc_route_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  spec = {
    %s
  }
}
`, name, namespace, specHCL)
}
