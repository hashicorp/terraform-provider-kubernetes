// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	coreclient "k8s.io/client-go/kubernetes"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

const httpRouteUnattachedGateway = "tf-acc-unattached"

// TestAccHTTPRouteV1_lifecycle proves create, import, update, shrink-to-default,
// data-source parity, stable identity, and a clean post-apply plan.
func TestAccHTTPRouteV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	dataSourceName := "data.kubernetes_gateway_http_route_v1.test"
	testCase, client := testAccHTTPRouteResourceTestCase(t)
	baseConfig := httpRouteConfig(name, namespace, httpRouteMinimalSpec())
	updatedSpec := fmt.Sprintf(`
parent_refs = [
  { name = %q, section_name = "http" },
  { name = "tf-acc-unattached-second", section_name = "https" },
]
hostnames = ["app.example.test"]
rules = [{
  name = "updated"
  matches = [{
    path = { type = "PathPrefix", value = "/v1" }
    headers = [{ name = "x-version", value = "v1" }]
    query_params = [{ name = "release", value = "stable" }]
    method = "GET"
  }]
  backend_refs = [
    { name = "echo", port = 8080, weight = 2 },
    { name = "echo-v2", port = 8080, weight = 3 },
  ]
}]
`, httpRouteUnattachedGateway)
	updatedConfig := httpRouteConfig(name, namespace, updatedSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	defaultPath := knownvalue.ObjectExact(map[string]knownvalue.Check{
		"type":  knownvalue.StringExact("PathPrefix"),
		"value": knownvalue.StringExact("/"),
	})

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("HTTPRoute API and state UIDs differ")
		}
		if len(object.Spec.Hostnames) != 0 {
			return fmt.Errorf("hostnames remain after shrinking to minimal config: %#v", object.Spec.Hostnames)
		}
		if len(object.Spec.ParentRefs) != 1 {
			return fmt.Errorf("expected one parent reference after shrinking, got %#v", object.Spec.ParentRefs)
		}
		parent := object.Spec.ParentRefs[0]
		if string(parent.Name) != httpRouteUnattachedGateway || parent.Group == nil || string(*parent.Group) != "gateway.networking.k8s.io" || parent.Kind == nil || string(*parent.Kind) != "Gateway" || parent.SectionName != nil {
			return fmt.Errorf("unexpected minimal parent reference: %#v", parent)
		}
		if len(object.Spec.Rules) != 1 || len(object.Spec.Rules[0].BackendRefs) != 1 {
			return fmt.Errorf("expected one minimal rule and backend, got %#v", object.Spec.Rules)
		}
		backend := object.Spec.Rules[0].BackendRefs[0]
		if string(backend.Name) != "echo" || backend.Port == nil || int32(*backend.Port) != 8080 || backend.Group == nil || string(*backend.Group) != "" || backend.Kind == nil || string(*backend.Kind) != "Service" || backend.Weight == nil || *backend.Weight != 1 || len(backend.Filters) != 0 {
			return fmt.Errorf("unexpected minimal backend reference: %#v", backend)
		}
		if len(object.Spec.Rules[0].Matches) != 1 {
			return fmt.Errorf("expected one default match, got %#v", object.Spec.Rules[0].Matches)
		}
		path := object.Spec.Rules[0].Matches[0].Path
		if path == nil || path.Type == nil || string(*path.Type) != "PathPrefix" || path.Value == nil || *path.Value != "/" {
			return fmt.Errorf("unexpected default path match: %#v", path)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return nil
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("HTTPRoute API and state UIDs differ after update")
		}
		if len(object.Spec.Hostnames) != 1 || string(object.Spec.Hostnames[0]) != "app.example.test" {
			return fmt.Errorf("unexpected updated hostnames: %#v", object.Spec.Hostnames)
		}
		if len(object.Spec.ParentRefs) != 2 || object.Spec.ParentRefs[0].SectionName == nil || string(*object.Spec.ParentRefs[0].SectionName) != "http" || object.Spec.ParentRefs[1].SectionName == nil || string(*object.Spec.ParentRefs[1].SectionName) != "https" {
			return fmt.Errorf("unexpected updated parent references: %#v", object.Spec.ParentRefs)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name == nil || string(*object.Spec.Rules[0].Name) != "updated" || len(object.Spec.Rules[0].BackendRefs) != 2 || len(object.Spec.Rules[0].Matches) != 1 {
			return fmt.Errorf("unexpected updated rules: %#v", object.Spec.Rules)
		}
		match := object.Spec.Rules[0].Matches[0]
		if match.Path == nil || match.Path.Value == nil || *match.Path.Value != "/v1" || len(match.Headers) != 1 || string(match.Headers[0].Name) != "x-version" || match.Headers[0].Value != "v1" || len(match.QueryParams) != 1 || string(match.QueryParams[0].Name) != "release" || match.QueryParams[0].Value != "stable" || match.Method == nil || string(*match.Method) != "GET" {
			return fmt.Errorf("unexpected updated match: %#v", match)
		}
		if object.Spec.Rules[0].BackendRefs[0].Weight == nil || *object.Spec.Rules[0].BackendRefs[0].Weight != 2 || object.Spec.Rules[0].BackendRefs[1].Weight == nil || *object.Spec.Rules[0].BackendRefs[1].Weight != 3 {
			return fmt.Errorf("unexpected updated backend weights: %#v", object.Spec.Rules[0].BackendRefs)
		}
		return nil
	}

	firstStep := resource.TestStep{
		Config: baseConfig,
		Check: resource.ComposeAggregateTestCheckFunc(
			checkMinimal,
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", dataSourceName, "metadata.0.uid"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.parent_refs.0.group", dataSourceName, "spec.parent_refs.0.group"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.rules.0.backend_refs.0.name", dataSourceName, "spec.rules.0.backend_refs.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.rules.0.matches.0.path.value", dataSourceName, "spec.rules.0.matches.0.path.value"),
		),
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("gateway.networking.k8s.io")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Gateway")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Service")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("backend_refs").AtSliceIndex(0).AtMapKey("weight"), knownvalue.Int64Exact(1)),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("matches").AtSliceIndex(0).AtMapKey("path"), defaultPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status").AtMapKey("parents"), knownvalue.ListExact([]knownvalue.Check{})),
		},
		ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
	}
	updateStep := resource.TestStep{
		Config: updatedConfig,
		Check:  checkUpdated,
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
		},
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		},
	}
	shrinkStep := resource.TestStep{
		Config: baseConfig,
		Check:  checkMinimal,
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
		},
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		},
	}
	testCase.Steps = []resource.TestStep{
		firstStep,
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: baseConfig, PlanOnly: true},
		updateStep,
		shrinkStep,
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_advancedFields exercises every rule filter, backend-level
// filters, mirror percent-to-fraction updates, CORS, timeouts, and removals.
func TestAccHTTPRouteV1_advancedFields(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-advanced")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, client := testAccHTTPRouteResourceTestCase(t)
	percentConfig := httpRouteConfig(name, namespace, httpRouteAdvancedSpec(`percent = 25`))
	fractionConfig := httpRouteConfig(name, namespace, httpRouteAdvancedSpec(`fraction = { numerator = 1, denominator = 4 }`))
	minimalConfig := httpRouteConfig(name, namespace, httpRouteMinimalSpec())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	checkRemoved := func(*terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if len(object.Spec.Rules) != 1 || len(object.Spec.Rules[0].Filters) != 0 || object.Spec.Rules[0].Timeouts != nil || len(object.Spec.Rules[0].BackendRefs) != 1 || len(object.Spec.Rules[0].BackendRefs[0].Filters) != 0 {
			return fmt.Errorf("filters or timeouts remain after removal: %#v", object.Spec.Rules)
		}
		return nil
	}

	testCase.Steps = []resource.TestStep{
		{
			Config: percentConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters").AtSliceIndex(2).AtMapKey("request_mirror").AtMapKey("percent"), knownvalue.Int64Exact(25)),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters").AtSliceIndex(2).AtMapKey("request_mirror").AtMapKey("fraction"), knownvalue.Null()),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters").AtSliceIndex(5).AtMapKey("cors").AtMapKey("max_age"), knownvalue.Int64Exact(600)),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("timeouts"), knownvalue.ObjectExact(map[string]knownvalue.Check{
					"request": knownvalue.StringExact("10s"), "backend_request": knownvalue.StringExact("5s"),
				})),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config: fractionConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters").AtSliceIndex(2).AtMapKey("request_mirror").AtMapKey("percent"), knownvalue.Null()),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters").AtSliceIndex(2).AtMapKey("request_mirror").AtMapKey("fraction"), knownvalue.ObjectExact(map[string]knownvalue.Check{
					"numerator": knownvalue.Int64Exact(1), "denominator": knownvalue.Int64Exact(4),
				})),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: minimalConfig,
			Check:  checkRemoved,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("filters"), knownvalue.Null()),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("timeouts"), knownvalue.Null()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_defaults proves API defaults for omitted rule, match,
// parent, backend, path, and header fields and guards against perpetual diffs.
func TestAccHTTPRouteV1_defaults(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-defaults")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, _ := testAccHTTPRouteResourceTestCase(t)
	parent := fmt.Sprintf(`{ name = %q }`, httpRouteUnattachedGateway)
	implicitSpec := fmt.Sprintf(`
parent_refs = [%s]
rules = [
  { backend_refs = [{ name = "echo", port = 8080 }] },
  { matches = [{ headers = [{ name = "x-mode", value = "fast" }] }] },
]
`, parent)
	implicitConfig := httpRouteConfig(name, namespace, implicitSpec)
	explicitSpec := fmt.Sprintf(`
parent_refs = [{ group = "gateway.networking.k8s.io", kind = "Gateway", name = %q }]
rules = [
  {
    matches = [{ path = { type = "PathPrefix", value = "/" } }]
    backend_refs = [{ group = "", kind = "Service", name = "echo", port = 8080, weight = 1 }]
  },
  {
    matches = [{
      path = { type = "PathPrefix", value = "/" }
      headers = [{ name = "x-mode", type = "Exact", value = "fast" }]
    }]
  },
]
`, httpRouteUnattachedGateway)
	explicitConfig := httpRouteConfig(name, namespace, explicitSpec)
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	testCase.Steps = []resource.TestStep{
		{
			Config: httpRouteConfig(name, namespace, fmt.Sprintf("parent_refs = [{ name = %q }]", httpRouteUnattachedGateway)),
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules"), httpRouteDefaultRulesValue()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config: implicitConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(0).AtMapKey("matches"), httpRouteDefaultMatchesValue()),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(1).AtMapKey("matches").AtSliceIndex(0).AtMapKey("path"), httpRouteDefaultPathValue()),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("rules").AtSliceIndex(1).AtMapKey("matches").AtSliceIndex(0).AtMapKey("headers").AtSliceIndex(0).AtMapKey("type"), knownvalue.StringExact("Exact")),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config:            explicitConfig,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config:            implicitConfig,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_disappears deletes a managed HTTPRoute out of band and
// proves Read recreates it with a new UID.
func TestAccHTTPRouteV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, client := testAccHTTPRouteResourceTestCase(t)
	config := httpRouteResourceConfig(name, namespace, httpRouteMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(*terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			oldUID = string(object.UID)
			if err := conn.GatewayV1().HTTPRoutes(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
				return err
			}
			return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
				_, err := conn.GatewayV1().HTTPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return true, nil
				}
				return false, err
			})
		}, ExpectNonEmptyPlan: true},
		{Config: config, Check: func(state *terraform.State) error {
			uid := state.RootModule().Resources[resourceName].Primary.Attributes["metadata.0.uid"]
			if uid == "" || uid == oldUID {
				return fmt.Errorf("HTTPRoute was not recreated with a new UID")
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_generatedName proves the API-assigned name reaches state
// and the data source and survives import.
func TestAccHTTPRouteV1_generatedName(t *testing.T) {
	prefix := acctest.RandomWithPrefix("tf-acc-http-route-generated") + "-"
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, _ := testAccHTTPRouteResourceTestCase(t)
	config := httpRouteResourceConfigWithMetadata(fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, namespace), httpRouteMinimalSpec()) + httpRouteDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_http_route_v1.test", "metadata.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_http_route_v1.test", "metadata.0.uid"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_nameReplacement proves changing metadata.name replaces
// the HTTPRoute, changes its UID, and removes the old API object.
func TestAccHTTPRouteV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-old")
	newName := acctest.RandomWithPrefix("tf-acc-http-route-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, client := testAccHTTPRouteResourceTestCase(t)
	config := httpRouteConfig(name, namespace, httpRouteMinimalSpec())
	updated := httpRouteConfig(newName, namespace, httpRouteMinimalSpec())
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}},
		{Config: updated, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+newName),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_http_route_v1.test", "metadata.0.uid"),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old HTTPRoute %s/%s remains after replacement", namespace, name)
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_identity verifies namespaced identity values and import by
// identity, followed by a plan with no changes.
func TestAccHTTPRouteV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_http_route_v1.test"
	testCase, _ := testAccHTTPRouteResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := httpRouteResourceConfig(name, namespace, httpRouteMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("HTTPRoute"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccHTTPRouteV1_invalidConfig proves selected Gateway API CEL and schema
// validation errors are reported during planning.
func TestAccHTTPRouteV1_invalidConfig(t *testing.T) {
	for _, scenario := range []struct {
		name, spec, message string
	}{
		{
			name: "missingFilterMember",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "RequestHeaderModifier" }] }]`,
			message: `Missing\s+HTTPRoute\s+filter\s+member`,
		},
		{
			name: "unexpectedFilterMember",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "RequestHeaderModifier", response_header_modifier = { set = [{ name = "x-test", value = "bad" }] } }] }]`,
			message: `Unexpected\s+HTTPRoute\s+filter\s+member`,
		},
		{
			name: "duplicateFilter",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [
  { type = "RequestHeaderModifier", request_header_modifier = { set = [{ name = "x-a", value = "1" }] } },
  { type = "RequestHeaderModifier", request_header_modifier = { set = [{ name = "x-b", value = "2" }] } },
] }]`,
			message: `Duplicate\s+HTTPRoute\s+filter`,
		},
		{
			name: "conflictingFilters",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [
  { type = "RequestRedirect", request_redirect = { status_code = 301 } },
  { type = "URLRewrite", url_rewrite = { hostname = "rewrite.example.test" } },
] }]`,
			message: `Conflicting\s+HTTPRoute\s+filters`,
		},
		{
			name: "redirectWithBackends",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{
  filters = [{ type = "RequestRedirect", request_redirect = { status_code = 301 } }]
  backend_refs = [{ name = "echo", port = 8080 }]
}]`,
			message: `Conflicting\s+HTTPRoute\s+rule`,
		},
		{
			name: "replacePrefixMatch",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{
  matches = [{ path = { type = "Exact", value = "/v1" } }]
  filters = [{ type = "URLRewrite", url_rewrite = { path = { type = "ReplacePrefixMatch", replace_prefix_match = "/new" } } }]
}]`,
			message: `Invalid\s+HTTPRoute\s+ReplacePrefixMatch`,
		},
		{
			name: "pathModifier",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "URLRewrite", url_rewrite = { path = { type = "ReplaceFullPath", replace_prefix_match = "/new" } } }] }]`,
			message: `Invalid\s+HTTPRoute\s+path\s+modifier`,
		},
		{
			name: "mirrorSettings",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "RequestMirror", request_mirror = { backend_ref = { name = "shadow", port = 8080 }, percent = 25, fraction = { numerator = 1, denominator = 4 } } }] }]`,
			message: `Conflicting\s+HTTPRoute\s+mirror\s+settings`,
		},
		{
			name: "mirrorFraction",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "RequestMirror", request_mirror = { backend_ref = { name = "shadow", port = 8080 }, fraction = { numerator = 2, denominator = 1 } } }] }]`,
			message: `Invalid\s+HTTPRoute\s+mirror\s+fraction`,
		},
		{
			name: "missingBackendPort",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ backend_refs = [{ name = "echo" }] }]`,
			message: `Missing\s+HTTPRoute\s+backend\s+port`,
		},
		{
			name: "parentSectionConsistency",
			spec: `parent_refs = [
  { name = "tf-acc-same-parent", section_name = "http" },
  { name = "tf-acc-same-parent" },
]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]`,
			message: `(?s)Invalid\s+HTTPRoute\s+parent\s+references.*every\s+one\s+of\s+them\s+must\s+set\s+section_name`,
		},
		{
			name: "parentSectionUniqueness",
			spec: `parent_refs = [
  { name = "tf-acc-same-parent", section_name = "http" },
  { name = "tf-acc-same-parent", section_name = "http" },
]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]`,
			message: `(?s)Invalid\s+HTTPRoute\s+parent\s+references.*section_name\s+must\s+be\s+unique`,
		},
		{
			name: "duplicateName",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "RequestHeaderModifier", request_header_modifier = { set = [
  { name = "x-duplicate", value = "one" },
  { name = "x-duplicate", value = "two" },
] } }] }]`,
			message: `Duplicate\s+HTTPRoute\s+name`,
		},
		{
			name: "corsWildcard",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ filters = [{ type = "CORS", cors = { allow_origins = ["*", "https://app.example.test"] } }] }]`,
			message: `Invalid\s+HTTPRoute\s+CORS\s+wildcard`,
		},
		{
			name: "emptyRules",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = []`,
			message: `must\s+contain\s+at\s+least\s+1\s+elements`,
		},
		{
			name: "emptyMatches",
			spec: `parent_refs = [{ name = "tf-acc-unattached" }]
rules = [{ matches = [], backend_refs = [{ name = "echo", port = 8080 }] }]`,
			message: `must\s+contain\s+at\s+least\s+1\s+elements`,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-http-route-invalid")
			testCase, _ := testAccHTTPRouteResourceTestCase(t)
			testCase.Steps = []resource.TestStep{{
				Config:   httpRouteResourceConfig(name, "default", scenario.spec),
				PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccHTTPRouteV1_dataSourceNotFound proves a missing HTTPRoute lookup
// fails with the Gateway API resource not-found diagnostic.
func TestAccHTTPRouteV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-http-route-missing")
	testCase, _ := testAccHTTPRouteResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_http_route_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
}
`, name, "default"),
		PlanOnly: true, ExpectError: regexp.MustCompile(`httproutes\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

// testAccHTTPRouteResourceTestCase extends the Gateway TestCase destroy check
// to verify each managed HTTPRoute is absent from the API. PreCheck also needs
// the cluster to serve httproutes; see testAccPreCheckGatewayAPI.
func testAccHTTPRouteResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		precheckShared()
		testAccPreCheckGatewayAPI(t, "httproutes")
	}
	testCase.CheckDestroy = httpRouteCheckDestroy(testCase.CheckDestroy, client)
	return testCase, client
}

// httpRouteCheckDestroy chains the existing destroy check and checks managed
// HTTPRoute namespace/name IDs against the Gateway API.
func httpRouteCheckDestroy(checkShared func(*terraform.State) error, client func() (gatewayclient.Interface, error)) func(*terraform.State) error {
	return func(state *terraform.State) error {
		if checkShared != nil {
			if err := checkShared(state); err != nil {
				return err
			}
		}
		for address, resourceState := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || resourceState.Type != "kubernetes_gateway_http_route_v1" {
				continue
			}
			if resourceState.Primary == nil {
				return fmt.Errorf("missing primary state for %s", resourceState.Type)
			}
			namespace, name, ok := strings.Cut(resourceState.Primary.ID, "/")
			if !ok || namespace == "" || name == "" {
				return fmt.Errorf("invalid %s ID %q in destroy check", resourceState.Type, resourceState.Primary.ID)
			}
			conn, err := client()
			if err != nil {
				return err
			}
			_, err = conn.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			return fmt.Errorf("%s %s still exists", resourceState.Type, resourceState.Primary.ID)
		}
		return nil
	}
}

// httpRouteConfig combines a managed HTTPRoute and a data source that reads
// its resolved name and namespace.
func httpRouteConfig(name, namespace, specHCL string) string {
	return httpRouteResourceConfig(name, namespace, specHCL) + httpRouteDataSourceConfig()
}

// httpRouteResourceConfigWithMetadata builds a resource from caller-supplied
// metadata and spec HCL for named and generated-name cases.
func httpRouteResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_http_route_v1" "test" {
  metadata {
    %s
  }
  spec = {
    %s
  }
}
`, metadataHCL, specHCL)
}

// httpRouteResourceConfig builds an explicitly named HTTPRoute in a namespace.
func httpRouteResourceConfig(name, namespace, specHCL string) string {
	return httpRouteResourceConfigWithMetadata(fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), specHCL)
}

// httpRouteDataSourceConfig reads the route using the name and namespace
// resolved from the managed resource.
func httpRouteDataSourceConfig() string {
	return `
data "kubernetes_gateway_http_route_v1" "test" {
  metadata {
    name      = kubernetes_gateway_http_route_v1.test.metadata[0].name
    namespace = kubernetes_gateway_http_route_v1.test.metadata[0].namespace
  }
}
`
}

// httpRouteMinimalSpec returns a CRD-only route with one unattached parent and
// a Service backend whose API defaults are observable.
func httpRouteMinimalSpec() string {
	return fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 8080 }] }]
`, httpRouteUnattachedGateway)
}

// httpRouteAdvancedSpec returns filters at rule and backend levels and keeps
// RequestRedirect separate from a rule that has backends.
func httpRouteAdvancedSpec(mirrorSettings string) string {
	return fmt.Sprintf(`
parent_refs = [{ name = %q }]
rules = [
  {
    name = "advanced"
    matches = [{ path = { type = "PathPrefix", value = "/advanced" } }]
    filters = [
      { type = "RequestHeaderModifier", request_header_modifier = { set = [{ name = "x-request", value = "set" }], add = [{ name = "x-added", value = "yes" }], remove = ["x-remove"] } },
      { type = "ResponseHeaderModifier", response_header_modifier = { set = [{ name = "x-response", value = "set" }], add = [{ name = "x-response-added", value = "yes" }], remove = ["x-response-remove"] } },
      { type = "RequestMirror", request_mirror = { backend_ref = { name = "shadow", port = 8080 }, %s } },
      { type = "URLRewrite", url_rewrite = { hostname = "rewrite.example.test", path = { type = "ReplacePrefixMatch", replace_prefix_match = "/rewritten" } } },
      { type = "ExtensionRef", extension_ref = { group = "example.com", kind = "FilterConfig", name = "settings" } },
      { type = "CORS", cors = { allow_origins = ["https://app.example.test"], allow_credentials = true, allow_methods = ["GET"], allow_headers = ["x-request"], expose_headers = ["x-response"], max_age = 600 } },
    ]
    backend_refs = [{ name = "echo", port = 8080, filters = [
      { type = "RequestHeaderModifier", request_header_modifier = { add = [{ name = "x-backend", value = "yes" }] } },
      { type = "URLRewrite", url_rewrite = { hostname = "backend.example.test" } },
    ] }]
    timeouts = { request = "10s", backend_request = "5s" }
  },
  {
    name = "redirect"
    matches = [{ path = { type = "Exact", value = "/redirect" } }]
    filters = [{ type = "RequestRedirect", request_redirect = { path = { type = "ReplaceFullPath", replace_full_path = "/app" }, status_code = 301 } }]
  },
]
`, httpRouteUnattachedGateway, mirrorSettings)
}

// httpRouteDefaultPathValue describes the exact API default path object.
func httpRouteDefaultPathValue() knownvalue.Check {
	return knownvalue.ObjectExact(map[string]knownvalue.Check{
		"type": knownvalue.StringExact("PathPrefix"), "value": knownvalue.StringExact("/"),
	})
}

// httpRouteDefaultMatchesValue describes the default match and its null peers.
func httpRouteDefaultMatchesValue() knownvalue.Check {
	return knownvalue.ListExact([]knownvalue.Check{
		knownvalue.ObjectExact(map[string]knownvalue.Check{
			"path": httpRouteDefaultPathValue(), "headers": knownvalue.Null(),
			"query_params": knownvalue.Null(), "method": knownvalue.Null(),
		}),
	})
}

// httpRouteDefaultRulesValue describes the API default rule with a default
// match and null filters, backends, name, and timeouts.
func httpRouteDefaultRulesValue() knownvalue.Check {
	return knownvalue.ListExact([]knownvalue.Check{
		knownvalue.ObjectExact(map[string]knownvalue.Check{
			"name": knownvalue.Null(), "matches": httpRouteDefaultMatchesValue(),
			"filters": knownvalue.Null(), "backend_refs": knownvalue.Null(), "timeouts": knownvalue.Null(),
		}),
	})
}

// TestAccHTTPRouteV1_trafficFlow is opt-in because it requires a running
// Gateway controller and verifies routed HTTP traffic through its data plane.
func TestAccHTTPRouteV1_trafficFlow(t *testing.T) {
	className := os.Getenv("KUBE_GATEWAY_CLASS_NAME")
	if className == "" {
		t.Skip("set KUBE_GATEWAY_CLASS_NAME to an accepted GatewayClass whose controller is running")
	}

	testCase, gatewayClient, mainClient := testAccHTTPRouteTrafficFlowTestCase(t)
	// The preflight below reads the GatewayClass before the TestCase PreCheck
	// runs, so the CRDs are checked here rather than in PreCheck.
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "httproutes")
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	class, err := gatewayConn.GatewayV1().GatewayClasses().Get(context.Background(), className, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading GatewayClass %q: %v", className, err)
	}
	accepted := false
	for _, condition := range class.Status.Conditions {
		if condition.Type == "Accepted" && condition.Status == metav1.ConditionTrue {
			accepted = true
			break
		}
	}
	if !accepted {
		t.Fatalf("GatewayClass %q is not Accepted=True", className)
	}
	controllerName := string(class.Spec.ControllerName)

	namespace := acctest.RandomWithPrefix("tf-acc-hr-flow")
	gatewayName := acctest.RandomWithPrefix("tf-acc-hr-gateway")
	routeName := acctest.RandomWithPrefix("tf-acc-hr-route")
	resourceName := "kubernetes_gateway_http_route_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	config := func(path string, filter bool, backends string) string {
		return httpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, path, filter, backends)
	}
	step1Config := config("/app", true, `[{ name = "echo-v1", port = 8080 }]`)
	step2Config := config("/app", true, `[
  { name = "echo-v1", port = 8080, weight = 0 },
  { name = "echo-v2", port = 8080, weight = 1 },
]`)
	step3Config := config("/v2", false, `[
  { name = "echo-v1", port = 8080, weight = 0 },
  { name = "echo-v2", port = 8080, weight = 1 },
]`)

	waitAndGetAddress := func(ctx context.Context) (string, error) {
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, namespace, gatewayName, routeName, controllerName); err != nil {
			return "", err
		}
		return httpRouteGatewayAddress(gatewayConn, namespace, gatewayName)
	}
	step1Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		address, err := waitAndGetAddress(ctx)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/app", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 {
				return fmt.Errorf("GET /app returned HTTP %d", result.StatusCode)
			}
			if !strings.HasPrefix(result.Response.Pod, "echo-v1-") {
				return fmt.Errorf("GET /app reached pod %q, want an echo-v1 pod", result.Response.Pod)
			}
			if values := result.Response.Headers["X-Tf-Route"]; len(values) != 1 || values[0] != "app" {
				return fmt.Errorf("GET /app returned X-Tf-Route values %#v", values)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/nothing", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("GET /nothing returned HTTP %d, want 404", result.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, namespace, address, "other.example.test", "/app", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("GET /app with an unmatched Host returned HTTP %d, want 404", result.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/old", func(result httpRouteProbeResult) error {
			if result.StatusCode != 301 {
				return fmt.Errorf("GET /old returned HTTP %d, want 301", result.StatusCode)
			}
			if !strings.HasSuffix(result.Location, "/app") {
				return fmt.Errorf("GET /old returned Location %q, want a URL ending in /app", result.Location)
			}
			return nil
		})
	}
	step2Check := func(state *terraform.State) error {
		if err := assertHTTPRouteDataSourceAccepted(state, controllerName); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		address, err := waitAndGetAddress(ctx)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		for request := 1; request <= 10; request++ {
			if err := retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/app", func(result httpRouteProbeResult) error {
				if result.StatusCode != 200 {
					return fmt.Errorf("request %d to /app returned HTTP %d", request, result.StatusCode)
				}
				if !strings.HasPrefix(result.Response.Pod, "echo-v2-") {
					return fmt.Errorf("request %d to /app reached pod %q, want an echo-v2 pod", request, result.Response.Pod)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	}
	step3Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		address, err := waitAndGetAddress(ctx)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/app", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("GET /app after path update returned HTTP %d, want 404", result.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, namespace, address, "app.example.test", "/v2", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 {
				return fmt.Errorf("GET /v2 returned HTTP %d, want 200", result.StatusCode)
			}
			if values := result.Response.Headers["X-Tf-Route"]; len(values) != 0 {
				return fmt.Errorf("GET /v2 unexpectedly returned X-Tf-Route values %#v", values)
			}
			return nil
		})
	}

	testCase.Steps = []resource.TestStep{
		{Config: step1Config, Check: step1Check, ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
		{Config: step2Config, Check: step2Check, ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
		{Config: step3Config, Check: step3Check, ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// testAccHTTPRouteTrafficFlowTestCase builds one muxed provider whose Gateway
// and core clients are shared by preflight, API checks, probes, and teardown.
func testAccHTTPRouteTrafficFlowTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error), func() (coreclient.Interface, error)) {
	t.Helper()
	p := kubernetes.Provider()
	gatewayClient := func() (gatewayclient.Interface, error) {
		meta, ok := p.Meta().(kubernetes.GatewayClientsets)
		if !ok {
			return nil, fmt.Errorf("Gateway provider metadata is unavailable")
		}
		return meta.GatewayClientset()
	}
	mainClient := func() (coreclient.Interface, error) {
		meta, ok := p.Meta().(kubernetes.KubeClientsets)
		if !ok {
			return nil, fmt.Errorf("Kubernetes provider metadata is unavailable")
		}
		return meta.MainClientset()
	}
	if diags := p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil)); diags.HasError() {
		t.Fatalf("configuring Kubernetes provider: %v", diags)
	}
	checkGatewaysGone := func(state *terraform.State) error {
		for address, resourceState := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || resourceState.Type != "kubernetes_gateway_v1" {
				continue
			}
			if resourceState.Primary == nil {
				return fmt.Errorf("missing primary state for %s", resourceState.Type)
			}
			namespace, name, ok := strings.Cut(resourceState.Primary.ID, "/")
			if !ok || namespace == "" || name == "" {
				return fmt.Errorf("invalid %s ID %q in destroy check", resourceState.Type, resourceState.Primary.ID)
			}
			conn, err := gatewayClient()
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
			return fmt.Errorf("%s %s still exists", resourceState.Type, resourceState.Primary.ID)
		}
		return nil
	}
	testCase := resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"kubernetes": func() (tfprotov6.ProviderServer, error) {
				return mux.MuxServerWithProvider(context.Background(), "test", p)
			},
		},
		CheckDestroy: httpRouteCheckDestroy(checkGatewaysGone, gatewayClient),
	}
	return testCase, gatewayClient, mainClient
}

// httpRouteTrafficFlowConfig configures an isolated namespace, echo workloads,
// Gateway, HTTPRoute, and data source for one traffic-flow plan.
func httpRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, path string, filter bool, backends string) string {
	filterHCL := ""
	if filter {
		filterHCL = `filters = [{
  type = "RequestHeaderModifier"
  request_header_modifier = { set = [{ name = "x-tf-route", value = "app" }] }
}]`
	}
	return fmt.Sprintf(`
resource "kubernetes_namespace_v1" "test" {
  metadata { name = "%s" }
}

resource "kubernetes_deployment_v1" "echo_v1" {
  metadata {
    name      = "echo-v1"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    replicas = 1
    selector { match_labels = { app = "echo-v1" } }
    template {
      metadata { labels = { app = "echo-v1" } }
      spec {
        container {
          name  = "echo"
          image = "registry.k8s.io/gateway-api/echo-basic:v1.5.1"
          port { container_port = 3000 }
          env {
            name = "POD_NAME"
            value_from {
              field_ref { field_path = "metadata.name" }
            }
          }
          env {
            name = "NAMESPACE"
            value_from {
              field_ref { field_path = "metadata.namespace" }
            }
          }
        }
      }
    }
  }
}

resource "kubernetes_deployment_v1" "echo_v2" {
  metadata {
    name      = "echo-v2"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    replicas = 1
    selector { match_labels = { app = "echo-v2" } }
    template {
      metadata { labels = { app = "echo-v2" } }
      spec {
        container {
          name  = "echo"
          image = "registry.k8s.io/gateway-api/echo-basic:v1.5.1"
          port { container_port = 3000 }
          env {
            name = "POD_NAME"
            value_from {
              field_ref { field_path = "metadata.name" }
            }
          }
          env {
            name = "NAMESPACE"
            value_from {
              field_ref { field_path = "metadata.namespace" }
            }
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "echo_v1" {
  metadata {
    name      = "echo-v1"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    selector = { app = "echo-v1" }
    port {
      port        = 8080
      target_port = 3000
    }
  }
}

resource "kubernetes_service_v1" "echo_v2" {
  metadata {
    name      = "echo-v2"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    selector = { app = "echo-v2" }
    port {
      port        = 8080
      target_port = 3000
    }
  }
}

resource "kubernetes_gateway_v1" "test" {
  metadata {
    name      = "%s"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    gateway_class_name = "%s"
    listeners          = [{ name = "http", port = 80, protocol = "HTTP", hostname = "*.example.test" }]
  }
}

resource "kubernetes_gateway_http_route_v1" "test" {
  metadata {
    name      = "%s"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{ name = kubernetes_gateway_v1.test.metadata[0].name, section_name = "http" }]
    hostnames   = ["app.example.test"]
    rules = [
      {
        name    = "app"
        matches = [{ path = { type = "PathPrefix", value = "%s" } }]
        %s
        backend_refs = %s
      },
      {
        name    = "legacy"
        matches = [{ path = { type = "Exact", value = "/old" } }]
        filters = [{ type = "RequestRedirect", request_redirect = { path = { type = "ReplaceFullPath", replace_full_path = "/app" }, status_code = 301 } }]
      },
    ]
  }
  depends_on = [kubernetes_deployment_v1.echo_v1, kubernetes_deployment_v1.echo_v2, kubernetes_service_v1.echo_v1, kubernetes_service_v1.echo_v2]
}

%s
`, namespace, gatewayName, className, routeName, path, filterHCL, backends, httpRouteDataSourceConfig())
}

// waitForHTTPRouteAndGateway waits for current-generation programming,
// listener attachment, and accepted/resolved HTTPRoute parent conditions.
func waitForHTTPRouteAndGateway(ctx context.Context, client gatewayclient.Interface, namespace, gatewayName, routeName, controllerName string) error {
	return wait.PollUntilContextTimeout(ctx, 3*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		gateway, err := client.GatewayV1().Gateways(namespace).Get(ctx, gatewayName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, err
		}
		programmed := false
		for _, condition := range gateway.Status.Conditions {
			if string(condition.Type) == "Programmed" && condition.Status == metav1.ConditionTrue && condition.ObservedGeneration == gateway.Generation {
				programmed = true
				break
			}
		}
		attached := false
		for _, listener := range gateway.Status.Listeners {
			if string(listener.Name) == "http" && listener.AttachedRoutes == 1 {
				attached = true
				break
			}
		}
		if !programmed || !attached || len(gateway.Status.Addresses) == 0 {
			return false, nil
		}
		route, err := client.GatewayV1().HTTPRoutes(namespace).Get(ctx, routeName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, err
		}
		for _, parent := range route.Status.Parents {
			if string(parent.ControllerName) != controllerName {
				continue
			}
			accepted, resolved := false, false
			for _, condition := range parent.Conditions {
				if condition.ObservedGeneration != route.Generation || condition.Status != metav1.ConditionTrue {
					continue
				}
				switch string(condition.Type) {
				case "Accepted":
					accepted = true
				case "ResolvedRefs":
					resolved = true
				}
			}
			if accepted && resolved {
				return true, nil
			}
		}
		return false, nil
	})
}

// httpRouteGatewayAddress reads the live assigned Gateway address for probes.
func httpRouteGatewayAddress(client gatewayclient.Interface, namespace, gatewayName string) (string, error) {
	gateway, err := client.GatewayV1().Gateways(namespace).Get(context.Background(), gatewayName, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	if len(gateway.Status.Addresses) == 0 || gateway.Status.Addresses[0].Value == "" {
		return "", fmt.Errorf("Gateway %s/%s has no assigned status address", namespace, gatewayName)
	}
	return string(gateway.Status.Addresses[0].Value), nil
}

// assertHTTPRouteDataSourceAccepted finds the parent status for the selected
// controller and requires its Accepted condition to be True.
func assertHTTPRouteDataSourceAccepted(state *terraform.State, controllerName string) error {
	dataSource := state.RootModule().Resources["data.kubernetes_gateway_http_route_v1.test"]
	if dataSource == nil || dataSource.Primary == nil {
		return fmt.Errorf("HTTPRoute data source is missing from state")
	}
	attributes := dataSource.Primary.Attributes
	parentCount, err := strconv.Atoi(attributes["status.parents.#"])
	if err != nil {
		return fmt.Errorf("reading HTTPRoute data-source parent count: %w", err)
	}
	for parentIndex := 0; parentIndex < parentCount; parentIndex++ {
		prefix := fmt.Sprintf("status.parents.%d", parentIndex)
		if attributes[prefix+".controller_name"] != controllerName {
			continue
		}
		conditionCount, err := strconv.Atoi(attributes[prefix+".conditions.#"])
		if err != nil {
			return fmt.Errorf("reading conditions for controller %q: %w", controllerName, err)
		}
		for conditionIndex := 0; conditionIndex < conditionCount; conditionIndex++ {
			conditionPrefix := fmt.Sprintf("%s.conditions.%d", prefix, conditionIndex)
			if attributes[conditionPrefix+".type"] == "Accepted" && attributes[conditionPrefix+".status"] == "True" {
				return nil
			}
		}
		return fmt.Errorf("HTTPRoute data source has no Accepted=True condition for controller %q", controllerName)
	}
	return fmt.Errorf("HTTPRoute data source has no parent status for controller %q", controllerName)
}

// httpRouteProbeResult captures the status, headers, and JSON returned by one probe.
type httpRouteProbeResult struct {
	StatusCode int
	Location   string
	Body       []byte
	Response   struct {
		Path      string              `json:"path"`
		Host      string              `json:"host"`
		Method    string              `json:"method"`
		Headers   map[string][]string `json:"headers"`
		Namespace string              `json:"namespace"`
		Pod       string              `json:"pod"`
	}
}

// retryHTTPRouteProbe starts a fresh Pod for each assertion attempt until the
// expected response arrives or the three-minute convergence deadline expires.
func retryHTTPRouteProbe(client coreclient.Interface, namespace, address, host, path string, check func(httpRouteProbeResult) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var lastError error
	err := wait.PollUntilContextTimeout(ctx, 5*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		result, err := runHTTPRouteProbe(ctx, client, namespace, address, host, path)
		if err != nil {
			lastError = err
			return false, nil
		}
		if err := check(result); err != nil {
			lastError = err
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		if lastError != nil {
			return fmt.Errorf("HTTPRoute probe did not converge: %w; last assertion: %v", err, lastError)
		}
		return fmt.Errorf("HTTPRoute probe did not converge: %w", err)
	}
	return nil
}

// runHTTPRouteProbe executes one curl request in a temporary Pod, records its
// response, and deletes the Pod with zero grace after collecting logs.
func runHTTPRouteProbe(ctx context.Context, client coreclient.Interface, namespace, address, host, path string) (httpRouteProbeResult, error) {
	var result httpRouteProbeResult
	target := net.JoinHostPort(address, "80")
	name := acctest.RandomWithPrefix("tf-acc-hr-probe")
	script := `set -eu
curl --silent --show-error --dump-header /tmp/headers --output /tmp/body --write-out "STATUS:%{http_code}\n" --header "Host: ${REQUEST_HOST}" "http://${GATEWAY_HOSTPORT}${REQUEST_PATH}"
printf "HEADERS:\n"
cat /tmp/headers
printf "\nBODY:\n"
cat /tmp/body
printf "\n"
`
	pod, err := client.CoreV1().Pods(namespace).Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"app": "tf-acc-hr-probe"}},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name: "probe", Image: "curlimages/curl:8.23.0", Command: []string{"sh", "-c", script},
				Env: []corev1.EnvVar{
					{Name: "GATEWAY_HOSTPORT", Value: target}, {Name: "REQUEST_HOST", Value: host}, {Name: "REQUEST_PATH", Value: path},
				},
			}},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return result, fmt.Errorf("creating HTTPRoute probe Pod: %w", err)
	}
	defer func() {
		zero := int64(0)
		_ = client.CoreV1().Pods(namespace).Delete(context.Background(), pod.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero})
	}()
	podCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = wait.PollUntilContextTimeout(podCtx, 2*time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		current, err := client.CoreV1().Pods(namespace).Get(ctx, pod.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return current.Status.Phase == corev1.PodSucceeded || current.Status.Phase == corev1.PodFailed, nil
	})
	if err != nil {
		return result, fmt.Errorf("waiting for HTTPRoute probe Pod %s: %w", pod.Name, err)
	}
	current, err := client.CoreV1().Pods(namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return result, fmt.Errorf("reading HTTPRoute probe Pod %s: %w", pod.Name, err)
	}
	logs, err := client.CoreV1().Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	if err != nil {
		return result, fmt.Errorf("reading HTTPRoute probe Pod %s logs: %w", pod.Name, err)
	}
	if current.Status.Phase != corev1.PodSucceeded {
		return result, fmt.Errorf("HTTPRoute probe Pod %s ended in %s: %s", pod.Name, current.Status.Phase, strings.TrimSpace(string(logs)))
	}
	statusLine, responseText, ok := strings.Cut(string(logs), "\n")
	if !ok || !strings.HasPrefix(statusLine, "STATUS:") {
		return result, fmt.Errorf("HTTPRoute probe Pod %s returned malformed logs: %s", pod.Name, strings.TrimSpace(string(logs)))
	}
	result.StatusCode, err = strconv.Atoi(strings.TrimPrefix(statusLine, "STATUS:"))
	if err != nil {
		return result, fmt.Errorf("parsing HTTPRoute probe status %q: %w", statusLine, err)
	}
	headerText, bodyText, ok := strings.Cut(responseText, "\nBODY:\n")
	if !ok {
		return result, fmt.Errorf("HTTPRoute probe Pod %s did not return a response body marker: %s", pod.Name, strings.TrimSpace(string(logs)))
	}
	for _, line := range strings.Split(headerText, "\n") {
		if key, value, found := strings.Cut(strings.TrimSpace(line), ":"); found && strings.EqualFold(key, "Location") {
			result.Location = strings.TrimSpace(value)
		}
	}
	result.Body = []byte(strings.TrimSpace(bodyText))
	if result.StatusCode == 200 && len(result.Body) > 0 {
		if err := json.Unmarshal(result.Body, &result.Response); err != nil {
			return result, fmt.Errorf("decoding echo-basic response: %w; body: %s", err, result.Body)
		}
	}
	return result, nil
}
