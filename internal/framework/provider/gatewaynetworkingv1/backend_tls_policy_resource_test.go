// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1_test

import (
	"context"
	"encoding/json"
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

func TestAccBackendTLSPolicyV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-backend-tls-policy")
	namespace := "default"
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	dataSourceName := "data.kubernetes_gateway_backend_tls_policy_v1.test"
	testCase, client := testAccBackendTLSPolicyResourceTestCase(t)
	baseConfig := backendTLSPolicyConfig(name, namespace, backendTLSPolicyMinimalSpec())
	updatedSpec := `
target_refs = [
  {
    group        = ""
    kind         = "Service"
    name         = "tf-acc-backend"
    section_name = "https"
  },
  {
    group        = ""
    kind         = "Service"
    name         = "tf-acc-backend"
    section_name = "grpc"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "Secret"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "Hostname"
      hostname = "*.example.com"
    },
    {
      type = "URI"
      uri  = "spiffe://td/ns/a/sa/b"
    },
  ]
}
options = {
  "example.com/alpn"        = "h2"
  "example.com/min-version" = "1.3"
}
`
	updatedConfig := backendTLSPolicyConfig(name, namespace, updatedSpec)
	shrinkSpec := `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs        = []
  well_known_ca_certificates = "System"
  hostname                   = "backend.example.com"
  subject_alt_names          = []
}
options = {}
`
	shrinkConfig := backendTLSPolicyConfig(name, namespace, shrinkSpec)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

	checkMinimal := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil {
			return fmt.Errorf("missing primary state for %s", resourceName)
		}
		if string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("BackendTLSPolicy API and state UIDs differ")
		}
		if len(object.Spec.TargetRefs) != 1 {
			return fmt.Errorf("expected one target reference, got %#v", object.Spec.TargetRefs)
		}
		target := object.Spec.TargetRefs[0]
		if string(target.Group) != "" || string(target.Kind) != "Service" || string(target.Name) != "tf-acc-backend" || target.SectionName != nil {
			return fmt.Errorf("unexpected minimal target reference: %#v", target)
		}
		if len(object.Spec.Validation.CACertificateRefs) != 1 {
			return fmt.Errorf("expected one CA reference, got %#v", object.Spec.Validation.CACertificateRefs)
		}
		ca := object.Spec.Validation.CACertificateRefs[0]
		if string(ca.Group) != "" || string(ca.Kind) != "ConfigMap" || string(ca.Name) != "tf-acc-ca" {
			return fmt.Errorf("unexpected minimal CA reference: %#v", ca)
		}
		if object.Spec.Validation.WellKnownCACertificates != nil || len(object.Spec.Validation.SubjectAltNames) != 0 || len(object.Spec.Options) != 0 {
			return fmt.Errorf("unexpected optional values in minimal spec: %#v", object.Spec)
		}
		if len(object.Status.Ancestors) != 0 {
			return fmt.Errorf("expected empty status.ancestors without a controller, got %#v", object.Status.Ancestors)
		}
		return nil
	}

	checkUpdated := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("BackendTLSPolicy API and state UIDs differ after update")
		}
		if len(object.Spec.TargetRefs) != 2 {
			return fmt.Errorf("unexpected updated target references: %#v", object.Spec.TargetRefs)
		}
		for index, sectionName := range []string{"https", "grpc"} {
			target := object.Spec.TargetRefs[index]
			if string(target.Group) != "" || string(target.Kind) != "Service" || string(target.Name) != "tf-acc-backend" || target.SectionName == nil || string(*target.SectionName) != sectionName {
				return fmt.Errorf("unexpected updated target reference %d: %#v", index, target)
			}
		}
		if len(object.Spec.Validation.CACertificateRefs) != 1 {
			return fmt.Errorf("unexpected updated CA references: %#v", object.Spec.Validation.CACertificateRefs)
		}
		ca := object.Spec.Validation.CACertificateRefs[0]
		if string(ca.Group) != "" || string(ca.Kind) != "Secret" || string(ca.Name) != "tf-acc-ca" {
			return fmt.Errorf("unexpected updated CA reference: %#v", ca)
		}
		if string(object.Spec.Validation.Hostname) != "backend.example.com" || len(object.Spec.Validation.SubjectAltNames) != 2 {
			return fmt.Errorf("unexpected updated validation: %#v", object.Spec.Validation)
		}
		hostnameSAN, uriSAN := object.Spec.Validation.SubjectAltNames[0], object.Spec.Validation.SubjectAltNames[1]
		if string(hostnameSAN.Type) != "Hostname" || string(hostnameSAN.Hostname) != "*.example.com" || string(hostnameSAN.URI) != "" {
			return fmt.Errorf("unexpected first subject alternative name: %#v", hostnameSAN)
		}
		if string(uriSAN.Type) != "URI" || string(uriSAN.URI) != "spiffe://td/ns/a/sa/b" || string(uriSAN.Hostname) != "" {
			return fmt.Errorf("unexpected second subject alternative name: %#v", uriSAN)
		}
		if len(object.Spec.Options) != 2 || string(object.Spec.Options["example.com/alpn"]) != "h2" || string(object.Spec.Options["example.com/min-version"]) != "1.3" {
			return fmt.Errorf("unexpected updated options: %#v", object.Spec.Options)
		}
		return nil
	}

	checkShrink := func(state *terraform.State) error {
		conn, err := client()
		if err != nil {
			return err
		}
		object, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		resourceState := state.RootModule().Resources[resourceName]
		if resourceState == nil || resourceState.Primary == nil || string(object.UID) != resourceState.Primary.Attributes["metadata.0.uid"] {
			return fmt.Errorf("BackendTLSPolicy API and state UIDs differ after shrinking")
		}
		if len(object.Spec.TargetRefs) != 1 {
			return fmt.Errorf("expected one target reference after shrinking, got %#v", object.Spec.TargetRefs)
		}
		target := object.Spec.TargetRefs[0]
		if string(target.Group) != "" || string(target.Kind) != "Service" || string(target.Name) != "tf-acc-backend" || target.SectionName != nil {
			return fmt.Errorf("unexpected shrunk target reference: %#v", target)
		}
		if object.Spec.Validation.WellKnownCACertificates == nil || string(*object.Spec.Validation.WellKnownCACertificates) != "System" {
			return fmt.Errorf("unexpected well-known CA value after shrinking: %#v", object.Spec.Validation.WellKnownCACertificates)
		}
		if len(object.Spec.Validation.CACertificateRefs) != 0 || len(object.Spec.Validation.SubjectAltNames) != 0 || len(object.Spec.Options) != 0 {
			return fmt.Errorf("empty optional values remain in the API spec: %#v", object.Spec)
		}
		return nil
	}

	firstStep := resource.TestStep{
		Config: baseConfig,
		Check: resource.ComposeAggregateTestCheckFunc(
			checkMinimal,
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", dataSourceName, "metadata.0.uid"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.target_refs.0.group", dataSourceName, "spec.target_refs.0.group"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.target_refs.0.name", dataSourceName, "spec.target_refs.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.validation.hostname", dataSourceName, "spec.validation.hostname"),
			resource.TestCheckResourceAttrPair(resourceName, "spec.validation.ca_certificate_refs.0.kind", dataSourceName, "spec.validation.ca_certificate_refs.0.kind"),
		),
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("target_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("target_refs").AtSliceIndex(0).AtMapKey("section_name"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("ca_certificate_refs").AtSliceIndex(0).AtMapKey("group"), knownvalue.StringExact("")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("well_known_ca_certificates"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("subject_alt_names"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("options"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status").AtMapKey("ancestors"), knownvalue.ListExact([]knownvalue.Check{})),
		},
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		},
	}
	updatedStep := resource.TestStep{
		Config: updatedConfig,
		Check:  checkUpdated,
		ConfigStateChecks: []statecheck.StateCheck{
			sameUID.AddStateValue(resourceName, uidPath),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("target_refs"), knownvalue.ListExact([]knownvalue.Check{
				knownvalue.ObjectExact(map[string]knownvalue.Check{
					"group": knownvalue.StringExact(""), "kind": knownvalue.StringExact("Service"),
					"name": knownvalue.StringExact("tf-acc-backend"), "section_name": knownvalue.StringExact("https"),
				}),
				knownvalue.ObjectExact(map[string]knownvalue.Check{
					"group": knownvalue.StringExact(""), "kind": knownvalue.StringExact("Service"),
					"name": knownvalue.StringExact("tf-acc-backend"), "section_name": knownvalue.StringExact("grpc"),
				}),
			})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("subject_alt_names"), knownvalue.ListExact([]knownvalue.Check{
				knownvalue.ObjectExact(map[string]knownvalue.Check{
					"type": knownvalue.StringExact("Hostname"), "hostname": knownvalue.StringExact("*.example.com"), "uri": knownvalue.Null(),
				}),
				knownvalue.ObjectExact(map[string]knownvalue.Check{
					"type": knownvalue.StringExact("URI"), "hostname": knownvalue.Null(), "uri": knownvalue.StringExact("spiffe://td/ns/a/sa/b"),
				}),
			})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("options"), knownvalue.MapExact(map[string]knownvalue.Check{
				"example.com/alpn":        knownvalue.StringExact("h2"),
				"example.com/min-version": knownvalue.StringExact("1.3"),
			})),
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
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("target_refs"), knownvalue.ListExact([]knownvalue.Check{
				knownvalue.ObjectExact(map[string]knownvalue.Check{
					"group": knownvalue.StringExact(""), "kind": knownvalue.StringExact("Service"),
					"name": knownvalue.StringExact("tf-acc-backend"), "section_name": knownvalue.Null(),
				}),
			})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("ca_certificate_refs"), knownvalue.ListExact([]knownvalue.Check{})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("well_known_ca_certificates"), knownvalue.StringExact("System")),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("validation").AtMapKey("subject_alt_names"), knownvalue.ListExact([]knownvalue.Check{})),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtMapKey("options"), knownvalue.MapExact(map[string]knownvalue.Check{})),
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
		updatedStep,
		shrinkStep,
	}
	resource.ParallelTest(t, testCase)
}

func TestAccBackendTLSPolicyV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-backend-tls-policy-disappears")
	namespace := "default"
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	testCase, client := testAccBackendTLSPolicyResourceTestCase(t)
	config := backendTLSPolicyResourceConfig(name, namespace, backendTLSPolicyMinimalSpec())
	var oldUID string
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: func(state *terraform.State) error {
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			oldUID = string(object.UID)
			if err := conn.GatewayV1().BackendTLSPolicies(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
				return err
			}
			resourceState := state.RootModule().Resources[resourceName]
			if resourceState == nil || resourceState.Primary == nil || resourceState.Primary.Attributes["metadata.0.uid"] != oldUID {
				return fmt.Errorf("missing original BackendTLSPolicy state")
			}
			return wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
				_, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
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
				return fmt.Errorf("BackendTLSPolicy was not recreated with a new UID")
			}
			conn, err := client()
			if err != nil {
				return err
			}
			object, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if string(object.UID) != uid {
				return fmt.Errorf("BackendTLSPolicy API and state UIDs differ after recreation")
			}
			return nil
		}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}},
	}
	resource.ParallelTest(t, testCase)
}

func TestAccBackendTLSPolicyV1_generatedName(t *testing.T) {
	prefix := "tf-acc-btp-"
	namespace := "default"
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	testCase, _ := testAccBackendTLSPolicyResourceTestCase(t)
	metadata := fmt.Sprintf(`generate_name = %q
namespace = %q`, prefix, namespace)
	config := backendTLSPolicyResourceConfigWithMetadata(metadata, backendTLSPolicyMinimalSpec()) + backendTLSPolicyDataSourceConfig()
	testCase.Steps = []resource.TestStep{
		{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+")),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.name", "data.kubernetes_gateway_backend_tls_policy_v1.test", "metadata.0.name"),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_backend_tls_policy_v1.test", "metadata.0.uid"),
		)},
		{ResourceName: resourceName, ImportState: true, ImportStateVerify: true},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

func TestAccBackendTLSPolicyV1_nameReplacement(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-btp-old")
	newName := acctest.RandomWithPrefix("tf-acc-btp-new")
	namespace := "default"
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	testCase, client := testAccBackendTLSPolicyResourceTestCase(t)
	config := backendTLSPolicyConfig(name, namespace, backendTLSPolicyMinimalSpec())
	updated := backendTLSPolicyConfig(newName, namespace, backendTLSPolicyMinimalSpec())
	differentUID := statecheck.CompareValue(compare.ValuesDiffer())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}},
		{Config: updated, ConfigStateChecks: []statecheck.StateCheck{differentUID.AddStateValue(resourceName, uidPath)}, ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		}, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceName, "id", namespace+"/"+newName),
			resource.TestCheckResourceAttrPair(resourceName, "metadata.0.uid", "data.kubernetes_gateway_backend_tls_policy_v1.test", "metadata.0.uid"),
			func(*terraform.State) error {
				conn, err := client()
				if err != nil {
					return err
				}
				_, err = conn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("old BackendTLSPolicy %s/%s remains after replacement", namespace, name)
			},
		)},
	}
	resource.ParallelTest(t, testCase)
}

func TestAccBackendTLSPolicyV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-btp-identity")
	namespace := "default"
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	testCase, _ := testAccBackendTLSPolicyResourceTestCase(t)
	testCase.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	config := backendTLSPolicyConfig(name, namespace, backendTLSPolicyMinimalSpec())
	testCase.Steps = []resource.TestStep{
		{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
				"name": knownvalue.StringExact(name), "namespace": knownvalue.StringExact(namespace),
				"kind": knownvalue.StringExact("BackendTLSPolicy"), "api_version": knownvalue.StringExact("gateway.networking.k8s.io/v1"),
			}),
		}},
		{ResourceName: resourceName, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		{Config: config, PlanOnly: true},
	}
	resource.ParallelTest(t, testCase)
}

func TestAccBackendTLSPolicyV1_invalidConfig(t *testing.T) {
	targetRefs := make([]string, 17)
	for index := range targetRefs {
		targetRefs[index] = fmt.Sprintf(`  {
    group = ""
    kind  = "Service"
    name  = %q
  }`, "s"+strconv.Itoa(index))
	}
	caRefs := make([]string, 9)
	for index := range caRefs {
		caRefs[index] = fmt.Sprintf(`    {
      group = ""
      kind  = "ConfigMap"
      name  = %q
    }`, "c"+strconv.Itoa(index))
	}
	subjectAltNames := make([]string, 6)
	for index := range subjectAltNames {
		subjectAltNames[index] = fmt.Sprintf(`    {
      type     = "Hostname"
      hostname = %q
    }`, "h"+strconv.Itoa(index)+".example.com")
	}
	optionKeys := make([]string, 17)
	for index := range optionKeys {
		optionKeys[index] = `  "example.com/k` + strconv.Itoa(index) + `" = "v"`
	}
	longHostname := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("a", 62)
	minimal := backendTLSPolicyMinimalSpec()
	for _, scenario := range []struct {
		name, spec, message string
	}{
		{
			name: "targetSectionConsistency",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "s"
  },
  {
    group        = ""
    kind         = "Service"
    name         = "s"
    section_name = "https"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)Invalid\s+BackendTLSPolicy\s+target\s+references.*every\s+one\s+of\s+them\s+must\s+set\s+section_name`,
		},
		{
			name: "targetSectionUniqueness",
			spec: `
target_refs = [
  {
    group        = ""
    kind         = "Service"
    name         = "s"
    section_name = "https"
  },
  {
    group        = ""
    kind         = "Service"
    name         = "s"
    section_name = "https"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)Invalid\s+BackendTLSPolicy\s+target\s+references.*section_name\s+must\s+be\s+unique`,
		},
		{
			name: "caAndWellKnown",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  well_known_ca_certificates = "System"
  hostname                   = "backend.example.com"
}
`,
			message: `(?s)Invalid\s+BackendTLSPolicy\s+validation.*must\s+not\s+contain\s+both`,
		},
		{
			name: "neitherCANorWellKnown",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  hostname = "backend.example.com"
}
`,
			message: `(?s)Invalid\s+BackendTLSPolicy\s+validation.*must\s+specify\s+either`,
		},
		{
			name: "sanHostnameMissing",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type = "Hostname"
    },
  ]
}
`,
			message: `(?s)Missing\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*A\s+Hostname\s+subject\s+alternative\s+name\s+must\s+set\s+hostname`,
		},
		{
			name: "sanHostnameWithURI",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "URI"
      uri      = "spiffe://td/ns/a"
      hostname = "a.example.com"
    },
  ]
}
`,
			message: `(?s)Unexpected\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*hostname\s+must\s+not\s+be\s+set\s+when\s+the\s+type\s+is\s+URI`,
		},
		{
			name: "sanURIMissing",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type = "URI"
    },
  ]
}
`,
			message: `(?s)Missing\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*A\s+URI\s+subject\s+alternative\s+name\s+must\s+set\s+uri`,
		},
		{
			name: "sanURIWithHostname",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "Hostname"
      hostname = "a.example.com"
      uri      = "spiffe://td/ns/a"
    },
  ]
}
`,
			message: `(?s)Unexpected\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*uri\s+must\s+not\s+be\s+set\s+when\s+the\s+type\s+is\s+Hostname`,
		},
		{
			name: "sanURIOnlyHostnameMissing",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "URI"
      hostname = "backend.example.com"
    },
  ]
}
`,
			message: `(?s)Missing\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*A\s+URI\s+subject\s+alternative\s+name\s+must\s+set\s+uri`,
		},
		{
			name: "sanURIOnlyHostnameUnexpected",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "URI"
      hostname = "backend.example.com"
    },
  ]
}
`,
			message: `(?s)Unexpected\s+BackendTLSPolicy\s+subject\s+alternative\s+name\s+member.*hostname\s+must\s+not\s+be\s+set\s+when\s+the\s+type\s+is\s+URI`,
		},
		{
			name: "targetRefsMissing",
			spec: `
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)attribute\s+"target_refs"\s+is\s+required`,
		},
		{
			name: "targetGroupMissing",
			spec: `
target_refs = [
  {
    kind = "Service"
    name = "s"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)attribute\s+"group"\s+is\s+required`,
		},
		{
			name: "validationMissing",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
`,
			message: `(?s)attribute\s+"validation"\s+is\s+required`,
		},
		{
			name: "hostnameMissing",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
}
`,
			message: `(?s)attribute\s+"hostname"\s+is\s+required`,
		},
		{
			name: "sanTypeInvalid",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "IP"
      hostname = "a.example.com"
    },
  ]
}
`,
			message: `(?s)subject_alt_names\[0\]\.type.*value\s+must\s+be\s+one\s+of`,
		},
		{
			name: "targetRefsEmpty",
			spec: `
target_refs = []
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)spec\.target_refs.*at\s+least\s+1\s+elements,\s+got:\s+0`,
		},
		{
			name: "targetRefsTooMany",
			spec: "\ntarget_refs = [\n" + strings.Join(targetRefs, ",\n") + `
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)spec\.target_refs.*at\s+most\s+16\s+elements,\s+got:\s+17`,
		},
		{
			name: "caRefsTooMany",
			spec: "\ntarget_refs = [\n  {\n    group = \"\"\n    kind  = \"Service\"\n    name  = \"tf-acc-backend\"\n  },\n]\nvalidation = {\n  ca_certificate_refs = [\n" + strings.Join(caRefs, ",\n") + `
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)ca_certificate_refs.*at\s+most\s+8\s+elements,\s+got:\s+9`,
		},
		{
			name: "sanTooMany",
			spec: "\ntarget_refs = [\n  {\n    group = \"\"\n    kind  = \"Service\"\n    name  = \"tf-acc-backend\"\n  },\n]\nvalidation = {\n  ca_certificate_refs = [\n    {\n      group = \"\"\n      kind  = \"ConfigMap\"\n      name  = \"tf-acc-ca\"\n    },\n  ]\n  hostname = \"backend.example.com\"\n  subject_alt_names = [\n" + strings.Join(subjectAltNames, ",\n") + `
  ]
}
`,
			message: `(?s)subject_alt_names.*at\s+most\s+5\s+elements,\s+got:\s+6`,
		},
		{
			name:    "optionsTooMany",
			spec:    "\ntarget_refs = [\n  {\n    group = \"\"\n    kind  = \"Service\"\n    name  = \"tf-acc-backend\"\n  },\n]\nvalidation = {\n  ca_certificate_refs = [\n    {\n      group = \"\"\n      kind  = \"ConfigMap\"\n      name  = \"tf-acc-ca\"\n    },\n  ]\n  hostname = \"backend.example.com\"\n}\noptions = {\n" + strings.Join(optionKeys, "\n") + "\n}\n",
			message: `(?s)spec\.options.*map\s+must\s+contain\s+at\s+most\s+16\s+elements,\s+got:\s+17`,
		},
		{
			name: "invalidSectionName",
			spec: `
target_refs = [
  {
    group        = ""
    kind         = "Service"
    name         = "tf-acc-backend"
    section_name = "Bad_Section"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`,
			message: `(?s)target_refs\[0\]\.section_name\s+must\s+match`,
		},
		{
			name:    "hostnameUppercase",
			spec:    strings.Replace(minimal, "backend.example.com", "Backend.example.com", 1),
			message: `(?s)validation\.hostname\s+must\s+match`,
		},
		{
			name:    "hostnameWildcard",
			spec:    strings.Replace(minimal, "backend.example.com", "*.example.com", 1),
			message: `(?s)validation\.hostname\s+must\s+match`,
		},
		{
			name:    "hostnameTooLong",
			spec:    "\ntarget_refs = [\n  {\n    group = \"\"\n    kind  = \"Service\"\n    name  = \"tf-acc-backend\"\n  },\n]\nvalidation = {\n  ca_certificate_refs = [\n    {\n      group = \"\"\n      kind  = \"ConfigMap\"\n      name  = \"tf-acc-ca\"\n    },\n  ]\n  hostname = " + strconv.Quote(longHostname) + "\n}\n",
			message: `(?s)validation\.hostname.*string\s+length\s+must\s+be\s+at\s+most\s+253,\s+got:\s+254`,
		},
		{
			name: "wellKnownEmpty",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  well_known_ca_certificates = ""
  hostname                   = "backend.example.com"
}
`,
			message: `(?s)well_known_ca_certificates.*string\s+length\s+must\s+be\s+at\s+least\s+1,\s+got:\s+0`,
		},
		{
			name: "sanHostnameUppercase",
			spec: `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
  subject_alt_names = [
    {
      type     = "Hostname"
      hostname = "A.example.com"
    },
  ]
}
`,
			message: `(?s)subject_alt_names\[0\]\.hostname\s+must\s+match`,
		},
		{
			name:    "optionValueTooLong",
			spec:    "\ntarget_refs = [\n  {\n    group = \"\"\n    kind  = \"Service\"\n    name  = \"tf-acc-backend\"\n  },\n]\nvalidation = {\n  ca_certificate_refs = [\n    {\n      group = \"\"\n      kind  = \"ConfigMap\"\n      name  = \"tf-acc-ca\"\n    },\n  ]\n  hostname = \"backend.example.com\"\n}\noptions = {\n  \"example.com/k\" = " + strconv.Quote(strings.Repeat("x", 4097)) + "\n}\n",
			message: `(?s)string\s+length\s+must\s+be\s+at\s+most\s+4096,\s+got:\s+4097`,
		},
		{
			name:    "metadataNameMissing",
			spec:    minimal,
			message: `(?s)Missing\s+BackendTLSPolicy\s+name.*Set\s+metadata\.name\s+or\s+metadata\.generate_name`,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-btp-invalid")
			testCase, _ := testAccBackendTLSPolicyResourceTestCase(t)
			config := backendTLSPolicyResourceConfig(name, "default", scenario.spec)
			if scenario.name == "metadataNameMissing" {
				config = backendTLSPolicyResourceConfigWithMetadata(`namespace = "default"`, scenario.spec)
			}
			testCase.Steps = []resource.TestStep{{
				Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(scenario.message),
			}}
			resource.ParallelTest(t, testCase)
		})
	}
}

func TestAccBackendTLSPolicyV1_dataSourceNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-btp-missing")
	testCase, _ := testAccBackendTLSPolicyResourceTestCase(t)
	testCase.Steps = []resource.TestStep{{
		Config: fmt.Sprintf(`
data "kubernetes_gateway_backend_tls_policy_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
}
`, name, "default"),
		PlanOnly: true, ExpectError: regexp.MustCompile(`backendtlspolicies\.gateway\.networking\.k8s\.io\s+".+"\s+not\s+found`),
	}}
	resource.ParallelTest(t, testCase)
}

func testAccBackendTLSPolicyResourceTestCase(t *testing.T) (resource.TestCase, func() (gatewayclient.Interface, error)) {
	t.Helper()
	testCase, client := testAccGatewayResourceTestCase(t)
	precheckShared := testCase.PreCheck
	testCase.PreCheck = func() {
		if precheckShared != nil {
			precheckShared()
		}
		testAccPreCheckGatewayAPI(t, "backendtlspolicies")
	}
	get := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, client, "kubernetes_gateway_backend_tls_policy_v1", get)
	return testCase, client
}

func backendTLSPolicyConfig(name, namespace, specHCL string) string {
	return backendTLSPolicyResourceConfig(name, namespace, specHCL) + backendTLSPolicyDataSourceConfig()
}

func backendTLSPolicyResourceConfigWithMetadata(metadataHCL, specHCL string) string {
	return fmt.Sprintf(`
resource "kubernetes_gateway_backend_tls_policy_v1" "test" {
  metadata {
%s
  }
  spec = {
%s
  }
}
`, backendTLSPolicyIndentHCL(metadataHCL), backendTLSPolicyIndentHCL(specHCL))
}

func backendTLSPolicyResourceConfig(name, namespace, specHCL string) string {
	metadata := fmt.Sprintf(`name = %q
namespace = %q`, name, namespace)
	return backendTLSPolicyResourceConfigWithMetadata(metadata, specHCL)
}

func backendTLSPolicyDataSourceConfig() string {
	return `
data "kubernetes_gateway_backend_tls_policy_v1" "test" {
  metadata {
    name      = kubernetes_gateway_backend_tls_policy_v1.test.metadata[0].name
    namespace = kubernetes_gateway_backend_tls_policy_v1.test.metadata[0].namespace
  }
}
`
}

func backendTLSPolicyMinimalSpec() string {
	return `
target_refs = [
  {
    group = ""
    kind  = "Service"
    name  = "tf-acc-backend"
  },
]
validation = {
  ca_certificate_refs = [
    {
      group = ""
      kind  = "ConfigMap"
      name  = "tf-acc-ca"
    },
  ]
  hostname = "backend.example.com"
}
`
}

func backendTLSPolicyIndentHCL(value string) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	for index := range lines {
		lines[index] = "    " + strings.TrimRight(lines[index], " \t")
	}
	return strings.Join(lines, "\n")
}

func TestAccBackendTLSPolicyV1_trafficFlow(t *testing.T) {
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
		testAccPreCheckGatewayAPI(t, "backendtlspolicies")
	}
	testAccPreCheckGatewayAPI(t, "gatewayclasses", "gateways", "httproutes", "backendtlspolicies")
	getPolicy := func(ctx context.Context, conn gatewayclient.Interface, namespace, name string) error {
		_, err := conn.GatewayV1().BackendTLSPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
		return err
	}
	testCase.CheckDestroy = gatewayRouteCheckDestroy(testCase.CheckDestroy, gatewayClient, "kubernetes_gateway_backend_tls_policy_v1", getPolicy)
	gatewayConn, err := gatewayClient()
	if err != nil {
		t.Fatalf("creating Gateway API client: %v", err)
	}
	controllerName := gatewayRouteFlowController(t, gatewayConn, className)
	caPEM, certPEM, keyPEM := gatewayTestCertificates(t, "backend.example.test")

	namespace := acctest.RandomWithPrefix("tf-acc-btp-flow")
	gatewayName := acctest.RandomWithPrefix("tf-acc-btp-gateway")
	routeName := acctest.RandomWithPrefix("tf-acc-btp-route")
	policyName := acctest.RandomWithPrefix("tf-acc-btp")
	resourceName := "kubernetes_gateway_backend_tls_policy_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	config := func(validation string) string {
		return backendTLSPolicyTrafficFlowConfig(namespace, gatewayName, routeName, policyName, className, caPEM, certPEM, keyPEM, validation)
	}
	caValidation := `ca_certificate_refs = [
  {
    group = ""
    kind  = "ConfigMap"
    name  = kubernetes_config_map_v1.ca.metadata[0].name
  },
]
hostname = "backend.example.test"
`
	sanValidation := `ca_certificate_refs = [
  {
    group = ""
    kind  = "ConfigMap"
    name  = kubernetes_config_map_v1.ca.metadata[0].name
  },
]
hostname = "sni.example.test"
subject_alt_names = [
  {
    type     = "Hostname"
    hostname = "backend.example.test"
  },
]
`
	missingCAValidation := strings.Replace(sanValidation, "kubernetes_config_map_v1.ca.metadata[0].name", `"btp-missing"`, 1)
	step1Config := config(caValidation)
	step2Config := config(sanValidation)
	step3Config := config(missingCAValidation)
	step4Config := config("")

	checkTLSResponse := func(wantServerName string) func(httpRouteProbeResult) error {
		return func(result httpRouteProbeResult) error {
			if result.StatusCode != 200 {
				return fmt.Errorf("BackendTLSPolicy probe returned status %d, want 200: %s", result.StatusCode, strings.TrimSpace(string(result.Body)))
			}
			probeNamespace, serverName, err := backendTLSPolicyProbeTLS(result)
			if err != nil {
				return err
			}
			if probeNamespace != namespace {
				return fmt.Errorf("BackendTLSPolicy probe returned namespace %q, want %q", probeNamespace, namespace)
			}
			if serverName != wantServerName {
				return fmt.Errorf("BackendTLSPolicy probe received SNI %q, want %q", serverName, wantServerName)
			}
			return nil
		}
	}
	probe := func(check func(httpRouteProbeResult) error) error {
		address, err := httpRouteGatewayAddress(gatewayConn, namespace, gatewayName)
		if err != nil {
			return err
		}
		main, err := mainClient()
		if err != nil {
			return err
		}
		return retryHTTPRouteProbe(main, namespace, address, "btp.example.test", "/", check)
	}
	step1Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, namespace, gatewayName, routeName, controllerName); err != nil {
			return err
		}
		if err := waitForBackendTLSPolicy(ctx, gatewayConn, namespace, policyName, gatewayName, controllerName,
			metav1.Condition{Type: "Accepted", Status: metav1.ConditionTrue},
			metav1.Condition{Type: "ResolvedRefs", Status: metav1.ConditionTrue},
		); err != nil {
			return err
		}
		return probe(checkTLSResponse("backend.example.test"))
	}
	step2Check := func(state *terraform.State) error {
		if err := assertBackendTLSPolicyDataSourceAncestor(state, controllerName, gatewayName); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForBackendTLSPolicy(ctx, gatewayConn, namespace, policyName, gatewayName, controllerName,
			metav1.Condition{Type: "Accepted", Status: metav1.ConditionTrue},
			metav1.Condition{Type: "ResolvedRefs", Status: metav1.ConditionTrue},
		); err != nil {
			return err
		}
		return probe(checkTLSResponse("sni.example.test"))
	}
	step3Check := func(*terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForBackendTLSPolicy(ctx, gatewayConn, namespace, policyName, gatewayName, controllerName,
			metav1.Condition{Type: "Accepted", Status: metav1.ConditionFalse, Reason: "NoValidCACertificate"},
			metav1.Condition{Type: "ResolvedRefs", Status: metav1.ConditionFalse, Reason: "InvalidCACertificateRef"},
		); err != nil {
			return err
		}
		return probe(func(result httpRouteProbeResult) error {
			switch result.StatusCode {
			case 500, 502, 503:
				return nil
			default:
				return fmt.Errorf("invalid CA probe returned status %d, want 500, 502, or 503: %s", result.StatusCode, strings.TrimSpace(string(result.Body)))
			}
		})
	}
	step4Check := func(*terraform.State) error {
		_, err := gatewayConn.GatewayV1().BackendTLSPolicies(namespace).Get(context.Background(), policyName, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			if err != nil {
				return err
			}
			return fmt.Errorf("BackendTLSPolicy %s/%s remains after removal", namespace, policyName)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := waitForHTTPRouteAndGateway(ctx, gatewayConn, namespace, gatewayName, routeName, controllerName); err != nil {
			return err
		}
		return probe(func(result httpRouteProbeResult) error {
			if result.StatusCode != 400 {
				return fmt.Errorf("removed policy probe returned status %d, want 400: %s", result.StatusCode, strings.TrimSpace(string(result.Body)))
			}
			if !strings.Contains(string(result.Body), "Client sent an HTTP request to an HTTPS server") {
				return fmt.Errorf("removed policy probe did not report a plaintext request to the HTTPS backend: %s", strings.TrimSpace(string(result.Body)))
			}
			return nil
		})
	}
	testCase.Steps = []resource.TestStep{
		{
			Config: step1Config,
			Check:  step1Check,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: step2Config,
			Check:  step2Check,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: step3Config,
			Check:  step3Check,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceName, uidPath),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			Config: step4Config,
			Check:  step4Check,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroy)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
	resource.ParallelTest(t, testCase)
}

func backendTLSPolicyTrafficFlowConfig(namespace, gatewayName, routeName, policyName, className, caPEM, certPEM, keyPEM, validation string) string {
	policyConfig := ""
	if validation != "" {
		validationHCL := strings.ReplaceAll(strings.TrimSpace(validation), "\n", "\n      ")
		policyConfig = fmt.Sprintf(`
resource "kubernetes_gateway_backend_tls_policy_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    target_refs = [
      {
        group        = ""
        kind         = "Service"
        name         = "backend"
        section_name = "https"
      },
    ]
    validation = {
      %s
    }
  }
  depends_on = [kubernetes_gateway_http_route_v1.test]
}

data "kubernetes_gateway_backend_tls_policy_v1" "test" {
  metadata {
    name      = kubernetes_gateway_backend_tls_policy_v1.test.metadata[0].name
    namespace = kubernetes_gateway_backend_tls_policy_v1.test.metadata[0].namespace
  }
}
`, policyName, validationHCL)
	}
	return fmt.Sprintf(`
resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %q
  }
}

resource "kubernetes_config_map_v1" "ca" {
  metadata {
    name      = "btp-ca"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  data = {
    "ca.crt" = %q
  }
}

resource "kubernetes_secret_v1" "backend_tls" {
  metadata {
    name      = "backend-tls"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  type = "kubernetes.io/tls"
  data = {
    "tls.crt" = %q
    "tls.key" = %q
  }
}

resource "kubernetes_deployment_v1" "backend" {
  metadata {
    name      = "backend"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    replicas = 1
    selector {
      match_labels = {
        app = "backend"
      }
    }
    template {
      metadata {
        labels = {
          app = "backend"
        }
      }
      spec {
        volume {
          name = "tls"
          secret {
            secret_name = kubernetes_secret_v1.backend_tls.metadata[0].name
          }
        }
        container {
          name  = "echo"
          image = "registry.k8s.io/gateway-api/echo-basic:v1.6.0"
          port {
            container_port = 8443
          }
          env {
            name  = "HTTPS_PORT"
            value = "8443"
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

resource "kubernetes_service_v1" "backend" {
  metadata {
    name      = "backend"
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec {
    selector = {
      app = "backend"
    }
    port {
      name        = "https"
      port        = 443
      target_port = 8443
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
    listeners = [
      {
        name     = "http"
        port     = 80
        protocol = "HTTP"
        hostname = "*.example.test"
      },
    ]
  }
}

resource "kubernetes_gateway_http_route_v1" "test" {
  metadata {
    name      = %q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
  spec = {
    parent_refs = [
      {
        name         = kubernetes_gateway_v1.test.metadata[0].name
        section_name = "http"
      },
    ]
    hostnames = ["btp.example.test"]
    rules = [
      {
        backend_refs = [
          {
            name = "backend"
            port = 443
          },
        ]
      },
    ]
  }
  depends_on = [
    kubernetes_deployment_v1.backend,
    kubernetes_service_v1.backend,
  ]
}
%s
`, namespace, caPEM, certPEM, keyPEM, gatewayName, className, routeName, policyConfig)
}

func waitForBackendTLSPolicy(ctx context.Context, client gatewayclient.Interface, namespace, policyName, gatewayName, controllerName string, want ...metav1.Condition) error {
	return wait.PollUntilContextTimeout(ctx, 3*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		policy, err := client.GatewayV1().BackendTLSPolicies(namespace).Get(ctx, policyName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, ancestor := range policy.Status.Ancestors {
			if string(ancestor.ControllerName) != controllerName || string(ancestor.AncestorRef.Name) != gatewayName {
				continue
			}
			if ancestor.AncestorRef.Namespace != nil && string(*ancestor.AncestorRef.Namespace) != namespace {
				continue
			}
			conditionsMatch := true
			for _, expected := range want {
				found := false
				for _, condition := range ancestor.Conditions {
					if condition.Type != expected.Type || condition.Status != expected.Status || condition.ObservedGeneration != policy.Generation {
						continue
					}
					if expected.Reason != "" && condition.Reason != expected.Reason {
						continue
					}
					found = true
					break
				}
				if !found {
					conditionsMatch = false
					break
				}
			}
			if conditionsMatch {
				return true, nil
			}
		}
		return false, nil
	})
}

func backendTLSPolicyProbeTLS(result httpRouteProbeResult) (namespace, serverName string, err error) {
	var response struct {
		Namespace string `json:"namespace"`
		TLS       struct {
			ServerName string `json:"serverName"`
		} `json:"tls"`
	}
	if err := json.Unmarshal(result.Body, &response); err != nil {
		return "", "", fmt.Errorf("decoding BackendTLSPolicy probe response: %w; body: %s", err, string(result.Body))
	}
	if response.TLS.ServerName == "" {
		return response.Namespace, "", fmt.Errorf("BackendTLSPolicy probe response has no tls.serverName: %s", string(result.Body))
	}
	return response.Namespace, response.TLS.ServerName, nil
}

func assertBackendTLSPolicyDataSourceAncestor(state *terraform.State, controllerName, gatewayName string) error {
	dataSource := state.RootModule().Resources["data.kubernetes_gateway_backend_tls_policy_v1.test"]
	if dataSource == nil || dataSource.Primary == nil {
		return fmt.Errorf("BackendTLSPolicy data source is missing from state")
	}
	attributes := dataSource.Primary.Attributes
	ancestorCount, err := strconv.Atoi(attributes["status.ancestors.#"])
	if err != nil {
		return fmt.Errorf("reading BackendTLSPolicy data-source ancestor count: %w", err)
	}
	for ancestorIndex := 0; ancestorIndex < ancestorCount; ancestorIndex++ {
		prefix := fmt.Sprintf("status.ancestors.%d", ancestorIndex)
		if attributes[prefix+".controller_name"] != controllerName || attributes[prefix+".ancestor_ref.name"] != gatewayName {
			continue
		}
		conditionCount, err := strconv.Atoi(attributes[prefix+".conditions.#"])
		if err != nil {
			return fmt.Errorf("reading conditions for controller %q and Gateway %q: %w", controllerName, gatewayName, err)
		}
		for conditionIndex := 0; conditionIndex < conditionCount; conditionIndex++ {
			conditionPrefix := fmt.Sprintf("%s.conditions.%d", prefix, conditionIndex)
			if attributes[conditionPrefix+".type"] == "Accepted" && attributes[conditionPrefix+".status"] == "True" {
				return nil
			}
		}
		return fmt.Errorf("BackendTLSPolicy data source has no Accepted=True condition for Gateway %q and controller %q", gatewayName, controllerName)
	}
	return fmt.Errorf("BackendTLSPolicy data source has no ancestor for Gateway %q and controller %q", gatewayName, controllerName)
}
