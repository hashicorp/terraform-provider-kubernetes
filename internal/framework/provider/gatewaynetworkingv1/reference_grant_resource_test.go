// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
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
	ktypes "k8s.io/apimachinery/pkg/types"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

const referenceGrantResourceName = "kubernetes_gateway_reference_grant_v1.test"

// TestAccReferenceGrantV1_lifecycle verifies permission updates, import and data-source parity.
// Omitting the target name must remove it from both state and the API object.
func TestAccReferenceGrantV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	for index, target := range []string{"secret-a", "", "secret-b"} {
		config := referenceGrantConfig(name, namespace, target)
		checks := []resource.TestCheckFunc{
			testAccReferenceGrantSpec(client, namespace, name, referenceGrantExpectedSpec(name, target)),
			resource.TestCheckResourceAttr(referenceGrantResourceName, "id", namespace+"/"+name),
			resource.TestCheckResourceAttrPair(referenceGrantResourceName, "metadata.0.uid", "data.kubernetes_gateway_reference_grant_v1.test", "metadata.0.uid"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.from.0.namespace", name),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.to.0.group", ""),
		}
		if target == "" {
			checks = append(checks,
				resource.TestCheckNoResourceAttr(referenceGrantResourceName, "spec.to.0.name"),
				resource.TestCheckNoResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.to.0.name"))
		} else {
			checks = append(checks, resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.to.0.name", target))
		}
		step := resource.TestStep{
			Config: config, Check: resource.ComposeAggregateTestCheckFunc(checks...),
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		}
		if index > 0 {
			step.ConfigPlanChecks.PreApply = []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionUpdate)}
		}
		testCase.Steps = append(testCase.Steps, step,
			resource.TestStep{ResourceName: referenceGrantResourceName, ImportState: true, ImportStateVerify: true},
			resource.TestStep{Config: config, PlanOnly: true})
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_permissionLists verifies that multiple from/to
// permissions round-trip through updates and import.
func TestAccReferenceGrantV1_permissionLists(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	base := referenceGrantConfig(name, namespace, "secret-a")
	expanded := referenceGrantResourceConfigWithSpec(name, namespace, fmt.Sprintf(`
from = [
  { group = "gateway.networking.k8s.io", kind = "HTTPRoute", namespace = %q },
  { group = "gateway.networking.k8s.io", kind = "Gateway", namespace = %q }
]
to = [
  { group = "", kind = "Service" },
  { group = "", kind = "Secret", name = "secret-a" }
]
`, name, name)) + referenceGrantDataSourceConfig()
	want := referenceGrantExpectedSpec(name, "secret-a")
	want.From = append([]gatewayv1.ReferenceGrantFrom{{Group: "gateway.networking.k8s.io", Kind: "HTTPRoute", Namespace: gatewayv1.Namespace(name)}}, want.From...)
	want.To = append([]gatewayv1.ReferenceGrantTo{{Group: "", Kind: "Service"}}, want.To...)
	testCase.Steps = []resource.TestStep{
		{Config: base},
		{Config: expanded, Check: testAccReferenceGrantSpec(client, namespace, name, want),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionUpdate)}}},
		{ResourceName: referenceGrantResourceName, ImportState: true, ImportStateVerify: true},
		{Config: base, Check: resource.ComposeAggregateTestCheckFunc(
			testAccReferenceGrantSpec(client, namespace, name, referenceGrantExpectedSpec(name, "secret-a")),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.from.#", "1"),
			resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "spec.to.#", "1"),
		), ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionUpdate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_metadata verifies updates remove managed metadata
// without deleting labels or annotations added outside Terraform.
func TestAccReferenceGrantV1_metadata(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	base := referenceGrantConfig(name, namespace, "secret-a")
	labelled := strings.Replace(base, "metadata {", "metadata {\nlabels = { managed = \"yes\" }\nannotations = { managed = \"yes\" }", 1)
	testCase.Steps = []resource.TestStep{
		{Config: base},
		{Config: labelled, PreConfig: func() {
			conn, err := client()
			if err != nil {
				t.Fatal(err)
			}
			_, err = conn.GatewayV1().ReferenceGrants(namespace).Patch(context.Background(), name, ktypes.MergePatchType,
				[]byte(`{"metadata":{"labels":{"external.example/owner":"controller"},"annotations":{"external.example/owner":"controller"}}}`), metav1.PatchOptions{})
			if err != nil {
				t.Fatal(err)
			}
		}},
		{Config: base, Check: func(state *terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().ReferenceGrants(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			for _, values := range []map[string]string{object.Labels, object.Annotations} {
				if values["external.example/owner"] != "controller" {
					return fmt.Errorf("external metadata lost during update: %v", values)
				}
				if _, ok := values["managed"]; ok {
					return fmt.Errorf("removed managed metadata remains: %v", values)
				}
			}
			return resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(referenceGrantResourceName, "metadata.0.labels.external.example/owner"),
				resource.TestCheckResourceAttr("data.kubernetes_gateway_reference_grant_v1.test", "metadata.0.labels.external.example/owner", "controller"),
			)(state)
		}, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_disappears verifies an externally deleted grant is
// removed from state and recreated on the next apply.
func TestAccReferenceGrantV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	config := referenceGrantResourceConfig(name, namespace, "secret-a")
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(state *terraform.State) error {
			oldUID = state.RootModule().Resources[referenceGrantResourceName].Primary.Attributes["metadata.0.uid"]
			conn, err := client()
			if err != nil {
				return err
			}
			return conn.GatewayV1().ReferenceGrants(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
		}, ExpectNonEmptyPlan: true},
		{Config: config, Check: func(state *terraform.State) error {
			uid := state.RootModule().Resources[referenceGrantResourceName].Primary.Attributes["metadata.0.uid"]
			if uid == "" || uid == oldUID {
				return fmt.Errorf("ReferenceGrant was not recreated with a new UID")
			}
			return testAccReferenceGrantSpec(client, namespace, name, referenceGrantExpectedSpec(name, "secret-a"))(state)
		}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionCreate)}}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_generatedName verifies the server-assigned name is
// tracked in state, supports import and allows subsequent permission updates.
func TestAccReferenceGrantV1_generatedName(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, _ := testAccReferenceGrantTestCase(t)
	config := regexp.MustCompile(`\bname\s*=\s*`+regexp.QuoteMeta(fmt.Sprintf("%q", name))).ReplaceAllString(referenceGrantConfig(name, namespace, "secret-a"), fmt.Sprintf("generate_name = %q", name+"-"))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.TestMatchResourceAttr(referenceGrantResourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(name)+"-.+")),
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid"))}},
		{ResourceName: referenceGrantResourceName, ImportState: true, ImportStateVerify: true},
		{Config: strings.Replace(config, `"secret-a"`, `"secret-b"`, 1),
			ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid"))},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_nameReplacement verifies changing metadata.name
// replaces the grant and leaves no object under the previous name.
func TestAccReferenceGrantV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	config := referenceGrantConfig(name, namespace, "secret-a")
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid"))}},
		{Config: regexp.MustCompile(`\bname\s*=\s*`+regexp.QuoteMeta(fmt.Sprintf("%q", name))).ReplaceAllString(config, fmt.Sprintf("name = %q", name+"-new")),
			ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid"))},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().ReferenceGrants(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old ReferenceGrant remains after replacement")
			}},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_identity verifies resource identity values and
// imports the ReferenceGrant using only that identity.
func TestAccReferenceGrantV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, _ := testAccReferenceGrantTestCase(t)
	config := referenceGrantConfig(name, namespace, "secret-a")
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(referenceGrantResourceName, map[string]knownvalue.Check{
				"api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
				"kind":        knownvalue.StringExact("ReferenceGrant"),
				"namespace":   knownvalue.StringExact(namespace), "name": knownvalue.StringExact(name),
			}),
		}},
		{ResourceName: referenceGrantResourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_namespaceReplacement verifies changing metadata.namespace
// to a Terraform-created namespace replaces the grant and removes the old one.
func TestAccReferenceGrantV1_namespaceReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	namespace := "default"
	testCase, client := testAccReferenceGrantTestCase(t)
	namespaceConfig := fmt.Sprintf(`
resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %q
  }
}
`, name)
	base := namespaceConfig + referenceGrantConfig(name, namespace, "secret-a")
	moved := namespaceConfig + strings.Replace(referenceGrantConfig(name, namespace, "secret-a"), fmt.Sprintf("%q", namespace), "kubernetes_namespace_v1.test.metadata[0].name", 1)
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	testCase.Steps = []resource.TestStep{
		{Config: base, ConfigStateChecks: []statecheck.StateCheck{
			differentUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
		}},
		{Config: moved, ConfigStateChecks: []statecheck.StateCheck{
			differentUID.AddStateValue(referenceGrantResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")),
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(referenceGrantResourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			testAccReferenceGrantSpec(client, name, name, referenceGrantExpectedSpec(name, "secret-a")),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().ReferenceGrants(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("ReferenceGrant remains in its old namespace")
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_unknownSpec verifies an unknown target name is resolved
// during apply without losing the ReferenceGrant spec.
func TestAccReferenceGrantV1_unknownSpec(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	testCase, _ := testAccReferenceGrantTestCase(t)
	config := strings.Replace(referenceGrantConfig(name, "default", "secret-a"), `"secret-a"`, `terraform_data.target.output`, 1) + `
resource "terraform_data" "target" {
  input = "secret-a"
}
`
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.TestCheckResourceAttr(referenceGrantResourceName, "spec.to.0.name", "secret-a")},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_invalidConfig verifies invalid names and permission
// shapes are rejected by schema validation during planning.
func TestAccReferenceGrantV1_invalidConfig(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	base := referenceGrantResourceConfig(name, "default", "secret-a")
	for _, scenario := range []struct{ name, config, message string }{
		{"emptyName", strings.Replace(base, `"secret-a"`, `""`, 1), `length\s+must\s+be\s+at\s+least\s+1`},
		{"invalidGroup", strings.Replace(base, `"gateway.networking.k8s.io"`, `"invalid group"`, 1), `must\s+match`},
		{"invalidNamespace", regexp.MustCompile(`\bnamespace\s*=\s*`+regexp.QuoteMeta(fmt.Sprintf("%q", name))).ReplaceAllString(base, `namespace = "Invalid_NS"`), `must\s+match`},
		{"missingMetadataName", regexp.MustCompile(`\bname\s*=\s*`+regexp.QuoteMeta(fmt.Sprintf("%q", name))).ReplaceAllString(base, ""), `Missing\s+ReferenceGrant\s+name`},
		{"emptyFrom", referenceGrantResourceConfigWithSpec(name, "default", `from = []
to = [{ group = "", kind = "Secret" }]`), `at\s+least\s+1`},
		{"emptyTo", referenceGrantResourceConfigWithSpec(name, "default", fmt.Sprintf(`
from = [{ group = "gateway.networking.k8s.io", kind = "Gateway", namespace = %q }]
to = []
`, name)), `at\s+least\s+1`},
		{"missingGroup", referenceGrantResourceConfigWithSpec(name, "default", fmt.Sprintf(`
from = [{ group = "gateway.networking.k8s.io", kind = "Gateway", namespace = %q }]
to = [{ kind = "Secret" }]
`, name)), "group"},
		{"tooManySources", referenceGrantResourceConfigWithSpec(name, "default", fmt.Sprintf(`
from = [for i in range(17) : { group = "gateway.networking.k8s.io", kind = "Gateway", namespace = %q }]
to = [{ group = "", kind = "Secret" }]
`, name)), `at\s+most\s+16`},
		{"tooManyTargets", referenceGrantResourceConfigWithSpec(name, "default", fmt.Sprintf(`
from = [{ group = "gateway.networking.k8s.io", kind = "Gateway", namespace = %q }]
to = [for i in range(17) : { group = "", kind = "Secret", name = "secret-${i}" }]
`, name)), `at\s+most\s+16`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testCase, _ := testAccReferenceGrantTestCase(t)
			testCase.Steps = []resource.TestStep{{Config: scenario.config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message)}}
			resource.ParallelTest(t, testCase)
		})
	}
}

// TestAccReferenceGrantV1_importInvalidID verifies malformed namespace/name
// import IDs are rejected.
func TestAccReferenceGrantV1_importInvalidID(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant")
	testCase, _ := testAccReferenceGrantTestCase(t)
	testCase.Steps = []resource.TestStep{
		{Config: referenceGrantResourceConfig(name, "default", "secret-a")},
		{ResourceName: referenceGrantResourceName, ImportState: true, ImportStateId: "missing-namespace", ExpectError: regexp.MustCompile(`Invalid\s+ReferenceGrant\s+import\s+ID`)},
	}
	resource.ParallelTest(t, testCase)
}

// TestAccReferenceGrantV1_dataSourceNotFound verifies a missing ReferenceGrant
// returns the Kubernetes API not-found diagnostic.
func TestAccReferenceGrantV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-refgrant-missing")
	testCase, _ := testAccReferenceGrantTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_reference_grant_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
}
`, name, "default"),
		PlanOnly: true, ExpectError: regexp.MustCompile(`referencegrants\.gateway\.networking\.k8s\.io\s+"` + regexp.QuoteMeta(name) + `"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

// testAccReferenceGrantTestCase reuses the shared Gateway API test case and
// extends CheckDestroy to ReferenceGrants, whose IDs are namespace/name. The
// shared check runs first and skips resource types it does not know. PreCheck
// also needs the cluster to serve referencegrants; see
// testAccPreCheckGatewayAPI.
func testAccReferenceGrantTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		precheckShared()
		testAccPreCheckGatewayAPI(t, "referencegrants")
	}
	checkShared := testCase.CheckDestroy
	testCase.CheckDestroy = func(state *terraform.State) error {
		if err := checkShared(state); err != nil {
			return err
		}
		for address, rs := range state.RootModule().Resources {
			if strings.HasPrefix(address, "data.") || rs.Type != "kubernetes_gateway_reference_grant_v1" {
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
			_, err = conn.GatewayV1().ReferenceGrants(namespace).Get(context.Background(), name, metav1.GetOptions{})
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

// testAccReferenceGrantSpec verifies persisted API permissions and UID against
// Terraform state, rather than relying on state alone.
func testAccReferenceGrantSpec(client func() (gatewayclient.Interface, error), namespace, name string, want gatewayv1.ReferenceGrantSpec) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().ReferenceGrants(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(object.Spec, want) {
			return fmt.Errorf("ReferenceGrant API spec = %#v, want %#v", object.Spec, want)
		}
		if uid := state.RootModule().Resources[referenceGrantResourceName].Primary.Attributes["metadata.0.uid"]; uid == "" || uid != string(object.UID) {
			return fmt.Errorf("ReferenceGrant API/state UIDs differ")
		}
		return nil
	}
}

// referenceGrantExpectedSpec treats an empty test target as an omitted API
// name, matching the API nil-pointer representation.
func referenceGrantExpectedSpec(source, target string) gatewayv1.ReferenceGrantSpec {
	to := gatewayv1.ReferenceGrantTo{Group: "", Kind: "Secret"}
	if target != "" {
		name := gatewayv1.ObjectName(target)
		to.Name = &name
	}
	return gatewayv1.ReferenceGrantSpec{
		From: []gatewayv1.ReferenceGrantFrom{{Group: "gateway.networking.k8s.io", Kind: "Gateway", Namespace: gatewayv1.Namespace(source)}},
		To:   []gatewayv1.ReferenceGrantTo{to},
	}
}

// referenceGrantConfig links the lookup to the managed grant, so Terraform
// reads it after the resource write.
func referenceGrantConfig(name, namespace, target string) string {
	return referenceGrantResourceConfig(name, namespace, target) + referenceGrantDataSourceConfig()
}

// referenceGrantDataSourceConfig follows the generated name and namespace from
// resource state.
func referenceGrantDataSourceConfig() string {
	return `
data "kubernetes_gateway_reference_grant_v1" "test" {
  metadata {
    name      = kubernetes_gateway_reference_grant_v1.test.metadata[0].name
    namespace = kubernetes_gateway_reference_grant_v1.test.metadata[0].namespace
  }
}
`
}

// referenceGrantResourceConfig uses a run-specific source namespace, avoiding
// permissions for existing Gateways.
func referenceGrantResourceConfig(name, namespace, target string) string {
	targetName := ""
	if target != "" {
		targetName = fmt.Sprintf("name = %q", target)
	}
	return referenceGrantResourceConfigWithSpec(name, namespace, fmt.Sprintf(`
from = [{
  group = "gateway.networking.k8s.io"
  kind = "Gateway"
  namespace = %q
}]
to = [{
  group = ""
  kind = "Secret"
  %s
}]
`, name, targetName))
}

// referenceGrantResourceConfigWithSpec accepts raw spec HCL for permission and
// validation scenarios.
func referenceGrantResourceConfigWithSpec(name, namespace, spec string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_reference_grant_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  spec = {
    %s
  }
}
`, name, namespace, spec)
}
