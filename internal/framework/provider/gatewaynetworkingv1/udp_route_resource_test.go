// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"encoding/json"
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

// TestAccUDPRouteV1_lifecycle proves create, import, update, shrink-to-empty,
// data-source parity, stable identity, and a clean post-apply plan.
func TestAccUDPRouteV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route")
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	dataSourceName := "data.kubernetes_gateway_udp_route_v1.test"
	testCase, client := testAccUDPRouteResourceTestCase(t)
	minimalSpec := udpRouteMinimalSpec()
	baseConfig := udpRouteConfig(name, namespace, minimalSpec)
	updatedSpec := fmt.Sprintf(`
parent_refs = [
  { name = %q, section_name = "udp-a", port = 5300 },
  { name = %q, section_name = "udp-b" },
]
rules = [{
  name = "main"
  backend_refs = [
    { name = "echo", port = 8080, weight = 3 },
    { name = "echo-canary", port = 8080, weight = 0 },
    { group = "example.com", kind = "Backend", name = "custom" },
    { name = "echo", namespace = "other", port = 8080 },
  ]
}]
`, httpRouteUnattachedGateway, httpRouteUnattachedGateway)
	updatedConfig := udpRouteConfig(name, namespace, updatedSpec)
	shrinkSpec := `
parent_refs = []
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]
`
	shrinkConfig := udpRouteConfig(name, namespace, shrinkSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().UDPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("UDPRoute API and state UIDs differ")
		}
		if len(object.Spec.ParentRefs) != 1 {
			return fmt.Errorf("unexpected minimal UDPRoute parentRefs: %#v", object.Spec.ParentRefs)
		}
		parent := object.Spec.ParentRefs[0]
		if string(parent.Name) != httpRouteUnattachedGateway || parent.Group == nil || string(*parent.Group) != "gateway.networking.k8s.io" || parent.Kind == nil || string(*parent.Kind) != "Gateway" {
			return fmt.Errorf("unexpected minimal parent reference: %#v", parent)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name != nil || len(object.Spec.Rules[0].BackendRefs) != 1 {
			return fmt.Errorf("unexpected minimal UDPRoute rules: %#v", object.Spec.Rules)
		}
		backend := object.Spec.Rules[0].BackendRefs[0]
		if string(backend.Name) != "echo" || backend.Port == nil || int32(*backend.Port) != 8080 || backend.Group == nil || string(*backend.Group) != "" || backend.Kind == nil || string(*backend.Kind) != "Service" || backend.Weight == nil || *backend.Weight != 1 {
			return fmt.Errorf("unexpected minimal backend reference: %#v", backend)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return assertUDPRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().UDPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("UDPRoute API and state UIDs differ after update")
		}
		if len(object.Spec.ParentRefs) != 2 || object.Spec.ParentRefs[0].SectionName == nil || string(*object.Spec.ParentRefs[0].SectionName) != "udp-a" || object.Spec.ParentRefs[0].Port == nil || int32(*object.Spec.ParentRefs[0].Port) != 5300 || object.Spec.ParentRefs[1].SectionName == nil || string(*object.Spec.ParentRefs[1].SectionName) != "udp-b" {
			return fmt.Errorf("unexpected updated parent references: %#v", object.Spec.ParentRefs)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name == nil || string(*object.Spec.Rules[0].Name) != "main" || len(object.Spec.Rules[0].BackendRefs) != 4 {
			return fmt.Errorf("unexpected updated UDPRoute rules: %#v", object.Spec.Rules)
		}
		backends := object.Spec.Rules[0].BackendRefs
		if backends[0].Weight == nil || *backends[0].Weight != 3 || backends[1].Weight == nil || *backends[1].Weight != 0 {
			return fmt.Errorf("unexpected updated backend weights: %#v", backends)
		}
		if backends[2].Group == nil || string(*backends[2].Group) != "example.com" || backends[2].Kind == nil || string(*backends[2].Kind) != "Backend" || backends[2].Port != nil || string(backends[2].Name) != "custom" {
			return fmt.Errorf("unexpected custom backend reference: %#v", backends[2])
		}
		if backends[3].Namespace == nil || string(*backends[3].Namespace) != "other" || backends[3].Port == nil || int32(*backends[3].Port) != 8080 {
			return fmt.Errorf("unexpected cross-namespace backend reference: %#v", backends[3])
		}
		return assertUDPRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkShrink := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().UDPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("UDPRoute API and state UIDs differ after shrinking")
		}
		if len(object.Spec.ParentRefs) != 0 || len(object.Spec.Rules) != 1 || len(object.Spec.Rules[0].BackendRefs) != 1 || object.Spec.Rules[0].Name != nil {
			return fmt.Errorf("unexpected shrunk UDPRoute spec: %#v", object.Spec)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return assertUDPRouteDataSourceSpecMatches(state, resourceName, dataSourceName, "spec.parent_refs.#")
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

// TestAccUDPRouteV1_defaults proves omitted parent and backend fields receive
// the Gateway API defaults and explicit defaults are a no-op.
func TestAccUDPRouteV1_defaults(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route-defaults")
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	testCase, _ := testAccUDPRouteResourceTestCase(t)
	implicitSpec := fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]
`, httpRouteUnattachedGateway)
	explicitSpec := fmt.Sprintf(`
parent_refs = [{ group = "gateway.networking.k8s.io", kind = "Gateway", name = %q }]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo", port = 8080, weight = 1 }] }]
`, httpRouteUnattachedGateway)
	implicitConfig := udpRouteConfig(name, namespace, implicitSpec)
	explicitConfig := udpRouteConfig(name, namespace, explicitSpec)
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

// TestAccUDPRouteV1_disappears deletes a managed UDPRoute out of band and
// proves Read recreates it with a new UID.
func TestAccUDPRouteV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	testCase, client := testAccUDPRouteResourceTestCase(t)
	config := udpRouteResourceConfig(name, namespace, udpRouteMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			Check: func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				object, err := conn.GatewayV1().UDPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if err != nil {
					return err
				}
				oldUID = string(object.UID)
				if err := conn.GatewayV1().UDPRoutes(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
					return err
				}
				return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
					_, err := conn.GatewayV1().UDPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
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
					return fmt.Errorf("UDPRoute was not recreated with a new UID")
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

// TestAccUDPRouteV1_generatedName proves the API-assigned name reaches state
// and the data source and survives import.
func TestAccUDPRouteV1_generatedName(t *testing.T) {
	prefix := acctest.RandomWithPrefix("tf-acc-udp-route-generated") + "-"
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	testCase, _ := testAccUDPRouteResourceTestCase(t)
	config := udpRouteResourceConfigWithMetadata(fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, namespace), udpRouteMinimalSpec()) + udpRouteDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_udp_route_v1.test", "metadata.0.name"),
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_udp_route_v1.test", "metadata.0.uid"),
			),
		},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccUDPRouteV1_nameReplacement proves changing metadata.name replaces
// the route and removes the old API object.
func TestAccUDPRouteV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route-old")
	newName := acctest.RandomWithPrefix("tf-acc-udp-route-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	testCase, client := testAccUDPRouteResourceTestCase(t)
	config := udpRouteConfig(name, namespace, udpRouteMinimalSpec())
	updated := udpRouteConfig(newName, namespace, udpRouteMinimalSpec())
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
				resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_udp_route_v1.test", "metadata.0.uid"),
				func(*terraform.State) error {
					conn, err := client()
					if err != nil {
						return err
					}
					_, err = conn.GatewayV1().UDPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
					if apierrors.IsNotFound(err) {
						return nil
					}
					if err != nil {
						return err
					}
					return fmt.Errorf("old UDPRoute %s/%s remains after replacement", namespace, name)
				},
			),
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccUDPRouteV1_identity verifies namespaced identity values and import by identity.
func TestAccUDPRouteV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	testCase, _ := testAccUDPRouteResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := udpRouteResourceConfig(name, namespace, udpRouteMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{
			Config: config,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
					"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
					"kind": knownvalue.StringExact("UDPRoute"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
				}),
			},
		},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccUDPRouteV1_invalidConfig checks L4 schema and cross-field validation at plan time.
func TestAccUDPRouteV1_invalidConfig(t *testing.T) {
	tooManyBackends := make([]string, 17)
	for i := range tooManyBackends {
		tooManyBackends[i] = fmt.Sprintf(`{ name = "echo-%d", port = 8080 }`, i)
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
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }, { backend_refs = [{ name = "echo-2", port = 8080 }] }]`, httpRouteUnattachedGateway),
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
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]`, strings.Join(tooManyParents, ", ")),
			message: `(?s)parent_refs.*at\s+most\s+32\s+elements,\s+got:\s+33`,
		},
		{
			name: "missingBackendPort",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+UDPRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "missingBackendPortExplicitDefaults",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+UDPRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "parentSectionConsistency",
			spec: `parent_refs = [{ name = "gw" }, { name = "gw", section_name = "udp" }]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]`,
			message: `(?s)Invalid\s+UDPRoute\s+parent\s+references.*every\s+one\s+of\s+them\s+must\s+set\s+section_name`,
		},
		{
			name: "parentSectionUniqueness",
			spec: `parent_refs = [{ name = "gw", section_name = "udp" }, { name = "gw", section_name = "udp" }]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]`,
			message: `(?s)Invalid\s+UDPRoute\s+parent\s+references.*section_name\s+must\s+be\s+unique`,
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
rules = [{ backend_refs = [{ name = "echo", port = 8080, weight = 1000001 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)weight.*value\s+must\s+be\s+between\s+0\s+and\s+1000000,\s+got:\s+1000001`,
		},
		{
			name: "invalidRuleName",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ name = "Main_Rule", backend_refs = [{ name = "echo", port = 8080 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules\[0\]\.name.*must\s+match`,
		},
		{
			name:    "metadataNameMissing",
			spec:    udpRouteMinimalSpec(),
			message: `(?s)Missing\s+UDPRoute\s+name.*Set\s+metadata\.name\s+or\s+metadata\.generate_name`,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-udp-route-invalid")
			testCase, _ := testAccUDPRouteResourceTestCase(t)
			config := udpRouteResourceConfig(name, "default", scenario.spec)
			if scenario.name == "metadataNameMissing" {
				config = udpRouteResourceConfigWithMetadata(`namespace = "default"`, scenario.spec)
			}
			testCase.Steps = []resource.TestStep{{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message)}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccUDPRouteV1_dataSourceNotFound reports a missing route instead of creating it.
func TestAccUDPRouteV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-udp-route-not-found")
	testCase, _ := testAccUDPRouteResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_udp_route_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name),
		PlanOnly:    true,
		ExpectError: regexp.MustCompile(`udproutes\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

func testAccUDPRouteResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "udproutes")
	}
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().UDPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_gateway_udp_route_v1", get)
	return testCase, client
}

func udpRouteConfig(name, namespace, specHCL string) string {
	return udpRouteResourceConfig(name, namespace, specHCL) + udpRouteDataSourceConfig()
}

func udpRouteResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_udp_route_v1" "test" {
  metadata {
    %s
  }
  spec = {
    %s
  }
}
`, metadataHCL, specHCL)
}

func udpRouteResourceConfig(name, namespace, specHCL string) string {
	return udpRouteResourceConfigWithMetadata(fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), specHCL)
}

func udpRouteDataSourceConfig() string {
	return `
data "kubernetes_gateway_udp_route_v1" "test" {
  metadata {
    name      = kubernetes_gateway_udp_route_v1.test.metadata[0].name
    namespace = kubernetes_gateway_udp_route_v1.test.metadata[0].namespace
  }
}
`
}

func udpRouteMinimalSpec() string {
	return fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]
`, httpRouteUnattachedGateway)
}

func assertUDPRouteDataSourceSpecMatches(state *terraform.State, resourceAddress, dataSourceAddress string, ignoredKeys ...string) error {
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
			return fmt.Errorf("UDPRoute resource and data-source spec differ at %q: resource=%q data source=%q", key, value, dataValue)
		}
	}
	if !foundSpecAttribute {
		return fmt.Errorf("UDPRoute resource state has no spec attributes")
	}
	for key, value := range dataSourceAttributes {
		if !strings.HasPrefix(key, "spec.") || ignored[key] {
			continue
		}
		if resourceValue, ok := resourceAttributes[key]; !ok || resourceValue != value {
			return fmt.Errorf("UDPRoute data-source and resource spec differ at %q: data source=%q resource=%q", key, value, resourceValue)
		}
	}
	return nil
}

// TestAccUDPRouteV1_trafficFlow is opt-in because it requires a running Gateway
// controller and verifies UDP traffic through its data plane.
func TestAccUDPRouteV1_trafficFlow(t *testing.T) {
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
		testAccPreCheckGatewayAPI(t, "udproutes")
	}
	// The flow preflight reads the class before TestCase.PreCheck runs, so check the CRDs here.
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "udproutes")
	getRoute := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().UDPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, gatewayClient, "kubernetes_gateway_udp_route_v1", getRoute)
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	controllerName := gatewayRouteFlowController(t, gatewayConn, className)

	namespace := acctest.RandomWithPrefix("tf-acc-udp-flow")
	gatewayName := acctest.RandomWithPrefix("tf-acc-udp-gateway")
	routeName := acctest.RandomWithPrefix("tf-acc-udp-route")
	resourceName := "kubernetes_gateway_udp_route_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	config := func(backends string) string {
		return udpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, backends)
	}
	step1Config := config(`[
  { name = "echo-v1", port = 8080, weight = 1 },
  { name = "echo-v2", port = 8080, weight = 1 },
]`)
	step2Config := config(`[
  { name = "echo-v1", port = 8080, weight = 0 },
  { name = "echo-v2", port = 8080, weight = 1 },
]`)
	step3Config := config(`[{ name = "echo-v1", port = 8080, weight = 1 }]`)

	getRouteStatus := func(ctx context.Context) (int64, gatewayv1.RouteStatus, error) {
		route, err := gatewayConn.GatewayV1().UDPRoutes(namespace).Get(ctx, routeName, metav1.GetOptions{})
		if err != nil {
			return 0, gatewayv1.RouteStatus{}, err
		}
		return route.Generation, route.Status.RouteStatus, nil
	}
	probeScript := `i=1
while [ "$i" -le "$N" ]; do
  printf 'tf-acc-udp-%s\n' "$i" | nc -u -w 2 "$ADDR" "$PORT" > "/tmp/r.$i" 2>/dev/null &
  i=$((i + 1))
done
printf 'tf-acc-udp-neg\n' | nc -u -w 2 "$ADDR" "$NEG_PORT" > /tmp/neg 2>&1 &
wait
i=1
while [ "$i" -le "$N" ]; do
  echo "PROBE $i $(tr '\n' ' ' < "/tmp/r.$i")"
  i=$((i + 1))
done
echo "NEG $(tr '\n' ' ' < /tmp/neg)"
exit 0
`
	probe := func(state *terraform.State, expectedServices []string, expectedBackendCount string) error {
		if expectedBackendCount != "" {
			resourceState := state.RootModule().Resources[resourceName]
			if resourceState == nil || resourceState.Primary == nil {
				return fmt.Errorf("missing primary state for %s", resourceName)
			}
			if got := resourceState.Primary.Attributes["spec.rules.0.backend_refs.#"]; got != expectedBackendCount {
				return fmt.Errorf("UDPRoute state has backend_refs=%q, want %s", got, expectedBackendCount)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForGatewayRoute(ctx, gatewayConn, namespace, gatewayName, "udp", controllerName, getRouteStatus); err != nil {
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
			{Name: "PORT", Value: "5300"},
			{Name: "NEG_PORT", Value: "5301"},
			{Name: "N", Value: "20"},
		}
		return retryGatewayL4Probe(main, namespace, "registry.k8s.io/e2e-test-images/agnhost:2.67.0", probeScript, env, udpRouteCheckUDPProbe(expectedServices, true))
	}
	step1Check := func(state *terraform.State) error {
		return probe(state, []string{"echo-v1", "echo-v2"}, "")
	}
	step2Check := func(state *terraform.State) error {
		if err := assertGatewayRouteDataSourceAccepted(state, "data.kubernetes_gateway_udp_route_v1.test", controllerName); err != nil {
			return err
		}
		return probe(state, []string{"echo-v2"}, "")
	}
	step3Check := func(state *terraform.State) error {
		return probe(state, []string{"echo-v1"}, "1")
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

func udpRouteCheckUDPProbe(expectedServices []string, requireAll bool) func(string) error {
	return func(logs string) error {
		replies, negative := parseGatewayL4Probe(logs)
		if len(replies) != 20 {
			return fmt.Errorf("received %d UDPRoute probe replies, want 20: %s", len(replies), logs)
		}
		expected := make(map[string]bool, len(expectedServices))
		seen := make(map[string]bool, len(expectedServices))
		for _, service := range expectedServices {
			expected[service] = true
		}
		valid := 0
		for i, reply := range replies {
			if strings.TrimSpace(reply) == "" {
				continue
			}
			var decoded udpRouteEchoReply
			if err := json.NewDecoder(strings.NewReader(reply)).Decode(&decoded); err != nil {
				return fmt.Errorf("decoding UDPRoute probe %d: %w; reply: %s", i+1, err, reply)
			}
			if want := fmt.Sprintf("tf-acc-udp-%d\n", i+1); decoded.Request != want {
				return fmt.Errorf("UDPRoute probe %d echoed request %q, want %q", i+1, decoded.Request, want)
			}
			if !expected[decoded.Service] {
				return fmt.Errorf("UDPRoute probe %d returned service %q, want one of %v", i+1, decoded.Service, expectedServices)
			}
			valid++
			seen[decoded.Service] = true
		}
		if valid < 16 {
			return fmt.Errorf("received %d valid UDPRoute replies, want at least 16 of 20", valid)
		}
		if requireAll {
			for _, service := range expectedServices {
				if !seen[service] {
					return fmt.Errorf("weighted UDPRoute probe did not reach service %q", service)
				}
			}
		}
		if strings.Contains(negative, "{") {
			return fmt.Errorf("negative UDPRoute probe unexpectedly returned JSON: %s", negative)
		}
		return nil
	}
}

type udpRouteEchoReply struct {
	Request string `json:"request"`
	Service string `json:"service"`
}

func udpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, backends string) string {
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
            container_port = 8080
            protocol       = "UDP"
          }
          env {
            name  = "UDP_ECHO_SERVER"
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
      port        = 8080
      target_port = 8080
      protocol    = "UDP"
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
      name     = "udp"
      port     = 5300
      protocol = "UDP"
      allowed_routes = {
        kinds = [{
          kind = "UDPRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_gateway_udp_route_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.test.metadata[0].name
      section_name = "udp"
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
`, namespace, workload("echo_v1", "echo-v1"), workload("echo_v2", "echo-v2"), gatewayName, className, routeName, backends, udpRouteDataSourceConfig())
}
