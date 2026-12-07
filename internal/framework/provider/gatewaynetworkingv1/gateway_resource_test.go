// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"fmt"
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
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

// TestAccGatewayV1_lifecycle verifies create, import, in-place updates and
// data-source parity, including clearing optional fields back to API defaults.
func TestAccGatewayV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	namespace := "default"
	resourceName := "kubernetes_gateway_v1.test"
	testCase, client := testAccGatewayResourceTestCase(t)
	base := gatewayConfig(name, namespace, "", "")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	check := func(from string, infrastructure bool) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+name),
			resource.TestCheckResourceAttr(resourceName, "spec.listeners.0.allowed_routes.namespaces.from", from),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.listeners.0.allowed_routes.namespaces.from", from),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_v1.test", "metadata.0.uid"),
			func(state *terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				object, err := conn.GatewayV1().Gateways(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if err != nil {
					return err
				}
				if string(object.UID) != state.RootModule().Resources[resourceName].Primary.Attributes["metadata.0.uid"] {
					return fmt.Errorf("Gateway API and state UIDs differ")
				}
				routes := object.Spec.Listeners[0].AllowedRoutes
				if routes == nil || routes.Namespaces == nil || routes.Namespaces.From == nil || string(*routes.Namespaces.From) != from {
					return fmt.Errorf("unexpected API allowedRoutes: %#v", routes)
				}
				if infrastructure {
					if object.Spec.Infrastructure == nil || object.Spec.Infrastructure.Labels["managed"] != "yes" {
						return fmt.Errorf("infrastructure labels missing from API")
					}
				} else if object.Spec.Infrastructure != nil {
					return fmt.Errorf("removed infrastructure remains in API: %#v", object.Spec.Infrastructure)
				}
				return nil
			},
		)
	}
	for i, scenario := range []struct {
		config         string
		from           string
		infrastructure bool
	}{
		{base, "Same", false},
		{gatewayConfig(name, namespace, `allowed_routes = { namespaces = { from = "All" } }`, ""), "All", false},
		{base, "Same", false},
		{gatewayConfig(name, namespace, "", `infrastructure = { labels = { managed = "yes" } }`), "Same", true},
		{base, "Same", false},
	} {
		step := resource.TestStep{
			Config: scenario.config, Check: check(scenario.from, scenario.infrastructure),
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		}
		if i > 0 {
			step.ConfigPlanChecks.PreApply = []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)}
		}
		testCase.Steps = append(testCase.Steps, step)
		if i == 0 {
			testCase.Steps = append(testCase.Steps,
				resource.TestStep{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
				resource.TestStep{Config: base, PlanOnly: true})
		}
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_disappears deletes a managed Gateway out of band and checks
// Read removes state so Terraform can recreate it with a new UID.
func TestAccGatewayV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	namespace := "default"
	testCase, client := testAccGatewayResourceTestCase(t)
	config := gatewayResourceConfig(name, namespace, "", "")
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(*terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().Gateways(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			oldUID = string(object.UID)
			return conn.GatewayV1().Gateways(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
		}, ExpectNonEmptyPlan: true},
		{Config: config, Check: func(state *terraform.State) error {
			if uid := state.RootModule().Resources["kubernetes_gateway_v1.test"].Primary.Attributes["metadata.0.uid"]; uid == "" || uid == oldUID {
				return fmt.Errorf("Gateway was not recreated with a new UID")
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("kubernetes_gateway_v1.test", plancheck.ResourceActionCreate)},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_advancedFields exercises nested Gateway API v1 fields,
// import and plan stability, then verifies removed values return to API
// defaults.
func TestAccGatewayV1_advancedFields(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	namespace := "default"
	resourceName := "kubernetes_gateway_v1.test"
	testCase, client := testAccGatewayResourceTestCase(t)
	config := strings.Replace(gatewayConfig(name, namespace, `
hostname = "example.test"
tls = { certificate_refs = [{ name = "serving-certificate" }] }
allowed_routes = {
  namespaces = {
    from = "Selector"
    selector = { match_labels = { team = "networking" } }
  }
  kinds = [{ kind = "HTTPRoute" }]
}`, `
addresses = [{ value = "192.0.2.1" }]
allowed_listeners = { namespaces = { from = "Same" } }
infrastructure = { annotations = { owner = "acceptance" }, parameters_ref = { group = "", kind = "ConfigMap", name = "settings" } }
tls = {
  backend = { client_certificate_ref = { name = "client-certificate" } }
  frontend = {
    default = { validation = { ca_certificate_refs = [{ group = "", kind = "ConfigMap", name = "trust-store" }] } }
    per_port = [{
      port = 443
      tls = { validation = { ca_certificate_refs = [{ group = "", kind = "ConfigMap", name = "port-trust-store" }] } }
    }]
  }
}`), `"HTTP"`, `"HTTPS"`, 1)
	config = regexp.MustCompile(`\bport\s*=\s*80\b`).ReplaceAllString(config, "port = 443")
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "spec.listeners.0.tls.mode", "Terminate"),
			resource.TestCheckResourceAttr(resourceName, "spec.listeners.0.tls.certificate_refs.0.kind", "Secret"),
			resource.TestCheckResourceAttr(resourceName, "spec.addresses.0.type", "IPAddress"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.listeners.0.allowed_routes.namespaces.selector.match_labels.team", "networking"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.listeners.0.allowed_routes.kinds.0.group", "gateway.networking.k8s.io"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.allowed_listeners.namespaces.from", "Same"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.infrastructure.parameters_ref.name", "settings"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.tls.backend.client_certificate_ref.name", "client-certificate"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.tls.frontend.default.validation.mode", "AllowValidOnly"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_v1.test", "spec.tls.frontend.per_port.0.tls.validation.ca_certificate_refs.0.name", "port-trust-store"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: config, PlanOnly: true},
		{Config: gatewayConfig(name, namespace, "", ""), Check: func(*terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().Gateways(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if object.Spec.TLS != nil || object.Spec.Infrastructure != nil || object.Spec.AllowedListeners != nil || len(object.Spec.Addresses) != 0 || object.Spec.Listeners[0].TLS != nil || object.Spec.Listeners[0].Hostname != nil {
				return fmt.Errorf("optional fields remain in API after removal: %#v", object.Spec)
			}
			routes := object.Spec.Listeners[0].AllowedRoutes
			if routes == nil || routes.Namespaces == nil || routes.Namespaces.From == nil || string(*routes.Namespaces.From) != "Same" || routes.Namespaces.Selector != nil || len(routes.Kinds) != 0 {
				return fmt.Errorf("allowedRoutes did not reset after removal: %#v", routes)
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_generatedName checks that the API-assigned name is exposed
// in state and data-source results and remains stable through import.
func TestAccGatewayV1_generatedName(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	prefix := name + "-"
	testCase, _ := testAccGatewayResourceTestCase(t)
	resourceName := "kubernetes_gateway_v1.test"
	config := gatewayResourceConfigWithMetadata(name, fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, "default"), "", "") + gatewayDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_v1.test", "metadata.0.name"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_nameReplacement verifies changing metadata.name replaces the
// Gateway, assigns a new UID, and removes the old API object.
func TestAccGatewayV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	namespace := "default"
	resourceName := "kubernetes_gateway_v1.test"
	testCase, client := testAccGatewayResourceTestCase(t)
	config := gatewayConfig(name, namespace, "", "")
	updated := gatewayResourceConfigWithMetadata(name, fmt.Sprintf("name = %q\nnamespace = %q", name+"-updated", namespace), "", "") + gatewayDataSourceConfig()
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			differentUID.AddStateValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
		}},
		{Config: updated, ConfigStateChecks: []statecheck.StateCheck{
			differentUID.AddStateValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+name+"-updated"),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().Gateways(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old Gateway %s/%s remains after replacement", namespace, name)
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_identity verifies namespaced identity values and import by
// identity, followed by a plan with no changes.
func TestAccGatewayV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway")
	namespace := "default"
	resourceName := "kubernetes_gateway_v1.test"
	testCase, _ := testAccGatewayResourceTestCase(t)
	config := gatewayConfig(name, namespace, "", "")
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("Gateway"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccGatewayV1_invalidConfig checks invalid listener TLS and addresses fail
// during planning with their validation diagnostics.
func TestAccGatewayV1_invalidConfig(t *testing.T) {
	for _, scenario := range []struct{ name, listener, spec, message string }{
		{"tlsOnHTTP", `tls = { mode = "Passthrough" }`, "", `Invalid\s+listener\s+TLS`},
		{"invalidAddress", "", `addresses = [{ value = "not-an-ip" }]`, `Invalid\s+IP\s+address`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-gateway")
			testCase, _ := testAccGatewayResourceTestCase(t)
			testCase.Steps = []resource.TestStep{{
				Config:   gatewayResourceConfig(name, "default", scenario.listener, scenario.spec),
				PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccGatewayV1_dataSourceNotFound verifies a missing Gateway lookup fails
// during planning instead of returning empty state.
func TestAccGatewayV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-gateway-missing")
	testCase, _ := testAccGatewayResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
}
`, name, "default"),
		PlanOnly: true, ExpectError: regexp.MustCompile(`gateways\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

// testAccGatewayResourceTestCase reuses the shared Gateway API test case and
// extends CheckDestroy to Gateways, whose IDs are namespace/name. The shared
// check runs first and skips resource types it does not know. PreCheck also
// needs the cluster to serve gateways; see testAccPreCheckGatewayAPI.
func testAccGatewayResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		precheckShared()
		testAccPreCheckGatewayAPI(t, "gateways")
	}
	checkShared := testCase.CheckDestroy
	testCase.CheckDestroy = func(state *terraform.State) error {
		if err := checkShared(state); err != nil {
			return err
		}
		for address, rs := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || rs.Type != "kubernetes_gateway_v1" {
				continue
			}
			if rs.Primary == nil {
				return fmt.Errorf("missing primary state for %s", rs.Type)
			}
			namespace, name, ok := strings.Cut(rs.Primary.ID, "/")
			if !ok || namespace == "" || name == "" {
				return fmt.Errorf("invalid %s ID %q in destroy check", rs.Type, rs.Primary.ID)
			}
			conn, err := client()
			if err != nil {
				return err
			}
			_, err = conn.GatewayV1().Gateways(namespace).Get(context.Background(), name, metav1.GetOptions{})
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

// gatewayConfig combines a managed Gateway with a data source that reads its
// resolved name and namespace, so tests can compare both views.
func gatewayConfig(name, namespace, listenerExtra, specExtra string) string {
	return gatewayResourceConfig(name, namespace, listenerExtra, specExtra) + gatewayDataSourceConfig()
}

// gatewayDataSourceConfig reads the Gateway by the name and namespace resolved
// from the managed resource, including when the API assigns the name.
func gatewayDataSourceConfig() string {
	return `
data "kubernetes_gateway_v1" "test" {
  metadata {
    name      = kubernetes_gateway_v1.test.metadata[0].name
    namespace = kubernetes_gateway_v1.test.metadata[0].namespace
  }
}
`
}

// gatewayResourceConfig builds a Gateway with an explicit name and namespace.
func gatewayResourceConfig(name, namespace, listenerExtra, specExtra string) string {
	return gatewayResourceConfigWithMetadata(name, fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), listenerExtra, specExtra)
}

// gatewayResourceConfigWithMetadata includes a supporting GatewayClass and
// accepts caller-supplied metadata HCL for named and generated-name cases.
func gatewayResourceConfigWithMetadata(name, metadata, listenerExtra, specExtra string) string {
	return gatewayClassResourceConfig(name, "") + fmt.Sprintf(`
resource "kubernetes_gateway_v1" "test" {
  metadata {
    %s
  }
  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.test.metadata[0].name
    listeners = [{
      name     = "http"
      port     = 80
      protocol = "HTTP"
      %s
    }]
    %s
  }
}
`, metadata, listenerExtra, specExtra)
}
