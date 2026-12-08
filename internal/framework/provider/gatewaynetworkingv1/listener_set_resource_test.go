// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"fmt"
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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

// TestAccListenerSetV1_lifecycle proves create, import, update, shrink-to-empty,
// data-source parity, stable identity, and a clean post-apply plan.
func TestAccListenerSetV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-listener-set")
	namespace := "default"
	resourceName := "kubernetes_gateway_listener_set_v1.test"
	dataSourceName := "data.kubernetes_gateway_listener_set_v1.test"
	testCase, client := testAccListenerSetResourceTestCase(t)
	baseConfig := listenerSetConfig(name, namespace, listenerSetMinimalSpec())
	updatedSpec := `
parent_ref = { name = "tf-acc-unattached-2", namespace = "kube-system" }
listeners = [
  {
    name     = "http"
    port     = 8080
    protocol = "HTTP"
    hostname = "team-a.example.test"
    allowed_routes = {
      namespaces = {
        from = "Selector"
        selector = {
          match_labels = { team = "a" }
          match_expressions = [{ key = "env", operator = "In", values = ["test"] }]
        }
      }
      kinds = [{ kind = "HTTPRoute" }]
    }
  },
  {
    name     = "https"
    port     = 8443
    protocol = "HTTPS"
    hostname = "team-a.example.test"
    tls = {
      certificate_refs = [{ name = "tf-acc-cert", namespace = "default" }]
      options = { "example.com/min-version" = "1.3" }
    }
  },
  {
    name     = "tls"
    port     = 8444
    protocol = "TLS"
    tls      = { mode = "Passthrough" }
  },
]
`
	updatedConfig := listenerSetConfig(name, namespace, updatedSpec)
	shrinkSpec := fmt.Sprintf(`
parent_ref = { name = %q }
listeners = [
  {
    name     = "http"
    port     = 8080
    protocol = "HTTP"
    allowed_routes = { kinds = [] }
  },
  {
    name     = "tls"
    port     = 8444
    protocol = "TLS"
    tls      = { mode = "Passthrough", certificate_refs = [], options = {} }
  },
]
`, httpRouteUnattachedGateway)
	shrinkConfig := listenerSetConfig(name, namespace, shrinkSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().ListenerSets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("ListenerSet API and state UIDs differ")
		}
		parent := object.Spec.ParentRef
		if parent.Group == nil || string(*parent.Group) != "gateway.networking.k8s.io" || parent.Kind == nil || string(*parent.Kind) != "Gateway" || parent.Namespace != nil {
			return fmt.Errorf("unexpected minimal parent reference: %#v", parent)
		}
		if len(object.Spec.Listeners) != 1 {
			return fmt.Errorf("expected one minimal listener, got %#v", object.Spec.Listeners)
		}
		listener := object.Spec.Listeners[0]
		if string(listener.Name) != "http" || listener.Port != 8080 || string(listener.Protocol) != "HTTP" {
			return fmt.Errorf("unexpected minimal listener: %#v", listener)
		}
		if listener.AllowedRoutes == nil || listener.AllowedRoutes.Namespaces == nil || listener.AllowedRoutes.Namespaces.From == nil || string(*listener.AllowedRoutes.Namespaces.From) != "Same" {
			return fmt.Errorf("unexpected minimal allowedRoutes defaults: %#v", listener.AllowedRoutes)
		}
		return nil
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().ListenerSets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("ListenerSet API and state UIDs differ after update")
		}
		parent := object.Spec.ParentRef
		if string(parent.Name) != "tf-acc-unattached-2" || parent.Namespace == nil || string(*parent.Namespace) != "kube-system" {
			return fmt.Errorf("unexpected updated parent reference: %#v", parent)
		}
		if len(object.Spec.Listeners) != 3 {
			return fmt.Errorf("expected three updated listeners, got %#v", object.Spec.Listeners)
		}
		httpListener := object.Spec.Listeners[0]
		if string(httpListener.Name) != "http" || httpListener.Hostname == nil || string(*httpListener.Hostname) != "team-a.example.test" || httpListener.AllowedRoutes == nil || httpListener.AllowedRoutes.Namespaces == nil || httpListener.AllowedRoutes.Namespaces.From == nil || string(*httpListener.AllowedRoutes.Namespaces.From) != "Selector" || httpListener.AllowedRoutes.Namespaces.Selector == nil || httpListener.AllowedRoutes.Namespaces.Selector.MatchLabels["team"] != "a" || len(httpListener.AllowedRoutes.Namespaces.Selector.MatchExpressions) != 1 {
			return fmt.Errorf("unexpected updated HTTP listener: %#v", httpListener)
		}
		expression := httpListener.AllowedRoutes.Namespaces.Selector.MatchExpressions[0]
		if expression.Key != "env" || string(expression.Operator) != "In" || len(expression.Values) != 1 || expression.Values[0] != "test" {
			return fmt.Errorf("unexpected updated namespace selector expression: %#v", expression)
		}
		if len(httpListener.AllowedRoutes.Kinds) != 1 || httpListener.AllowedRoutes.Kinds[0].Group == nil || string(*httpListener.AllowedRoutes.Kinds[0].Group) != "gateway.networking.k8s.io" || string(httpListener.AllowedRoutes.Kinds[0].Kind) != "HTTPRoute" {
			return fmt.Errorf("unexpected updated allowed route kinds: %#v", httpListener.AllowedRoutes.Kinds)
		}
		httpsListener := object.Spec.Listeners[1]
		if string(httpsListener.Name) != "https" || httpsListener.Hostname == nil || string(*httpsListener.Hostname) != "team-a.example.test" || httpsListener.TLS == nil || httpsListener.TLS.Mode == nil || string(*httpsListener.TLS.Mode) != "Terminate" || len(httpsListener.TLS.CertificateRefs) != 1 || len(httpsListener.TLS.Options) != 1 {
			return fmt.Errorf("unexpected updated HTTPS listener: %#v", httpsListener)
		}
		certificate := httpsListener.TLS.CertificateRefs[0]
		if certificate.Group == nil || string(*certificate.Group) != "" || certificate.Kind == nil || string(*certificate.Kind) != "Secret" || certificate.Namespace == nil || string(*certificate.Namespace) != "default" {
			return fmt.Errorf("unexpected defaulted HTTPS certificate reference: %#v", certificate)
		}
		if httpsListener.TLS.Options["example.com/min-version"] != "1.3" {
			return fmt.Errorf("unexpected HTTPS TLS options: %#v", httpsListener.TLS.Options)
		}
		tlsListener := object.Spec.Listeners[2]
		if string(tlsListener.Name) != "tls" || tlsListener.TLS == nil || tlsListener.TLS.Mode == nil || string(*tlsListener.TLS.Mode) != "Passthrough" {
			return fmt.Errorf("unexpected updated TLS listener: %#v", tlsListener)
		}
		return nil
	}

	checkShrink := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().ListenerSets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("ListenerSet API and state UIDs differ after shrink")
		}
		parent := object.Spec.ParentRef
		if string(parent.Name) != httpRouteUnattachedGateway || parent.Namespace != nil {
			return fmt.Errorf("unexpected shrunk parent reference: %#v", parent)
		}
		if len(object.Spec.Listeners) != 2 {
			return fmt.Errorf("expected two listeners after shrink, got %#v", object.Spec.Listeners)
		}
		httpListener := object.Spec.Listeners[0]
		if httpListener.Hostname != nil || httpListener.AllowedRoutes == nil || len(httpListener.AllowedRoutes.Kinds) != 0 || (httpListener.AllowedRoutes.Namespaces != nil && httpListener.AllowedRoutes.Namespaces.Selector != nil) {
			return fmt.Errorf("optional HTTP listener fields remain after shrink: %#v", httpListener)
		}
		tlsListener := object.Spec.Listeners[1]
		if tlsListener.TLS == nil || tlsListener.TLS.Mode == nil || string(*tlsListener.TLS.Mode) != "Passthrough" || len(tlsListener.TLS.CertificateRefs) != 0 || len(tlsListener.TLS.Options) != 0 {
			return fmt.Errorf("optional TLS listener fields remain after shrink: %#v", tlsListener)
		}
		return nil
	}

	firstStep := resource.TestStep{
		Config: baseConfig,
		Check: resource.ComposeAggregateTestCheckFunc(
			checkMinimal,
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", dataSourceName, "metadata.0.uid"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.parent_ref.name", dataSourceName, "spec.parent_ref.name"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.parent_ref.group", dataSourceName, "spec.parent_ref.group"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.listeners.0.name", dataSourceName, "spec.listeners.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.listeners.0.allowed_routes.namespaces.from", dataSourceName, "spec.listeners.0.allowed_routes.namespaces.from"),
		),
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_ref").AtMapKey("group"), knownvalue.StringExact("gateway.networking.k8s.io")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_ref").AtMapKey("kind"), knownvalue.StringExact("Gateway")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("parent_ref").AtMapKey("namespace"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(0).AtMapKey("allowed_routes").AtMapKey("namespaces").AtMapKey("from"), knownvalue.StringExact("Same")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status").AtMapKey("conditions"), knownvalue.ListExact([]knownvalue.Check{
				knownvalue.ObjectPartial(map[string]knownvalue.Check{
					"type": knownvalue.StringExact("Accepted"), "status": knownvalue.StringExact("Unknown"), "reason": knownvalue.StringExact("Pending"),
				}),
				knownvalue.ObjectPartial(map[string]knownvalue.Check{
					"type": knownvalue.StringExact("Programmed"), "status": knownvalue.StringExact("Unknown"), "reason": knownvalue.StringExact("Pending"),
				}),
			})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status").AtMapKey("listeners"), knownvalue.ListExact([]knownvalue.Check{})),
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
		Config: shrinkConfig,
		Check:  checkShrink,
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(0).AtMapKey("allowed_routes").AtMapKey("kinds"), knownvalue.ListExact([]knownvalue.Check{})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(1).AtMapKey("tls").AtMapKey("certificate_refs"), knownvalue.ListExact([]knownvalue.Check{})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(1).AtMapKey("tls").AtMapKey("options"), knownvalue.MapExact(map[string]knownvalue.Check{})),
			statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(0).AtMapKey("allowed_routes").AtMapKey("kinds"), knownvalue.Null()),
			statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(1).AtMapKey("tls").AtMapKey("certificate_refs"), knownvalue.Null()),
			statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("spec").AtMapKey("listeners").AtSliceIndex(1).AtMapKey("tls").AtMapKey("options"), knownvalue.Null()),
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

// TestAccListenerSetV1_disappears deletes a managed ListenerSet out of band and
// proves Read recreates it with a new UID.
func TestAccListenerSetV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-listener-set-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_listener_set_v1.test"
	testCase, client := testAccListenerSetResourceTestCase(t)
	config := listenerSetResourceConfig(name, namespace, listenerSetMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(*terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().ListenerSets(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			oldUID = string(object.UID)
			if err := conn.GatewayV1().ListenerSets(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
				return err
			}
			return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
				_, err := conn.GatewayV1().ListenerSets(namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return true, nil
				}
				return false, err
			})
		}, ExpectNonEmptyPlan: true},
		{Config: config, Check: func(state *terraform.State) error {
			uid := state.RootModule().Resources[resourceName].Primary.Attributes["metadata.0.uid"]
			if uid == "" || uid == oldUID {
				return fmt.Errorf("ListenerSet was not recreated with a new UID")
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccListenerSetV1_generatedName proves the API-assigned name reaches state
// and the data source and survives import.
func TestAccListenerSetV1_generatedName(t *testing.T) {
	prefix := acctest.RandomWithPrefix("tf-acc-ls-generated") + "-"
	namespace := "default"
	resourceName := "kubernetes_gateway_listener_set_v1.test"
	testCase, _ := testAccListenerSetResourceTestCase(t)
	config := listenerSetResourceConfigWithMetadata(fmt.Sprintf("generate_name = %q\nnamespace = %q", prefix, namespace), listenerSetMinimalSpec()) + listenerSetDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_listener_set_v1.test", "metadata.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_listener_set_v1.test", "metadata.0.uid"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccListenerSetV1_nameReplacement proves changing metadata.name replaces
// the ListenerSet, changes its UID, and removes the old API object.
func TestAccListenerSetV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-ls-old")
	newName := acctest.RandomWithPrefix("tf-acc-ls-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_listener_set_v1.test"
	testCase, client := testAccListenerSetResourceTestCase(t)
	config := listenerSetConfig(name, namespace, listenerSetMinimalSpec())
	updated := listenerSetConfig(newName, namespace, listenerSetMinimalSpec())
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}},
		{Config: updated, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+newName),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_listener_set_v1.test", "metadata.0.uid"),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().ListenerSets(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old ListenerSet %s/%s remains after replacement", namespace, name)
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccListenerSetV1_identity verifies namespaced identity values and import
// by identity, followed by a plan with no changes.
func TestAccListenerSetV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-ls-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_listener_set_v1.test"
	testCase, _ := testAccListenerSetResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := listenerSetResourceConfig(name, namespace, listenerSetMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("ListenerSet"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccListenerSetV1_invalidConfig proves ListenerSet validation errors are
// reported during planning.
func TestAccListenerSetV1_invalidConfig(t *testing.T) {
	parentRef := fmt.Sprintf(`parent_ref = { name = %q }`, httpRouteUnattachedGateway)
	withListeners := func(listeners string) string {
		return parentRef + "\nlisteners = " + listeners
	}
	listenersTooMany := make([]string, 65)
	for i := range listenersTooMany {
		listenersTooMany[i] = fmt.Sprintf(`{ name = "l%d", port = %d, protocol = "HTTP" }`, i, 1000+i)
	}
	kindsTooMany := make([]string, 9)
	for i := range kindsTooMany {
		kindsTooMany[i] = fmt.Sprintf(`{ kind = "K%d" }`, i)
	}
	optionsTooMany := make([]string, 17)
	for i := range optionsTooMany {
		optionsTooMany[i] = fmt.Sprintf(`%q = "v"`, fmt.Sprintf("example.com/k%d", i))
	}
	certificateRefsTooMany := make([]string, 65)
	for i := range certificateRefsTooMany {
		certificateRefsTooMany[i] = fmt.Sprintf(`{ name = "c%d" }`, i)
	}

	for _, scenario := range []struct {
		name, spec, message string
	}{
		{
			name: "tlsOnHTTP",
			spec: parentRef + `
listeners = [{ name = "http", port = 8080, protocol = "HTTP", tls = { certificate_refs = [{ name = "cert" }] } }]`,
			message: `(?s)Invalid\s+listener\s+TLS.*TLS\s+must\s+not\s+be\s+configured\s+for\s+HTTP,\s+TCP,\s+or\s+UDP`,
		},
		{
			name: "httpsPassthrough",
			spec: parentRef + `
listeners = [{ name = "a", port = 8443, protocol = "HTTPS", tls = { mode = "Passthrough" } }]`,
			message: `(?s)Invalid\s+HTTPS\s+TLS\s+mode.*HTTPS\s+requires\s+Terminate\s+mode`,
		},
		{
			name: "tlsWithoutTLS",
			spec: parentRef + `
listeners = [{ name = "a", port = 8443, protocol = "TLS" }]`,
			message: `(?s)Missing\s+listener\s+TLS.*TLS\s+listeners\s+require\s+a\s+TLS\s+configuration`,
		},
		{
			name: "hostnameOnTCP",
			spec: parentRef + `
listeners = [{ name = "a", port = 9000, protocol = "TCP", hostname = "a.example.com" }]`,
			message: `(?s)Invalid\s+listener\s+hostname.*Hostname\s+must\s+not\s+be\s+configured\s+for\s+TCP\s+or\s+UDP`,
		},
		{
			name: "duplicateName",
			spec: parentRef + `
listeners = [
  { name = "a", port = 8080, protocol = "HTTP" },
  { name = "a", port = 8081, protocol = "HTTP" },
]`,
			message: `(?s)Duplicate\s+listener\s+name.*Listener\s+names\s+must\s+be\s+unique\s+within\s+a\s+ListenerSet`,
		},
		{
			name: "duplicateCombination",
			spec: parentRef + `
listeners = [
  { name = "a", port = 8080, protocol = "HTTP", hostname = "x.example.com" },
  { name = "b", port = 8080, protocol = "HTTP", hostname = "x.example.com" },
]`,
			message: `(?s)Duplicate\s+listener\s+configuration.*The\s+combination\s+of\s+port,\s+protocol,\s+and\s+hostname\s+must\s+be\s+unique`,
		},
		{
			name: "terminateWithoutCerts",
			spec: parentRef + `
listeners = [{ name = "a", port = 8443, protocol = "HTTPS", tls = {} }]`,
			message: `(?s)Missing\s+TLS\s+certificate\s+configuration.*Terminate\s+mode\s+requires\s+certificate_refs\s+or\s+options`,
		},
		{
			name:    "listenersMissing",
			spec:    parentRef,
			message: `(?s)attribute\s+"listeners"\s+is\s+required`,
		},
		{
			name:    "parentRefMissing",
			spec:    `listeners = [{ name = "http", port = 8080, protocol = "HTTP" }]`,
			message: `(?s)attribute\s+"parent_ref"\s+is\s+required`,
		},
		{
			name: "parentNameMissing",
			spec: `parent_ref = { namespace = "default" }
listeners = [{ name = "http", port = 8080, protocol = "HTTP" }]`,
			message: `(?s)attribute\s+"parent_ref":\s+attribute\s+"name"\s+is\s+required`,
		},
		{
			name: "fromNone",
			spec: parentRef + `
listeners = [{ name = "a", port = 8080, protocol = "HTTP", allowed_routes = { namespaces = { from = "None" } } }]`,
			message: `(?s)allowed_routes\.namespaces\.from\s+value\s+must\s+be\s+one\s+of`,
		},
		{
			name:    "listenersEmpty",
			spec:    withListeners("[]"),
			message: `(?s)spec\.listeners\s+list\s+must\s+contain\s+at\s+least\s+1\s+elements,\s+got:\s+0`,
		},
		{
			name:    "listenersTooMany",
			spec:    withListeners("[\n" + strings.Join(listenersTooMany, ",\n") + "\n]"),
			message: `(?s)spec\.listeners\s+list\s+must\s+contain\s+at\s+most\s+64\s+elements,\s+got:\s+65`,
		},
		{
			name: "kindsTooMany",
			spec: parentRef + `
listeners = [{ name = "http", port = 8080, protocol = "HTTP", allowed_routes = { kinds = [` + strings.Join(kindsTooMany, ", ") + `] } }]`,
			message: `(?s)allowed_routes\.kinds\s+list\s+must\s+contain\s+at\s+most\s+8\s+elements,\s+got:\s+9`,
		},
		{
			name: "optionsTooMany",
			spec: parentRef + `
listeners = [{ name = "https", port = 8443, protocol = "HTTPS", tls = { options = { ` + strings.Join(optionsTooMany, ", ") + ` } } }]`,
			message: `(?s)tls\.options\s+map\s+must\s+contain\s+at\s+most\s+16\s+elements,\s+got:\s+17`,
		},
		{
			name: "certificateRefsTooMany",
			spec: parentRef + `
listeners = [{ name = "https", port = 8443, protocol = "HTTPS", tls = { certificate_refs = [` + strings.Join(certificateRefsTooMany, ", ") + `] } }]`,
			message: `(?s)tls\.certificate_refs\s+list\s+must\s+contain\s+at\s+most\s+64\s+elements,\s+got:\s+65`,
		},
		{
			name: "hostnameInvalid",
			spec: parentRef + `
listeners = [{ name = "http", port = 8080, protocol = "HTTP", hostname = "A.example.com" }]`,
			message: `(?s)listeners\[0\]\.hostname\s+must\s+match`,
		},
		{
			name: "nameInvalid",
			spec: parentRef + `
listeners = [{ name = "Http", port = 8080, protocol = "HTTP" }]`,
			message: `(?s)listeners\[0\]\.name\s+must\s+match`,
		},
		{
			name: "portZero",
			spec: parentRef + `
listeners = [{ name = "http", port = 0, protocol = "HTTP" }]`,
			message: `(?s)listeners\[0\]\.port\s+value\s+must\s+be\s+between\s+1\s+and\s+65535,\s+got:\s+0`,
		},
		{
			name: "portTooHigh",
			spec: parentRef + `
listeners = [{ name = "http", port = 65536, protocol = "HTTP" }]`,
			message: `(?s)listeners\[0\]\.port\s+value\s+must\s+be\s+between\s+1\s+and\s+65535,\s+got:\s+65536`,
		},
		{
			name:    "metadataNameMissing",
			spec:    listenerSetMinimalSpec(),
			message: `(?s)Missing\s+ListenerSet\s+name.*Set\s+metadata\.name\s+or\s+metadata\.generate_name`,
		},
	} {
		scenario := scenario
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-ls-invalid")
			testCase, _ := testAccListenerSetResourceTestCase(t)
			config := listenerSetResourceConfig(name, "default", scenario.spec)
			if scenario.name == "metadataNameMissing" {
				config = listenerSetResourceConfigWithMetadata(`namespace = "default"`, scenario.spec)
			}
			testCase.Steps = []resource.TestStep{{
				Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccListenerSetV1_dataSourceNotFound reports a missing ListenerSet instead
// of returning empty data-source state.
func TestAccListenerSetV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-ls-missing")
	testCase, _ := testAccListenerSetResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_listener_set_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name),
		PlanOnly: true, ExpectError: regexp.MustCompile(`listenersets\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

func testAccListenerSetResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "listenersets")
	}
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().ListenerSets(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_gateway_listener_set_v1", get)
	return testCase, client
}

func listenerSetConfig(name, namespace, specHCL string) string {
	return listenerSetResourceConfig(name, namespace, specHCL) + listenerSetDataSourceConfig()
}

func listenerSetResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_listener_set_v1" "test" {
  metadata {
    %s
  }
  spec = {
    %s
  }
}
`, metadataHCL, specHCL)
}

func listenerSetResourceConfig(name, namespace, specHCL string) string {
	return listenerSetResourceConfigWithMetadata(fmt.Sprintf("name = %q\nnamespace = %q", name, namespace), specHCL)
}

func listenerSetDataSourceConfig() string {
	return `
data "kubernetes_gateway_listener_set_v1" "test" {
  metadata {
    name      = kubernetes_gateway_listener_set_v1.test.metadata[0].name
    namespace = kubernetes_gateway_listener_set_v1.test.metadata[0].namespace
  }
}
`
}

func listenerSetMinimalSpec() string {
	return fmt.Sprintf(`
parent_ref = { name = %q }
listeners  = [{ name = "http", port = 8080, protocol = "HTTP" }]
`, httpRouteUnattachedGateway)
}

type listenerSetFlowNames struct {
	namespace        string
	gateway          string
	gatewayRoute     string
	listenerSet      string
	listenerSetRoute string
	class            string
}

// TestAccListenerSetV1_trafficFlow is opt-in because it requires a running
// Gateway controller and verifies ListenerSet attachment through its data plane.
func TestAccListenerSetV1_trafficFlow(t *testing.T) {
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
		testAccPreCheckGatewayAPI(t, "listenersets")
	}
	// The flow preflight reads the class before TestCase.PreCheck runs, so check all CRDs here.
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "httproutes", "listenersets")
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().ListenerSets(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, gatewayClient, "kubernetes_gateway_listener_set_v1", get)
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	controllerName := gatewayRouteFlowController(t, gatewayConn, className)

	names := listenerSetFlowNames{
		namespace:        acctest.RandomWithPrefix("tf-acc-ls-flow"),
		gateway:          acctest.RandomWithPrefix("tf-acc-ls-gateway"),
		gatewayRoute:     acctest.RandomWithPrefix("tf-acc-ls-gw-route"),
		listenerSet:      acctest.RandomWithPrefix("tf-acc-ls"),
		listenerSetRoute: acctest.RandomWithPrefix("tf-acc-ls-route"),
		class:            className,
	}
	gatewayResourceName := "kubernetes_gateway_v1.test"
	listenerSetResourceName := "kubernetes_gateway_listener_set_v1.test"
	listenerSetRouteResourceName := "kubernetes_gateway_http_route_v1.listener_set"
	gatewayUIDPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	listenerSetUIDPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	gatewaySameUID := statecheck.CompareValue(compare.ValuesSame())
	listenerSetSameUID := statecheck.CompareValue(compare.ValuesSame())
	config := func(step int) string { return listenerSetTrafficFlowConfig(names, step) }

	step1Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForListenerSet(ctx, gatewayConn, names.namespace, names.listenerSet, nil,
			metav1.Condition{Type: "Accepted", Status: metav1.ConditionFalse, Reason: "NotAllowed"},
			metav1.Condition{Type: "Programmed", Status: metav1.ConditionFalse, Reason: "NotAllowed"},
		); err != nil {
			return err
		}
		if err := waitForGatewayListenerSets(ctx, gatewayConn, names.namespace, names.gateway, 0); err != nil {
			return err
		}
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, names.namespace, names.gateway, names.gatewayRoute, controllerName); err != nil {
			return err
		}
		address, err := httpRouteGatewayAddress(gatewayConn, names.namespace, names.gateway)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, names.namespace, address, "gw.example.test", "/gw", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 || result.Response.Namespace != names.namespace {
				return fmt.Errorf("Gateway route returned status %d and namespace %q, want 200 and %q", result.StatusCode, result.Response.Namespace, names.namespace)
			}
			return nil
		}); err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, names.namespace, address, "ls.example.test", "/ls", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("ListenerSet route returned status %d, want 404 before it is allowed", result.StatusCode)
			}
			return nil
		})
	}
	step2Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForListenerSet(ctx, gatewayConn, names.namespace, names.listenerSet, map[string]int32{"ls-http": 1},
			metav1.Condition{Type: "Accepted", Status: metav1.ConditionTrue, Reason: "Accepted"},
			metav1.Condition{Type: "Programmed", Status: metav1.ConditionTrue, Reason: "Programmed"},
		); err != nil {
			return err
		}
		if err := waitForGatewayListenerSets(ctx, gatewayConn, names.namespace, names.gateway, 1); err != nil {
			return err
		}
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, names.namespace, names.gateway, names.gatewayRoute, controllerName); err != nil {
			return err
		}
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, names.namespace, names.gateway, names.listenerSetRoute, controllerName); err != nil {
			return err
		}
		address, err := httpRouteGatewayAddress(gatewayConn, names.namespace, names.gateway)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, names.namespace, address, "ls.example.test", "/ls", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 || result.Response.Path != "/ls" || result.Response.Namespace != names.namespace {
				return fmt.Errorf("ListenerSet route returned status %d, path %q, namespace %q; want 200, /ls, %q", result.StatusCode, result.Response.Path, result.Response.Namespace, names.namespace)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, names.namespace, address, "gw.example.test", "/ls", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("Gateway hostname returned status %d for the ListenerSet route path, want 404", result.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, names.namespace, address, "gw.example.test", "/gw", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 {
				return fmt.Errorf("Gateway route returned status %d, want 200", result.StatusCode)
			}
			return nil
		})
	}
	step4Check := func(*terraform.State) error {
		conn, err := gatewayClient()
		if err != nil {
			return err
		}
		_, err = conn.GatewayV1().ListenerSets(names.namespace).Get(context.Background(), names.listenerSet, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			if err != nil {
				return err
			}
			return fmt.Errorf("ListenerSet %s/%s still exists after removal", names.namespace, names.listenerSet)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForGatewayListenerSets(ctx, gatewayConn, names.namespace, names.gateway, 0); err != nil {
			return err
		}
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, names.namespace, names.gateway, names.gatewayRoute, controllerName); err != nil {
			return err
		}
		address, err := httpRouteGatewayAddress(gatewayConn, names.namespace, names.gateway)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		if err := retryHTTPRouteProbe(main, names.namespace, address, "ls.example.test", "/ls", func(result httpRouteProbeResult) error {
			if result.StatusCode != 404 {
				return fmt.Errorf("ListenerSet route returned status %d after removal, want 404", result.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, names.namespace, address, "gw.example.test", "/gw", func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 || result.Response.Namespace != names.namespace {
				return fmt.Errorf("Gateway route returned status %d and namespace %q after removal, want 200 and %q", result.StatusCode, result.Response.Namespace, names.namespace)
			}
			return nil
		})
	}

	testCase.Steps = []resource.TestStep{
		{
			Config: config(1), Check: step1Check,
			ConfigStateChecks: []statecheck.StateCheck{
				gatewaySameUID.AddStateValue(gatewayResourceName, gatewayUIDPath),
				listenerSetSameUID.AddStateValue(listenerSetResourceName, listenerSetUIDPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		{
			Config: config(2), Check: step2Check,
			ConfigStateChecks: []statecheck.StateCheck{
				gatewaySameUID.AddStateValue(gatewayResourceName, gatewayUIDPath),
				listenerSetSameUID.AddStateValue(listenerSetResourceName, listenerSetUIDPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(gatewayResourceName, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(listenerSetResourceName, plancheck.ResourceActionNoop),
				},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: config(3), Check: assertListenerSetDataSourceAccepted,
			ConfigStateChecks: []statecheck.StateCheck{
				gatewaySameUID.AddStateValue(gatewayResourceName, gatewayUIDPath),
				listenerSetSameUID.AddStateValue(listenerSetResourceName, listenerSetUIDPath),
				statecheck.ExpectKnownValue("data.kubernetes_gateway_v1.test", tfjsonpath.New("status").AtMapKey("attached_listener_sets"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue("data.kubernetes_gateway_listener_set_v1.test", tfjsonpath.New("status").AtMapKey("listeners"), knownvalue.ListExact([]knownvalue.Check{
					knownvalue.ObjectPartial(map[string]knownvalue.Check{
						"name": knownvalue.StringExact("ls-http"), "attached_routes": knownvalue.Int64Exact(1),
					}),
				})),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: config(4), Check: step4Check,
			ConfigStateChecks: []statecheck.StateCheck{
				gatewaySameUID.AddStateValue(gatewayResourceName, gatewayUIDPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(listenerSetResourceName, plancheck.ResourceActionDestroy),
					plancheck.ExpectResourceAction(listenerSetRouteResourceName, plancheck.ResourceActionDestroy),
					plancheck.ExpectResourceAction(gatewayResourceName, plancheck.ResourceActionNoop),
				},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

func listenerSetTrafficFlowConfig(names listenerSetFlowNames, step int) string {
	allowedListeners := ""
	if step >= 2 {
		allowedListeners = `allowed_listeners = { namespaces = { from = "Same" } }`
	}
	config := fmt.Sprintf(`
resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %q
  }
}

resource "kubernetes_deployment_v1" "echo" {
  metadata {
    name      = "echo"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    replicas = 1
    selector { match_labels = { app = "echo" } }
    template {
      metadata { labels = { app = "echo" } }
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

resource "kubernetes_service_v1" "echo" {
  metadata {
    name      = "echo"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    selector = { app = "echo" }
    port {
      port        = 8080
      target_port = 3000
    }
  }
}

resource "kubernetes_gateway_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    gateway_class_name = %q
    listeners          = [{ name = "http", port = 80, protocol = "HTTP", hostname = "gw.example.test" }]
    %s
  }
}

resource "kubernetes_gateway_http_route_v1" "gateway" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{ name = kubernetes_gateway_v1.test.metadata[0].name, section_name = "http" }]
    rules = [{
      matches      = [{ path = { type = "PathPrefix", value = "/gw" } }]
      backend_refs = [{ name = "echo", port = 8080 }]
    }]
  }
  depends_on = [kubernetes_deployment_v1.echo, kubernetes_service_v1.echo]
}
`, names.namespace, names.gateway, names.class, allowedListeners, names.gatewayRoute)

	if step <= 3 {
		config += fmt.Sprintf(`
resource "kubernetes_gateway_listener_set_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_ref = { name = kubernetes_gateway_v1.test.metadata[0].name }
    listeners  = [{ name = "ls-http", port = 80, protocol = "HTTP", hostname = "ls.example.test" }]
  }
}

resource "kubernetes_gateway_http_route_v1" "listener_set" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [{ kind = "ListenerSet", name = kubernetes_gateway_listener_set_v1.test.metadata[0].name, section_name = "ls-http" }]
    rules = [{
      matches      = [{ path = { type = "PathPrefix", value = "/ls" } }]
      backend_refs = [{ name = "echo", port = 8080 }]
    }]
  }
  depends_on = [kubernetes_deployment_v1.echo, kubernetes_service_v1.echo]
}
`, names.listenerSet, names.listenerSetRoute)
	}
	if step == 3 {
		config += listenerSetDataSourceConfig() + gatewayDataSourceConfig()
	}
	return config
}

func waitForListenerSet(ctx context.Context, client gatewayclient.Interface, namespace, name string, attachedRoutes map[string]int32, want ...metav1.Condition) error {
	lastStatus := ""
	err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		set, err := client.GatewayV1().ListenerSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		lastStatus = fmt.Sprintf("generation=%d conditions=%#v listeners=%#v", set.Generation, set.Status.Conditions, set.Status.Listeners)
		for _, expected := range want {
			matched := false
			for _, condition := range set.Status.Conditions {
				if condition.Type != expected.Type || condition.Status != expected.Status || condition.ObservedGeneration != set.Generation {
					continue
				}
				if expected.Reason != "" && condition.Reason != expected.Reason {
					continue
				}
				matched = true
				break
			}
			if !matched {
				return false, nil
			}
		}
		for listenerName, expectedCount := range attachedRoutes {
			matched := false
			for _, listener := range set.Status.Listeners {
				if string(listener.Name) != listenerName {
					continue
				}
				if listener.AttachedRoutes != expectedCount {
					return false, nil
				}
				matched = true
				break
			}
			if !matched {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		if lastStatus != "" {
			return fmt.Errorf("ListenerSet %s/%s status did not converge (last status: %s): %w", namespace, name, lastStatus, err)
		}
		return fmt.Errorf("ListenerSet %s/%s status did not converge: %w", namespace, name, err)
	}
	return nil
}

func waitForGatewayListenerSets(ctx context.Context, client gatewayclient.Interface, namespace, gatewayName string, want int32) error {
	lastStatus := ""
	err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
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
		attached := int32(0)
		if gateway.Status.AttachedListenerSets != nil {
			attached = *gateway.Status.AttachedListenerSets
		}
		lastStatus = fmt.Sprintf("generation=%d conditions=%#v attachedListenerSets=%d", gateway.Generation, gateway.Status.Conditions, attached)
		return programmed && attached == want, nil
	})
	if err != nil {
		if lastStatus != "" {
			return fmt.Errorf("Gateway %s/%s attached ListenerSet count did not converge to %d (last status: %s): %w", namespace, gatewayName, want, lastStatus, err)
		}
		return fmt.Errorf("Gateway %s/%s attached ListenerSet count did not converge to %d: %w", namespace, gatewayName, want, err)
	}
	return nil
}

func assertListenerSetDataSourceAccepted(state *terraform.State) error {
	const address = "data.kubernetes_gateway_listener_set_v1.test"
	dataSource := state.RootModule().Resources[address]
	if dataSource == nil || dataSource.Primary == nil {
		return fmt.Errorf("ListenerSet data source is missing from state")
	}
	attributes := dataSource.Primary.Attributes
	conditionCount, err := strconv.Atoi(attributes["status.conditions.#"])
	if err != nil {
		return fmt.Errorf("reading ListenerSet data-source condition count: %w", err)
	}
	accepted, programmed := false, false
	for conditionIndex := 0; conditionIndex < conditionCount; conditionIndex++ {
		prefix := fmt.Sprintf("status.conditions.%d", conditionIndex)
		if attributes[prefix+".status"] != "True" {
			continue
		}
		switch attributes[prefix+".type"] {
		case "Accepted":
			accepted = true
		case "Programmed":
			programmed = true
		}
	}
	if !accepted || !programmed {
		return fmt.Errorf("ListenerSet data source does not have Accepted=True and Programmed=True conditions")
	}
	return nil
}
