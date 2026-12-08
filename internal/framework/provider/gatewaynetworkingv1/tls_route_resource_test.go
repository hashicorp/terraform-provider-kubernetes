// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"regexp"
	"strconv"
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
	coreclient "k8s.io/client-go/kubernetes"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

// TestAccTLSRouteV1_lifecycle proves create, import, update, shrink-to-empty,
// data-source parity, stable identity, and a clean post-apply plan.
func TestAccTLSRouteV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route")
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	dataSourceName := "data.kubernetes_gateway_tls_route_v1.test"
	testCase, client := testAccTLSRouteResourceTestCase(t)
	minimalSpec := tlsRouteMinimalSpec()
	baseConfig := tlsRouteConfig(name, namespace, minimalSpec)
	updatedSpec := fmt.Sprintf(`
parent_refs = [
  { name = %q, section_name = "tls-a", port = 443 },
  { name = %q, section_name = "tls-b" },
]
hostnames = ["foo.example.com", "*.example.com"]
rules = [{
  name = "main"
  backend_refs = [
    { name = "echo", port = 8443, weight = 3 },
    { name = "echo-canary", port = 8443, weight = 0 },
    { group = "example.com", kind = "Backend", name = "custom" },
    { name = "echo", namespace = "other", port = 8443 },
  ]
}]
`, httpRouteUnattachedGateway, httpRouteUnattachedGateway)
	updatedConfig := tlsRouteConfig(name, namespace, updatedSpec)
	shrinkSpec := `
parent_refs = []
hostnames = ["bar.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]
`
	shrinkConfig := tlsRouteConfig(name, namespace, shrinkSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TLSRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TLSRoute API and state UIDs differ")
		}
		if len(object.Spec.ParentRefs) != 1 || len(object.Spec.Hostnames) != 1 || string(object.Spec.Hostnames[0]) != "foo.example.com" {
			return fmt.Errorf("unexpected minimal TLSRoute spec: %#v", object.Spec)
		}
		parent := object.Spec.ParentRefs[0]
		if string(parent.Name) != httpRouteUnattachedGateway || parent.Group == nil || string(*parent.Group) != "gateway.networking.k8s.io" || parent.Kind == nil || string(*parent.Kind) != "Gateway" {
			return fmt.Errorf("unexpected minimal parent reference: %#v", parent)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name != nil || len(object.Spec.Rules[0].BackendRefs) != 1 {
			return fmt.Errorf("unexpected minimal TLSRoute rules: %#v", object.Spec.Rules)
		}
		backend := object.Spec.Rules[0].BackendRefs[0]
		if string(backend.Name) != "echo" || backend.Port == nil || int32(*backend.Port) != 8443 || backend.Group == nil || string(*backend.Group) != "" || backend.Kind == nil || string(*backend.Kind) != "Service" || backend.Weight == nil || *backend.Weight != 1 {
			return fmt.Errorf("unexpected minimal backend reference: %#v", backend)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		return assertTLSRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TLSRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TLSRoute API and state UIDs differ after update")
		}
		if len(object.Spec.Hostnames) != 2 || string(object.Spec.Hostnames[0]) != "foo.example.com" || string(object.Spec.Hostnames[1]) != "*.example.com" {
			return fmt.Errorf("unexpected updated hostnames: %#v", object.Spec.Hostnames)
		}
		if len(object.Spec.ParentRefs) != 2 || object.Spec.ParentRefs[0].SectionName == nil || string(*object.Spec.ParentRefs[0].SectionName) != "tls-a" || object.Spec.ParentRefs[0].Port == nil || int32(*object.Spec.ParentRefs[0].Port) != 443 || object.Spec.ParentRefs[1].SectionName == nil || string(*object.Spec.ParentRefs[1].SectionName) != "tls-b" {
			return fmt.Errorf("unexpected updated parent references: %#v", object.Spec.ParentRefs)
		}
		if len(object.Spec.Rules) != 1 || object.Spec.Rules[0].Name == nil || string(*object.Spec.Rules[0].Name) != "main" || len(object.Spec.Rules[0].BackendRefs) != 4 {
			return fmt.Errorf("unexpected updated rules: %#v", object.Spec.Rules)
		}
		backends := object.Spec.Rules[0].BackendRefs
		if backends[0].Weight == nil || *backends[0].Weight != 3 || backends[1].Weight == nil || *backends[1].Weight != 0 {
			return fmt.Errorf("unexpected updated backend weights: %#v", backends)
		}
		if backends[2].Group == nil || string(*backends[2].Group) != "example.com" || backends[2].Kind == nil || string(*backends[2].Kind) != "Backend" || backends[2].Port != nil || string(backends[2].Name) != "custom" {
			return fmt.Errorf("unexpected custom backend reference: %#v", backends[2])
		}
		if backends[3].Namespace == nil || string(*backends[3].Namespace) != "other" || backends[3].Port == nil || int32(*backends[3].Port) != 8443 {
			return fmt.Errorf("unexpected cross-namespace backend reference: %#v", backends[3])
		}
		return assertTLSRouteDataSourceSpecMatches(state, resourceName, dataSourceName)
	}

	checkShrink := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().TLSRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("TLSRoute API and state UIDs differ after shrinking")
		}
		if len(object.Spec.ParentRefs) != 0 || len(object.Spec.Hostnames) != 1 || string(object.Spec.Hostnames[0]) != "bar.example.com" || len(object.Spec.Rules) != 1 || len(object.Spec.Rules[0].BackendRefs) != 1 || object.Spec.Rules[0].Name != nil {
			return fmt.Errorf("unexpected shrunk TLSRoute spec: %#v", object.Spec)
		}
		if len(object.Status.Parents) != 0 {
			return fmt.Errorf("expected empty status.parents without a controller, got %#v", object.Status.Parents)
		}
		// The data source has no configuration, so it reads the parentRefs the
		// API omits as null, while the resource keeps the configured [].
		return assertTLSRouteDataSourceSpecMatches(state, resourceName, dataSourceName, "spec.parent_refs.#")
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
			Config: updatedConfig,
			Check:  checkUpdated,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("hostnames"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("foo.example.com"), knownvalue.StringExact("*.example.com")})),
			},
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

// TestAccTLSRouteV1_defaults proves omitted parent and backend fields receive
// the Gateway API defaults and that writing those defaults is a no-op.
func TestAccTLSRouteV1_defaults(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route-defaults")
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	testCase, _ := testAccTLSRouteResourceTestCase(t)
	implicitSpec := fmt.Sprintf(`
parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]
`, httpRouteUnattachedGateway)
	explicitSpec := fmt.Sprintf(`
parent_refs = [{ group = "gateway.networking.k8s.io", kind = "Gateway", name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo", port = 8443, weight = 1 }] }]
`, httpRouteUnattachedGateway)
	implicitConfig := tlsRouteConfig(name, namespace, implicitSpec)
	explicitConfig := tlsRouteConfig(name, namespace, explicitSpec)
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

// TestAccTLSRouteV1_disappears deletes a managed TLSRoute out of band and
// proves Read recreates it with a new UID.
func TestAccTLSRouteV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	testCase, client := testAccTLSRouteResourceTestCase(t)
	config := tlsRouteResourceConfig(name, namespace, tlsRouteMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(*terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().TLSRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			oldUID = string(object.UID)
			if err := conn.GatewayV1().TLSRoutes(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
				return err
			}
			return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
				_, err := conn.GatewayV1().TLSRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return true, nil
				}
				return false, err
			})
		}, ExpectNonEmptyPlan: true},
		{Config: config, Check: func(state *terraform.State) error {
			resourceState := state.RootModule().Resources[resourceName]
			if resourceState == nil || resourceState.Primary == nil {
				return fmt.Errorf("missing primary state for %s", resourceName)
			}
			uid := resourceState.Primary.Attributes["metadata.0.uid"]
			if uid == "" || uid == oldUID {
				return fmt.Errorf("TLSRoute was not recreated with a new UID")
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTLSRouteV1_generatedName proves the API-assigned name reaches state
// and the data source and survives import.
func TestAccTLSRouteV1_generatedName(t *testing.T) {
	prefix := acctest.RandomWithPrefix("tf-acc-tls-route-generated") + "-"
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	testCase, _ := testAccTLSRouteResourceTestCase(t)
	config := tlsRouteResourceConfigWithMetadata(fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, namespace), tlsRouteMinimalSpec()) + tlsRouteDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_tls_route_v1.test", "metadata.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_tls_route_v1.test", "metadata.0.uid"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTLSRouteV1_nameReplacement proves changing metadata.name replaces
// the TLSRoute, changes its UID, and removes the old API object.
func TestAccTLSRouteV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route-old")
	newName := acctest.RandomWithPrefix("tf-acc-tls-route-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	testCase, client := testAccTLSRouteResourceTestCase(t)
	config := tlsRouteConfig(name, namespace, tlsRouteMinimalSpec())
	updated := tlsRouteConfig(newName, namespace, tlsRouteMinimalSpec())
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}},
		{Config: updated, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+newName),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_tls_route_v1.test", "metadata.0.uid"),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().TLSRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old TLSRoute %s/%s remains after replacement", namespace, name)
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTLSRouteV1_identity verifies namespaced identity values and import by
// identity, followed by a plan with no changes.
func TestAccTLSRouteV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	testCase, _ := testAccTLSRouteResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := tlsRouteResourceConfig(name, namespace, tlsRouteMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("TLSRoute"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccTLSRouteV1_invalidConfig proves selected schema and Gateway API
// validation errors are reported during planning.
func TestAccTLSRouteV1_invalidConfig(t *testing.T) {
	tooManyHostnames := make([]string, 1025)
	for i := range tooManyHostnames {
		tooManyHostnames[i] = fmt.Sprintf("%q", fmt.Sprintf("h%d.example.com", i))
	}
	tooManyBackends := make([]string, 17)
	for i := range tooManyBackends {
		tooManyBackends[i] = fmt.Sprintf(`{ name = "echo-%d", port = 8443 }`, i)
	}
	tooManyParents := make([]string, 33)
	for i := range tooManyParents {
		tooManyParents[i] = fmt.Sprintf(`{ name = "tf-acc-unattached-%d" }`, i)
	}
	longHostname := strings.Join([]string{strings.Repeat("a", 63), strings.Repeat("b", 63), strings.Repeat("c", 63), strings.Repeat("d", 62)}, ".")
	minimalSpec := tlsRouteMinimalSpec()
	for _, scenario := range []struct {
		name, spec, message string
	}{
		{
			name: "hostnamesMissing",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)attribute\s+"hostnames"\s+is\s+required`,
		},
		{
			name: "hostnamesEmpty",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = []
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.hostnames.*at\s+least\s+1\s+elements`,
		},
		{
			name: "hostnamesTooMany",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = [%s]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway, strings.Join(tooManyHostnames, ", ")),
			message: `(?s)spec\.hostnames.*at\s+most\s+1024\s+elements,\s+got:\s+1025`,
		},
		{
			name: "hostnameTooLong",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = [%q]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway, longHostname),
			message: `(?s)spec\.hostnames\[0\].*string\s+length\s+must\s+be\s+between\s+1\s+and\s+253,\s+got:\s+254`,
		},
		{
			name: "hostnameUppercase",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["Foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.hostnames\[0\].*must\s+be\s+a\s+hostname,\s+optionally\s+prefixed`,
		},
		{
			name: "hostnameWildcardMiddle",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.*.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.hostnames\[0\].*must\s+be\s+a\s+hostname,\s+optionally\s+prefixed`,
		},
		{
			name: "hostnameIP",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["10.0.0.1"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Invalid\s+TLSRoute\s+hostname.*Hostnames\s+cannot\s+contain\s+an\s+IP\s+address`,
		},
		{
			name: "hostnameIPv6",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["2001:db8::1"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Invalid\s+TLSRoute\s+hostname.*Hostnames\s+cannot\s+contain\s+an\s+IP\s+address`,
		},
		{
			name: "rulesMissing",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]`, httpRouteUnattachedGateway),
			message: `(?s)attribute\s+"rules"\s+is\s+required`,
		},
		{
			name: "rulesEmpty",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = []`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules.*at\s+least\s+1\s+elements`,
		},
		{
			name: "rulesTwo",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }, { backend_refs = [{ name = "echo-2", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules.*at\s+most\s+1\s+elements,\s+got:\s+2`,
		},
		{
			name: "backendRefsMissing",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ name = "main" }]`, httpRouteUnattachedGateway),
			message: `(?s)attribute\s+"backend_refs"\s+is\s+required`,
		},
		{
			name: "backendRefsEmpty",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [] }]`, httpRouteUnattachedGateway),
			message: `(?s)backend_refs.*at\s+least\s+1\s+elements`,
		},
		{
			name: "backendRefsTooMany",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [%s] }]`, httpRouteUnattachedGateway, strings.Join(tooManyBackends, ", ")),
			message: `(?s)backend_refs.*at\s+most\s+16\s+elements,\s+got:\s+17`,
		},
		{
			name: "parentRefsTooMany",
			spec: fmt.Sprintf(`parent_refs = [%s]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`, strings.Join(tooManyParents, ", ")),
			message: `(?s)parent_refs.*at\s+most\s+32\s+elements,\s+got:\s+33`,
		},
		{
			name: "missingBackendPort",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+TLSRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "missingBackendPortExplicitDefaults",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ group = "", kind = "Service", name = "echo" }] }]`, httpRouteUnattachedGateway),
			message: `(?s)Missing\s+TLSRoute\s+backend\s+port.*port\s+is\s+required\s+when\s+the\s+reference\s+is\s+to\s+a\s+Service`,
		},
		{
			name: "parentSectionConsistency",
			spec: `parent_refs = [{ name = "gw" }, { name = "gw", section_name = "tls" }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`,
			message: `(?s)Invalid\s+TLSRoute\s+parent\s+references.*every\s+one\s+of\s+them\s+must\s+set\s+section_name`,
		},
		{
			name: "parentSectionUniqueness",
			spec: `parent_refs = [{ name = "gw", section_name = "tls" }, { name = "gw", section_name = "tls" }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]`,
			message: `(?s)Invalid\s+TLSRoute\s+parent\s+references.*section_name\s+must\s+be\s+unique`,
		},
		{
			name: "backendPortZero",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 0 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)port.*value\s+must\s+be\s+between\s+1\s+and\s+65535,\s+got:\s+0`,
		},
		{
			name: "weightTooLarge",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443, weight = 1000001 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)weight.*value\s+must\s+be\s+between\s+0\s+and\s+1000000,\s+got:\s+1000001`,
		},
		{
			name: "invalidRuleName",
			spec: fmt.Sprintf(`parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ name = "Main_Rule", backend_refs = [{ name = "echo", port = 8443 }] }]`, httpRouteUnattachedGateway),
			message: `(?s)spec\.rules\[0\]\.name.*must\s+match`,
		},
		{
			name:    "metadataNameMissing",
			spec:    minimalSpec,
			message: `(?s)Missing\s+TLSRoute\s+name.*Set\s+metadata\.name\s+or\s+metadata\.generate_name`,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-tls-route-invalid")
			testCase, _ := testAccTLSRouteResourceTestCase(t)
			config := tlsRouteResourceConfig(name, "default", scenario.spec)
			if scenario.name == "metadataNameMissing" {
				config = tlsRouteResourceConfigWithMetadata(`namespace = "default"`, scenario.spec)
			}
			testCase.Steps = []resource.TestStep{{
				Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccTLSRouteV1_dataSourceNotFound proves a missing TLSRoute lookup fails
// with the Gateway API resource not-found diagnostic.
func TestAccTLSRouteV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-tls-route-missing")
	testCase, _ := testAccTLSRouteResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_tls_route_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
}
`, name, "default"),
		PlanOnly: true, ExpectError: regexp.MustCompile(`tlsroutes\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

func testAccTLSRouteResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "tlsroutes")
	}
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().TLSRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_gateway_tls_route_v1", get)
	return testCase, client
}

func tlsRouteConfig(name, namespace, specHCL string) string {
	return tlsRouteResourceConfig(name, namespace, specHCL) + tlsRouteDataSourceConfig()
}

func tlsRouteResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_tls_route_v1" "test" {
  metadata {
    %s
  }
  spec = {
    %s
  }
}
`, metadataHCL, specHCL)
}

func tlsRouteResourceConfig(name, namespace, specHCL string) string {
	return tlsRouteResourceConfigWithMetadata(fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), specHCL)
}

func tlsRouteDataSourceConfig() string {
	return `
data "kubernetes_gateway_tls_route_v1" "test" {
  metadata {
    name      = kubernetes_gateway_tls_route_v1.test.metadata[0].name
    namespace = kubernetes_gateway_tls_route_v1.test.metadata[0].namespace
  }
}
`
}

func tlsRouteMinimalSpec() string {
	return fmt.Sprintf(`
parent_refs = [{ name = %q }]
hostnames = ["foo.example.com"]
rules = [{ backend_refs = [{ name = "echo", port = 8443 }] }]
`, httpRouteUnattachedGateway)
}

func assertTLSRouteDataSourceSpecMatches(state *terraform.State, resourceAddress, dataSourceAddress string, ignoredKeys ...string) error {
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
			return fmt.Errorf("TLSRoute resource and data-source spec differ at %q: resource=%q data source=%q", key, value, dataValue)
		}
	}
	if !foundSpecAttribute {
		return fmt.Errorf("TLSRoute resource state has no spec attributes")
	}
	for key, value := range dataSourceAttributes {
		if !strings.HasPrefix(key, "spec.") || ignored[key] {
			continue
		}
		if resourceValue, ok := resourceAttributes[key]; !ok || resourceValue != value {
			return fmt.Errorf("TLSRoute data-source and resource spec differ at %q: data source=%q resource=%q", key, value, resourceValue)
		}
	}
	return nil
}

// TestAccTLSRouteV1_trafficFlow is opt-in because it requires a running
// Gateway controller and verifies TLS passthrough traffic through its data plane.
func TestAccTLSRouteV1_trafficFlow(t *testing.T) {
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
		testAccPreCheckGatewayAPI(t, "tlsroutes")
	}
	// The flow preflight reads the class before TestCase.PreCheck runs, so check the CRDs here.
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "tlsroutes")
	getRoute := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().TLSRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, gatewayClient, "kubernetes_gateway_tls_route_v1", getRoute)
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	controllerName := gatewayRouteFlowController(t, gatewayConn, className)
	caPEM, certPEM, keyPEM := gatewayTestCertificates(t, "foo.example.com", "*.example.com")

	namespace := acctest.RandomWithPrefix("tf-acc-tls-flow")
	gatewayName := acctest.RandomWithPrefix("tf-acc-tls-gateway")
	routeName := acctest.RandomWithPrefix("tf-acc-tls-route")
	resourceName := "kubernetes_gateway_tls_route_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	config := func(hostnames, backends string) string {
		return tlsRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, certPEM, keyPEM, hostnames, backends)
	}
	step1Config := config(`["foo.example.com"]`, `[{ name = "echo-v1", port = 8443 }]`)
	step2Config := config(`["*.example.com"]`, `[
  { name = "echo-v1", port = 8443, weight = 0 },
  { name = "echo-v2", port = 8443, weight = 1 },
]`)
	step3Config := config(`["foo.example.com"]`, `[{ name = "echo-v1", port = 8443 }]`)

	getRouteStatus := func(ctx context.Context) (int64, gatewayv1.RouteStatus, error) {
		route, err := gatewayConn.GatewayV1().TLSRoutes(namespace).Get(ctx, routeName, metav1.GetOptions{})
		if err != nil {
			return 0, gatewayv1.RouteStatus{}, err
		}
		return route.Generation, route.Status.RouteStatus, nil
	}
	waitAndGetAddress := func(ctx context.Context) (string, error) {
		if err := waitForGatewayRoute(ctx, gatewayConn, namespace, gatewayName, "tls", controllerName, getRouteStatus); err != nil {
			return "", err
		}
		return httpRouteGatewayAddress(gatewayConn, namespace, gatewayName)
	}
	probeScript := `set -u
printf "%s\n" "$CA_PEM" > /tmp/ca.pem
i=1
while [ "$i" -le "$N" ]; do
  out=$(curl -sS --max-time 10 --cacert /tmp/ca.pem --resolve "$HOST:443:$ADDR" "https://$HOST/" 2>&1)
  rc=$?
  echo "PROBE $i $rc $(printf "%s" "$out" | tr "\n" " ")"
  i=$((i + 1))
done
neg=$(curl -sS -k --max-time 10 --resolve "$NEG_HOST:443:$ADDR" "https://$NEG_HOST/" 2>&1)
nrc=$?
echo "NEG $nrc $(printf "%s" "$neg" | tr "\n" " ")"
exit 0
`
	probe := func(main coreclient.Interface, address, host, negativeHost, expectedService string) error {
		resolveAddress := address
		if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
			resolveAddress = "[" + address + "]"
		}
		env := []corev1.EnvVar{
			{Name: "ADDR", Value: resolveAddress},
			{Name: "HOST", Value: host},
			{Name: "NEG_HOST", Value: negativeHost},
			{Name: "CA_PEM", Value: caPEM},
			{Name: "N", Value: "10"},
		}
		return retryGatewayL4Probe(main, namespace, "curlimages/curl:8.23.0", probeScript, env, func(logs string) error {
			replies, negative := parseGatewayL4Probe(logs)
			if len(replies) != 10 {
				return fmt.Errorf("received %d positive TLSRoute probes, want 10: %s", len(replies), logs)
			}
			for i, reply := range replies {
				code, body, ok := strings.Cut(reply, " ")
				if !ok || code != "0" {
					return fmt.Errorf("positive TLSRoute probe %d failed with code %q: %s", i+1, code, body)
				}
				var response struct {
					Namespace string `json:"namespace"`
					Service   string `json:"service"`
					TLS       struct {
						ServerName string `json:"serverName"`
					} `json:"tls"`
				}
				if err := json.Unmarshal([]byte(body), &response); err != nil {
					return fmt.Errorf("decoding positive TLSRoute probe %d response: %w; body: %s", i+1, err, body)
				}
				if response.Service != expectedService || response.Namespace != namespace || response.TLS.ServerName != host {
					return fmt.Errorf("positive TLSRoute probe %d returned service=%q namespace=%q serverName=%q, want service=%q namespace=%q serverName=%q", i+1, response.Service, response.Namespace, response.TLS.ServerName, expectedService, namespace, host)
				}
			}
			negativeCode, negativeBody, _ := strings.Cut(negative, " ")
			if negativeCode == "" || negativeCode == "0" {
				return fmt.Errorf("unmatched SNI probe succeeded with code %q: %s", negativeCode, negativeBody)
			}
			if json.Valid([]byte(negativeBody)) {
				return fmt.Errorf("unmatched SNI probe returned JSON: %s", negativeBody)
			}
			return nil
		})
	}
	stepCheck := func(host, negativeHost, expectedService string, stateCheck bool) func(*terraform.State) error {
		return func(state *terraform.State) error {
			if stateCheck {
				resourceState := state.RootModule().Resources[resourceName]
				if resourceState == nil || resourceState.Primary == nil {
					return fmt.Errorf("missing primary state for %s", resourceName)
				}
				attributes := resourceState.Primary.Attributes
				if attributes["spec.hostnames.#"] != "1" || attributes["spec.rules.0.backend_refs.#"] != "1" {
					return fmt.Errorf("TLSRoute state has hostnames=%q and backend_refs=%q after removal, want one of each", attributes["spec.hostnames.#"], attributes["spec.rules.0.backend_refs.#"])
				}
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
			return probe(main, address, host, negativeHost, expectedService)
		}
	}
	step1Check := stepCheck("foo.example.com", "bar.example.com", "echo-v1", false)
	step2Check := func(state *terraform.State) error {
		if err := assertGatewayRouteDataSourceAccepted(state, "data.kubernetes_gateway_tls_route_v1.test", controllerName); err != nil {
			return err
		}
		return stepCheck("bar.example.com", "foo.example.org", "echo-v2", false)(state)
	}
	step3Check := stepCheck("foo.example.com", "bar.example.com", "echo-v1", true)
	testCase.Steps = []resource.TestStep{
		{
			Config: step1Config, Check: step1Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks:  resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config: step2Config, Check: step2Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: step3Config, Check: step3Check,
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceName, uidPath)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

func tlsRouteTrafficFlowConfig(namespace, gatewayName, routeName, className, certPEM, keyPEM, hostnames, backends string) string {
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
        volume {
          name = "tls"
          secret {
            secret_name = kubernetes_secret_v1.echo_tls.metadata[0].name
          }
        }
        container {
          name  = "echo"
          image = "registry.k8s.io/gateway-api/echo-basic:v1.6.0"
          port {
            container_port = 8443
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
          env {
            name  = "TLS_SERVER_CERT"
            value = "/etc/echo-tls/tls.crt"
          }
          env {
            name  = "TLS_SERVER_PRIVKEY"
            value = "/etc/echo-tls/tls.key"
          }
          volume_mount {
            name       = "tls"
            mount_path = "/etc/echo-tls"
            read_only  = true
          }
          readiness_probe {
            tcp_socket {
              port = "8443"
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
      port        = 8443
      target_port = 8443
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

resource "kubernetes_secret_v1" "echo_tls" {
  metadata {
    name      = "echo-tls"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  type = "kubernetes.io/tls"
  data = {
    "tls.crt" = %s
    "tls.key" = %s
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
      name     = "tls"
      port     = 443
      protocol = "TLS"
      tls = {
        mode = "Passthrough"
      }
      allowed_routes = {
        kinds = [{
          kind = "TLSRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_gateway_tls_route_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.test.metadata[0].name
      section_name = "tls"
    }]
    hostnames = %s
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
`, namespace, strconv.Quote(certPEM), strconv.Quote(keyPEM), workload("echo_v1", "echo-v1"), workload("echo_v2", "echo-v2"), gatewayName, className, routeName, hostnames, backends, tlsRouteDataSourceConfig())
}

func gatewayRouteCheckDestroy(checkShared func(*terraform.State) error, client func() (gatewayclient.Interface, error), resourceType string, get func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error) func(*terraform.State) error {
	return func(state *terraform.State) error {
		if checkShared != nil {
			if err := checkShared(state); err != nil {
				return err
			}
		}
		for address, resourceState := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || resourceState == nil || resourceState.Type != resourceType {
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
			err = get(context.Background(), conn, namespace, name)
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

func gatewayRouteFlowController(t *testing.T, conn gatewayclient.Interface, className string) string {
	t.Helper()
	class, err := conn.GatewayV1().GatewayClasses().Get(context.Background(), className, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading GatewayClass %q: %v", className, err)
	}
	for _, condition := range class.Status.Conditions {
		if string(condition.Type) == "Accepted" && condition.Status == metav1.ConditionTrue {
			return string(class.Spec.ControllerName)
		}
	}
	t.Fatalf("GatewayClass %q is not Accepted=True", className)
	return ""
}

func parseGatewayL4Probe(output string) (replies []string, negative string) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "PROBE ") {
			_, rest, _ := strings.Cut(line, " ")
			_, reply, found := strings.Cut(rest, " ")
			if !found {
				reply = ""
			}
			replies = append(replies, reply)
			continue
		}
		if strings.HasPrefix(line, "NEG ") {
			_, negative, _ = strings.Cut(line, " ")
		}
	}
	return replies, negative
}

func waitForGatewayRoute(ctx context.Context, client gatewayclient.Interface, namespace, gatewayName, listenerName, controllerName string, getRoute func(context.Context) (int64, gatewayv1.RouteStatus, error)) error {
	return wait.PollUntilContextTimeout(ctx, 3*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		gateway, err := client.GatewayV1().Gateways(namespace).Get(ctx, gatewayName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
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
			if string(listener.Name) == listenerName && listener.AttachedRoutes == 1 {
				attached = true
				break
			}
		}
		hasAddress := false
		for _, address := range gateway.Status.Addresses {
			if address.Value != "" {
				hasAddress = true
				break
			}
		}
		if !programmed || !attached || !hasAddress {
			return false, nil
		}
		routeGeneration, routeStatus, err := getRoute(ctx)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, parent := range routeStatus.Parents {
			if string(parent.ControllerName) != controllerName {
				continue
			}
			accepted, resolved := false, false
			for _, condition := range parent.Conditions {
				if condition.ObservedGeneration != routeGeneration || condition.Status != metav1.ConditionTrue {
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

func assertGatewayRouteDataSourceAccepted(state *terraform.State, address, controllerName string) error {
	dataSource := state.RootModule().Resources[address]
	if dataSource == nil || dataSource.Primary == nil {
		return fmt.Errorf("Gateway API route data source %q is missing from state", address)
	}
	attributes := dataSource.Primary.Attributes
	parentCount, err := strconv.Atoi(attributes["status.parents.#"])
	if err != nil {
		return fmt.Errorf("reading route data-source parent count: %w", err)
	}
	for parentIndex := 0; parentIndex < parentCount; parentIndex++ {
		prefix := fmt.Sprintf("status.parents.%d", parentIndex)
		if attributes[prefix+".controller_name"] != controllerName {
			continue
		}
		conditionCount, err := strconv.Atoi(attributes[prefix+".conditions.#"])
		if err != nil {
			return fmt.Errorf("reading route conditions for controller %q: %w", controllerName, err)
		}
		for conditionIndex := 0; conditionIndex < conditionCount; conditionIndex++ {
			conditionPrefix := fmt.Sprintf("%s.conditions.%d", prefix, conditionIndex)
			if attributes[conditionPrefix+".type"] == "Accepted" && attributes[conditionPrefix+".status"] == "True" {
				return nil
			}
		}
		return fmt.Errorf("Gateway API route data source has no Accepted=True condition for controller %q", controllerName)
	}
	return fmt.Errorf("Gateway API route data source has no parent status for controller %q", controllerName)
}

func runGatewayL4Probe(ctx context.Context, client coreclient.Interface, namespace, image, script string, env []corev1.EnvVar) (string, error) {
	name := acctest.RandomWithPrefix("tf-acc-l4-probe")
	pod, err := client.CoreV1().Pods(namespace).Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"app": "tf-acc-gateway-route-probe"}},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name: "probe", Image: image, Command: []string{"sh", "-c", script}, Env: env,
			}},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("creating Gateway API route probe Pod: %w", err)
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
		return "", fmt.Errorf("waiting for Gateway API route probe Pod %s: %w", pod.Name, err)
	}
	current, err := client.CoreV1().Pods(namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("reading Gateway API route probe Pod %s: %w", pod.Name, err)
	}
	logs, err := client.CoreV1().Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	if err != nil {
		return "", fmt.Errorf("reading Gateway API route probe Pod %s logs: %w", pod.Name, err)
	}
	if current.Status.Phase != corev1.PodSucceeded {
		return "", fmt.Errorf("Gateway API route probe Pod %s ended in %s: %s", pod.Name, current.Status.Phase, strings.TrimSpace(string(logs)))
	}
	return string(logs), nil
}

func retryGatewayL4Probe(client coreclient.Interface, namespace, image, script string, env []corev1.EnvVar, check func(logs string) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var lastError error
	err := wait.PollUntilContextTimeout(ctx, 5*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		logs, err := runGatewayL4Probe(ctx, client, namespace, image, script, env)
		if err != nil {
			lastError = err
			return false, nil
		}
		if err := check(logs); err != nil {
			lastError = err
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		if lastError != nil {
			return fmt.Errorf("Gateway API route probe did not converge: %w; last attempt: %v", err, lastError)
		}
		return fmt.Errorf("Gateway API route probe did not converge: %w", err)
	}
	return nil
}

func gatewayTestCertificates(t *testing.T, hosts ...string) (caPEM, certPEM, keyPEM string) {
	t.Helper()
	now := time.Now()
	serialNumber := func() *big.Int {
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			t.Fatalf("generating certificate serial number: %v", err)
		}
		return serial
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating test CA key: %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          serialNumber(),
		Subject:               pkix.Name{CommonName: "tf-acc-gateway-test-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("creating test CA certificate: %v", err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating test leaf key: %v", err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber:          serialNumber(),
		Subject:               pkix.Name{CommonName: "tf-acc-gateway-test-leaf"},
		DNSNames:              hosts,
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caTemplate, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("creating test leaf certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatalf("encoding test leaf key as PKCS#8: %v", err)
	}
	caPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return caPEM, certPEM, keyPEM
}
