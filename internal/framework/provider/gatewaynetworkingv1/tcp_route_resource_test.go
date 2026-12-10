// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

// TestAccTCPRouteV1_lifecycle proves create, import, update, shrink-to-empty,
// data-source parity, stable identity, and a clean post-apply plan.
func TestAccTCPRouteV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route")
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	dataSourceName := "data.kubernetes_gateway_tcp_route_v1.test"
	testCase, client := testAccTCPRouteResourceTestCase(t)
	minimalSpec := tcpRouteMinimalSpec()
	baseConfig := tcpRouteConfig(name, namespace, minimalSpec)
	updatedSpec := fmt.Sprintf(`
parent_refs = [
  { name = %q, section_name = "tcp-a", port = 9300 },
  { name = %q, section_name = "tcp-b" },
]
rules = [{
  name = "main"
  backend_refs = [
    { name = "echo", port = 3000, weight = 3 },
    { name = "echo-canary", port = 3000, weight = 0 },
    { group = "example.com", kind = "Backend", name = "custom" },
    { name = "echo", namespace = "other", port = 3000 },
  ]
}]
`, httpRouteUnattachedGateway, httpRouteUnattachedGateway)
	updatedConfig := tcpRouteConfig(name, namespace, updatedSpec)
	shrinkSpec := `
parent_refs = []
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]
`
	shrinkConfig := tcpRouteConfig(name, namespace, shrinkSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TCPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TCPRoute API and state UIDs differ")
		}
		if len(object.Spec.ParentRefs) != 1 {
			return fmt.Errorf("unexpected minimal TCPRoute parentRefs: %#v", object.Spec.ParentRefs)
		}
		parent := object.Spec.ParentRefs[0]
		if string(parent.Name) != httpRouteUnattachedGateway || parent.Group == nil || string(*parent.Group) != "gateway.networking.k8s.io" || parent.Kind == nil || string(*parent.Kind) != "Gateway" {
			return fmt.Errorf("unexpected minimal parent reference: %#v", parent)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name != nil || len(object.Spec.Rules[0].BackendRefs) != 1 {
			return fmt.Errorf("unexpected minimal TCPRoute rules: %#v", object.Spec.Rules)
		}
		backend := object.Spec.Rules[0].BackendRefs[0]
		if string(backend.Name) != "echo" || backend.Port == nil || int32(*backend.Port) != 3000 || backend.Group == nil || string(*backend.Group) != "" || backend.Kind == nil || string(*backend.Kind) != "Service" || backend.Weight == nil || *backend.Weight != 1 {
			return fmt.Errorf("unexpected minimal backend reference: %#v", backend)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return assertTCPRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TCPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TCPRoute API and state UIDs differ after update")
		}
		if len(object.Spec.ParentRefs) != 2 || object.Spec.ParentRefs[0].SectionName == nil || string(*object.Spec.ParentRefs[0].SectionName) != "tcp-a" || object.Spec.ParentRefs[0].Port == nil || int32(*object.Spec.ParentRefs[0].Port) != 9300 || object.Spec.ParentRefs[1].SectionName == nil || string(*object.Spec.ParentRefs[1].SectionName) != "tcp-b" {
			return fmt.Errorf("unexpected updated parent references: %#v", object.Spec.ParentRefs)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name == nil || string(*object.Spec.Rules[0].Name) != "main" || len(object.Spec.Rules[0].BackendRefs) != 4 {
			return fmt.Errorf("unexpected updated TCPRoute rules: %#v", object.Spec.Rules)
		}
		backends := object.Spec.Rules[0].BackendRefs
		if backends[0].Weight == nil || *backends[0].Weight != 3 || backends[1].Weight == nil || *backends[1].Weight != 0 {
			return fmt.Errorf("unexpected updated backend weights: %#v", backends)
		}
		if backends[2].Group == nil || string(*backends[2].Group) != "example.com" || backends[2].Kind == nil || string(*backends[2].Kind) != "Backend" || backends[2].Port != nil || string(backends[2].Name) != "custom" {
			return fmt.Errorf("unexpected custom backend reference: %#v", backends[2])
		}
		if backends[3].Namespace == nil || string(*backends[3].Namespace) != "other" || backends[3].Port == nil || int32(*backends[3].Port) != 3000 {
			return fmt.Errorf("unexpected cross-namespace backend reference: %#v", backends[3])
		}
		return assertTCPRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkShrink := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TCPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TCPRoute API and state UIDs differ after shrinking")
		}
		if len(object.Spec.ParentRefs) != 0 || len(object.Spec.Rules) != 1 || len(object.Spec.Rules[0].BackendRefs) != 1 || object.Spec.Rules[0].Name != nil {
			return fmt.Errorf("unexpected shrunk TCPRoute spec: %#v", object.Spec)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return assertTCPRouteDataSourceSpecMatches(state, resourceName, dataSourceName, "spec.parent_refs.#")
	}

	testCase.Steps = []resource.TestStep{
		{
			Config: baseConfig,
			Check:  checkMinimal,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("gateway.networking.k8s.io")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Gateway")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Service")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("weight"), knownvalue.Int64Exact(1)),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		{Config: baseConfig, PlanOnly: true},
		{
			Config:            updatedConfig,
			Check:             checkUpdated,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: shrinkConfig,
			Check:  checkShrink,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs"), knownvalue.ListExact([]knownvalue.Check{})),
				statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("spec").AtMapKey("parent_refs"), knownvalue.Null()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_defaults proves omitted parent and backend fields receive
// the Gateway API defaults and explicit defaults are a no-op.
func TestAccTCPRouteV1_defaults(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route-defaults")
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	testCase, _ := testAccTCPRouteResourceTestCase(t)
	implicitSpec := fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]
`, httpRouteUnattachedGateway)
	explicitSpec := fmt.Sprintf(`
parent_refs = [{ group = "gateway.networking.k8s.io", kind = "Gateway", name = %q }]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo", port = 3000, weight = 1 }] }]
`, httpRouteUnattachedGateway)
	implicitConfig := tcpRouteConfig(name, namespace, implicitSpec)
	explicitConfig := tcpRouteConfig(name, namespace, explicitSpec)
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	testCase.Steps = []resource.TestStep{
		{
			Config: implicitConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("gateway.networking.k8s.io")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Gateway")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Service")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("weight"), knownvalue.Int64Exact(1)),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config:            explicitConfig,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_disappears deletes a managed TCPRoute out of band and
// proves Read recreates it with a new UID.
func TestAccTCPRouteV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	testCase, client := testAccTCPRouteResourceTestCase(t)
	config := tcpRouteResourceConfig(name, namespace, tcpRouteMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			Check: func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				object, err := conn.GatewayV1().TCPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if err != nil {
					return err
				}
				oldUID = string(object.UID)
				if err := conn.GatewayV1().TCPRoutes(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
					return err
				}
				return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
					_, err := conn.GatewayV1().TCPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
					if apierrors.IsNotFound(err) {
						return true, nil
					}
					return false, err
				})
			},
			ExpectNonEmptyPlan: true,
		},
		{
			Config: config,
			Check: func(state *terraform.State) error {
				resourceState := state.RootModule().Resources[resourceName]
				if resourceState == nil || resourceState.Primary == nil {
					return fmt.Errorf("missing primary state for %s", resourceName)
				}
				uid := resourceState.Primary.Attributes["metadata.0.uid"]
				if uid == "" || uid == oldUID {
					return fmt.Errorf("TCPRoute was not recreated with a new UID")
				}
				return nil
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_generatedName proves the API-assigned name reaches state
// and the data source and survives import.
func TestAccTCPRouteV1_generatedName(t *testing.T) {
	prefix := acctest.RandomWithPrefix("tf-acc-tcp-route-generated") + "-"
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	testCase, _ := testAccTCPRouteResourceTestCase(t)
	config := tcpRouteResourceConfigWithMetadata(fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, namespace), tcpRouteMinimalSpec()) + tcpRouteDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_tcp_route_v1.test", "metadata.0.name"),
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_tcp_route_v1.test", "metadata.0.uid"),
			),
		},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_nameReplacement proves changing metadata.name replaces
// the route and removes the old API object.
func TestAccTCPRouteV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route-old")
	newName := acctest.RandomWithPrefix("tf-acc-tcp-route-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	testCase, client := testAccTCPRouteResourceTestCase(t)
	config := tcpRouteConfig(name, namespace, tcpRouteMinimalSpec())
	updated := tcpRouteConfig(newName, namespace, tcpRouteMinimalSpec())
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}},
		{
			Config:            updated,
			ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+newName),
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_tcp_route_v1.test", "metadata.0.uid"),
				func(*terraform.State) error {
					conn, err := client()
					if err != nil {
						return err
					}
					_, err = conn.GatewayV1().TCPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
					if apierrors.IsNotFound(err) {
						return nil
					}
					if err != nil {
						return err
					}
					return fmt.Errorf("old TCPRoute %s/%s remains after replacement", namespace, name)
				},
			),
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_identity verifies namespaced identity values and import by identity.
func TestAccTCPRouteV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	testCase, _ := testAccTCPRouteResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := tcpRouteResourceConfig(name, namespace, tcpRouteMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
					"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
					"kind": knownvalue.StringExact("TCPRoute"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
				}),
			},
		},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTCPRouteV1_invalidConfig checks L4 schema and cross-field validation at plan time.
func TestAccTCPRouteV1_invalidConfig(t *testing.T) {
	tooManyBackends := make([]string, 17)
	for i := range tooManyBackends {
		tooManyBackends[i] = fmt.Sprintf(`{ name = "echo-%d", port = 3000 }`, i)
	}
	tooManyParents := make([]string, 33)
	for i := range tooManyParents {
		tooManyParents[i] = fmt.Sprintf(`{ name = "tf-acc-unattached-%d" }`, i)
	}
	for _, scenario := range []struct {
		name, spec, message string
	}{
		{
			name:    "rulesMissing",
			spec:    fmt.Sprintf(`parent_refs = [{ name = %q }]`, httpRouteUnattachedGateway),
			message: `(?s)attribute\s+"rules"\s+is\s+required`,
		},
		{
			name: "rulesEmpty",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = []`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules.*at\s+least\s+1\s+elements`,
		},
		{
			name: "rulesTwo",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }, { backend_refs = [{ name = "echo-2", port = 3000 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules.*at\s+most\s+1\s+elements,\s+got:\s+2`,
		},
		{
			name: "backendRefsMissing",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ name = "main" }]`, httpRouteUnattachedGateway),
			message: `(?s)attribute\s+"backend_refs"\s+is\s+required`,
		},
		{
			name: "backendRefsEmpty",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [] }]`, httpRouteUnattachedGateway),
			message: `(?s)backend_refs.*at\s+least\s+1\s+elements`,
		},
		{
			name: "backendRefsTooMany",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [%s] }]`, httpRouteUnattachedGateway, strings.Join(tooManyBackends, ", ")),
			message: `(?s)backend_refs.*at\s+most\s+16\s+elements,\s+got:\s+17`,
		},
		{
			name: "parentRefsTooMany",
			spec: fmt.Sprintf(`parent_refs = [%s]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]`, strings.Join(tooManyParents, ", ")),
			message: `(?s)parent_refs.*at\s+most\s+32\s+elements,\s+got:\s+33`,
		},
		{
			name: "missingBackendPort",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+TCPRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "missingBackendPortExplicitDefaults",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+TCPRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "parentSectionConsistency",
			spec: `parent_refs = [{ name = "gw" }, { name = "gw", section_name = "tcp" }]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]`,
			message: `(?s)Invalid\s+TCPRoute\s+parent\s+references.*every\s+one\s+of\s+them\s+must\s+set\s+section_name`,
		},
		{
			name: "parentSectionUniqueness",
			spec: `parent_refs = [{ name = "gw", section_name = "tcp" }, { name = "gw", section_name = "tcp" }]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]`,
			message: `(?s)Invalid\s+TCPRoute\s+parent\s+references.*section_name\s+must\s+be\s+unique`,
		},
		{
			name: "backendPortZero",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 0 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)port.*value\s+must\s+be\s+between\s+1\s+and\s+65535,\s+got:\s+0`,
		},
		{
			name: "weightTooLarge",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 3000, weight = 1000001 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)weight.*value\s+must\s+be\s+between\s+0\s+and\s+1000000,\s+got:\s+1000001`,
		},
		{
			name: "invalidRuleName",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ name = "Main_Rule", backend_refs = [{ name = "echo", port = 3000 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules\[0\]\.name.*must\s+match`,
		},
		{
			name:    "metadataNameMissing",
			spec:    tcpRouteMinimalSpec(),
			message: `(?s)Missing\s+TCPRoute\s+name.*Set\s+metadata\.name\s+or\s+metadata\.generate_name`,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-tcp-route-invalid")
			testCase, _ := testAccTCPRouteResourceTestCase(t)
			config := tcpRouteResourceConfig(name, "default", scenario.spec)
			if scenario.name == "metadataNameMissing" {
				config = tcpRouteResourceConfigWithMetadata(`namespace = "default"`, scenario.spec)
			}
			testCase.Steps = []resource.TestStep{{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message)}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccTCPRouteV1_dataSourceNotFound reports a missing route instead of creating it.
func TestAccTCPRouteV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tcp-route-not-found")
	testCase, _ := testAccTCPRouteResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_tcp_route_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name),
		PlanOnly:    true,
		ExpectError: regexp.MustCompile(`tcproutes\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

func testAccTCPRouteResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "tcproutes")
	}
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().TCPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_gateway_tcp_route_v1", get)
	return testCase, client
}

func tcpRouteConfig(name, namespace, specHCL string) string {
	return tcpRouteResourceConfig(name, namespace, specHCL) + tcpRouteDataSourceConfig()
}

func tcpRouteResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_tcp_route_v1" "test" {
  metadata {
    %s
  }
  spec = {
    %s
  }
}
`, metadataHCL, specHCL)
}

func tcpRouteResourceConfig(name, namespace, specHCL string) string {
	return tcpRouteResourceConfigWithMetadata(fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), specHCL)
}

func tcpRouteDataSourceConfig() string {
	return `
data "kubernetes_gateway_tcp_route_v1" "test" {
  metadata {
    name      = kubernetes_gateway_tcp_route_v1.test.metadata[0].name
    namespace = kubernetes_gateway_tcp_route_v1.test.metadata[0].namespace
  }
}
`
}

func tcpRouteMinimalSpec() string {
	return fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 3000 }] }]
`, httpRouteUnattachedGateway)
}

func assertTCPRouteDataSourceSpecMatches(state *terraform.State, resourceAddress, dataSourceAddress string, ignoredKeys ...string) error {
	ignored := make(map[string]bool, len(ignoredKeys))
	for _, key := range ignoredKeys {
		ignored[key] = true
	}
	resources := state.RootModule().Resources
	resourceState := resources[resourceAddress]
	dataSourceState := resources[dataSourceAddress]
	if resourceState == nil || resourceState.Primary == nil {
		return fmt.Errorf("missing primary state for %s", resourceAddress)
	}
	if dataSourceState == nil || dataSourceState.Primary == nil {
		return fmt.Errorf("missing primary state for %s", dataSourceAddress)
	}
	resourceAttributes := resourceState.Primary.Attributes
	dataSourceAttributes := dataSourceState.Primary.Attributes
	foundSpecAttribute := false
	for key, value := range resourceAttributes {
		if !strings.HasPrefix(key, "spec.") || ignored[key] {
			continue
		}
		foundSpecAttribute = true
		if dataValue, ok := dataSourceAttributes[key]; !ok || dataValue != value {
			return fmt.Errorf("TCPRoute resource and data-source spec differ at %q: resource=%q data source=%q", key, value, dataValue)
		}
	}
	if !foundSpecAttribute {
		return fmt.Errorf("TCPRoute resource state has no spec attributes")
	}
	for key, value := range dataSourceAttributes {
		if !strings.HasPrefix(key, "spec.") || ignored[key] {
			continue
		}
		if resourceValue, ok := resourceAttributes[key]; !ok || resourceValue != value {
			return fmt.Errorf("TCPRoute data-source and resource spec differ at %q: data source=%q resource=%q", key, value, resourceValue)
		}
	}
	return nil
}

// TestAccTCPRouteV1_trafficFlow is opt-in because it requires a running Gateway
// controller and verifies TCP traffic through its data plane.
func TestAccTCPRouteV1_trafficFlow(t *testing.T) {
	className := os.Getenv("KUBE_GATEWAY_CLASS_NAME")
	if className == "" {
		t.Skip("set KUBE_GATEWAY_CLASS_NAME to an accepted GatewayClass whose controller is running")
	}

	testCase, gatewayClient, mainClient := testAccHTTPRouteTrafficFlowTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "tcproutes")
	}
	// The flow preflight reads the class before TestCase.PreCheck runs, so check the CRDs here.
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "tcproutes")
	getRoute := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().TCPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, gatewayClient, "kubernetes_gateway_tcp_route_v1", getRoute)
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	controllerName := gatewayRouteFlowController(t, gatewayConn, className)

	namespace := acctest.RandomWithPrefix("tf-acc-tcp-flow")
	gatewayName := acctest.RandomWithPrefix("tf-acc-tcp-gateway")
	routeName := acctest.RandomWithPrefix("tf-acc-tcp-route")
	resourceName := "kubernetes_gateway_tcp_route_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	config := func(backends string) string {
		return tcpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, backends)
	}
	step1Config := config(`[
  { name = "echo-v1", port = 3000, weight = 1 },
  { name = "echo-v2", port = 3000, weight = 1 },
]`)
	step2Config := config(`[
  { name = "echo-v1", port = 3000, weight = 0 },
  { name = "echo-v2", port = 3000, weight = 1 },
]`)
	step3Config := config(`[{ name = "echo-v1", port = 3000, weight = 1 }]`)

	getRouteStatus := func(ctx context.Context) (int64, gatewayv1.RouteStatus, error) {
		route, err := gatewayConn.GatewayV1().TCPRoutes(namespace).Get(ctx, routeName, metav1.GetOptions{})
		if err != nil {
			return 0, gatewayv1.RouteStatus{}, err
		}
		return route.Generation, route.Status.RouteStatus, nil
	}
	probeScript := `for i in $(seq 1 "$N"); do
  r=$(printf 'TEST\n' | nc -N -w 3 "$ADDR" "$PORT" 2>/dev/null | tr '\n' ' ')
  echo "PROBE $i $r"
done
neg=$(printf 'TEST\n' | nc -N -w 3 "$ADDR" "$NEG_PORT" 2>&1 | tr '\n' ' ')
echo "NEG $neg"
exit 0
`
	probe := func(state *terraform.State, expectedServices []string, requireAll bool, expectedBackendCount string) error {
		if expectedBackendCount != "" {
			resourceState := state.RootModule().Resources[resourceName]
			if resourceState == nil || resourceState.Primary == nil {
				return fmt.Errorf("missing primary state for %s", resourceName)
			}
			if got := resourceState.Primary.Attributes["spec.rules.0.backend_refs.#"]; got != expectedBackendCount {
				return fmt.Errorf("TCPRoute state has backend_refs=%q, want %s", got, expectedBackendCount)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForGatewayRoute(ctx, gatewayConn, namespace, gatewayName, "tcp", controllerName, getRouteStatus); err != nil {
			return err
		}
		address, err := httpRouteGatewayAddress(gatewayConn, namespace, gatewayName)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		env := []corev1.EnvVar{
			{Name: "ADDR", Value: address},
			{Name: "PORT", Value: "9300"},
			{Name: "NEG_PORT", Value: "9301"},
			{Name: "N", Value: "20"},
		}
		return retryGatewayL4Probe(main, namespace, "registry.k8s.io/e2e-test-images/agnhost:2.67.0", probeScript, env, tcpRouteProbeCheck(expectedServices, requireAll))
	}
	step1Check := func(state *terraform.State) error {
		return probe(state, []string{"echo-v1", "echo-v2"}, true, "")
	}
	step2Check := func(state *terraform.State) error {
		if err := assertGatewayRouteDataSourceAccepted(state, "data.kubernetes_gateway_tcp_route_v1.test", controllerName); err != nil {
			return err
		}
		return probe(state, []string{"echo-v2"}, false, "")
	}
	step3Check := func(state *terraform.State) error {
		return probe(state, []string{"echo-v1"}, false, "1")
	}
	testCase.Steps = []resource.TestStep{
		{
			Config:            step1Config,
			Check:             step1Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks:  resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config:            step2Config,
			Check:             step2Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config:            step3Config,
			Check:             step3Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

func tcpRouteProbeCheck(expectedServices []string, requireAll bool) func(string) error {
	return func(logs string) error {
		replies, negative := parseGatewayL4Probe(logs)
		if len(replies) != 20 {
			return fmt.Errorf("received %d positive TCPRoute probes, want 20: %s", len(replies), logs)
		}
		expected := make(map[string]bool, len(expectedServices))
		seen := make(map[string]bool, len(expectedServices))
		for _, service := range expectedServices {
			expected[service] = true
		}
		for i, reply := range replies {
			if !strings.Contains(reply, "Gateway API Test TCP Server") {
				return fmt.Errorf("positive TCPRoute probe %d has no TCP echo banner: %q", i+1, reply)
			}
			service := tcpRouteProbeService(reply)
			if service == "" || !expected[service] {
				return fmt.Errorf("positive TCPRoute probe %d returned service %q, want one of %v", i+1, service, expectedServices)
			}
			seen[service] = true
		}
		if requireAll {
			for _, service := range expectedServices {
				if !seen[service] {
					return fmt.Errorf("weighted TCPRoute probe did not reach service %q", service)
				}
			}
		}
		if strings.Contains(negative, "Gateway API Test TCP Server") || strings.Contains(negative, "{") {
			return fmt.Errorf("negative TCPRoute probe unexpectedly returned echo data: %s", negative)
		}
		return nil
	}
}

func tcpRouteProbeService(reply string) string {
	match := regexp.MustCompile(`"service"\s*:\s*"([^"]+)"`).FindStringSubmatch(reply)
	if len(match) != 2 {
		return ""
	}
	return match[1]
}

func tcpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, backends string) string {
	workload := func(terraformName, serviceName string) string {
		return fmt.Sprintf(`
resource "kubernetes_deployment_v1" "%s" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    replicas = 1
    selector {
      match_labels = {
        app = %q
      }
    }
    template {
      metadata {
        labels = {
          app = %q
        }
      }
      spec {
        container {
          name  = "echo"
          image = "registry.k8s.io/gateway-api/echo-basic:v1.6.0"
          port {
            container_port = 3000
            protocol       = "TCP"
          }
          env {
            name  = "TCP_ECHO_SERVER"
            value = "1"
          }
          env {
            name  = "SERVICE_NAME"
            value = %q
          }
          env {
            name = "POD_NAME"
            value_from {
              field_ref {
                field_path = "metadata.name"
              }
            }
          }
          env {
            name = "NAMESPACE"
            value_from {
              field_ref {
                field_path = "metadata.namespace"
              }
            }
          }
          readiness_probe {
            tcp_socket {
              port = "3000"
            }
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "%s" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    selector = {
      app = %q
    }
    port {
      port        = 3000
      target_port = 3000
      protocol    = "TCP"
    }
  }
}
`, terraformName, serviceName, serviceName, serviceName, serviceName, terraformName, serviceName, serviceName)
	}
	return fmt.Sprintf(`
resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %q
  }
}

%s
%s
resource "kubernetes_gateway_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    gateway_class_name = %q
    listeners = [{
      name     = "tcp"
      port     = 9300
      protocol = "TCP"
      allowed_routes = {
        kinds = [{
          kind = "TCPRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_gateway_tcp_route_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.test.metadata[0].name
      section_name = "tcp"
    }]
    rules = [{
      name         = "main"
      backend_refs = %s
    }]
  }
  depends_on = [
    kubernetes_deployment_v1.echo_v1,
    kubernetes_deployment_v1.echo_v2,
    kubernetes_service_v1.echo_v1,
    kubernetes_service_v1.echo_v2,
  ]
}

%s
`, namespace, workload("echo_v1", "echo-v1"), workload("echo_v2", "echo-v2"), gatewayName, className, routeName, backends, tcpRouteDataSourceConfig())
}
