// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// The two releases cover state with and without resource identity.
const (
	webhookConfigurationSDKv2Release       = "3.6.0"
	webhookConfigurationPreIdentityRelease = "2.37.1"
)

// An unchanged configuration must keep the same objects and plan no changes,
// whether the prior state came from an apply, a refresh or a release without identity.
func TestAccKubernetesWebhookConfigurationV1_upgradeFromSDKv2(t *testing.T) {
	for name, tc := range map[string]struct {
		release   string
		refreshed bool
	}{
		"refreshed":      {webhookConfigurationSDKv2Release, true},
		"withoutRefresh": {webhookConfigurationSDKv2Release, false},
		"preIdentity":    {webhookConfigurationPreIdentityRelease, true},
	} {
		t.Run(name, func(t *testing.T) {
			config := testAccWebhookConfigurationMigrationConfig(acctest.RandomWithPrefix("tf-acc-test"), "_v1")
			kept := testAccWebhookConfigurationsKept()
			released := func() resource.TestStep {
				return resource.TestStep{
					ExternalProviders: kubetest.ReleasedProvider(tc.release),
					Config:            config,
					ConfigStateChecks: kept("_v1"),
				}
			}
			test := resource.TestCase{
				PreCheck:     func() { kubetest.PreCheck(t) },
				CheckDestroy: testAccCheckWebhookConfigurationsDestroyed,
				Steps:        []resource.TestStep{released()},
			}
			if tc.refreshed {
				// A second run records what a refresh by the release stores.
				test.Steps = append(test.Steps, released())
			} else {
				test.AdditionalCLIOptions = &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}}
			}
			test.Steps = append(test.Steps, resource.TestStep{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: kept("_v1"),
			})
			resource.ParallelTest(t, test)
		})
	}
}

// Moving from a deprecated type to its versioned type must not modify the Kubernetes object.
func TestAccKubernetesWebhookConfigurationV1_moveFromDeprecatedType(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	kept := testAccWebhookConfigurationsKept()
	var moved strings.Builder
	var unchanged []plancheck.PlanCheck
	for _, address := range testAccWebhookConfigurationAddresses("") {
		target := strings.Replace(address, ".", "_v1.", 1)
		fmt.Fprintf(&moved, "\nmoved {\n  from = %s\n  to   = %s\n}\n", address, target)
		unchanged = append(unchanged, plancheck.ExpectResourceAction(target, plancheck.ResourceActionNoop))
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:               func() { kubetest.PreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:           testAccCheckWebhookConfigurationsDestroyed,
		Steps: []resource.TestStep{
			{
				ExternalProviders: kubetest.ReleasedProvider(webhookConfigurationSDKv2Release),
				Config:            testAccWebhookConfigurationMigrationConfig(name, ""),
				ConfigStateChecks: kept(""),
			},
			{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   testAccWebhookConfigurationMigrationConfig(name, "_v1") + moved.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             unchanged,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: kept("_v1"),
			},
		},
	})
}

// Kubernetes reports an omitted selector and an empty one alike. Release 3.6.0
// plans to add an empty selector block again after every apply. The block is
// kept, on an upgrade as for a new object, and can be removed.
func TestAccKubernetesWebhookConfigurationV1_emptySelectors(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	const upgraded, created = "kubernetes_validating_webhook_configuration_v1.test", "kubernetes_mutating_webhook_configuration_v1.test"
	config := func(kinds []string, selectors string) string {
		var config strings.Builder
		for _, kind := range kinds {
			fmt.Fprintf(&config, `
resource "kubernetes_%[1]s_webhook_configuration_v1" "test" {
  metadata {
    generate_name = "%[2]s-"
    labels        = {}
    annotations   = {}
  }
  webhook {
    name                      = "%[2]s.terraform.io"
    admission_review_versions = ["v1"]
    side_effects              = "None"
    client_config {
      url = "https://webhook.invalid/%[1]s"
    }
    %[3]s
  }
}
`, kind, name, selectors)
		}
		return config.String()
	}
	const empty = "namespace_selector {}\n    object_selector {}"
	selectors := func(count string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(upgraded, "webhook.0.namespace_selector.#", count),
			resource.TestCheckResourceAttr(upgraded, "webhook.0.object_selector.#", count),
			resource.TestCheckResourceAttr(created, "webhook.0.namespace_selector.#", count),
			resource.TestCheckResourceAttr(created, "webhook.0.object_selector.#", count),
		)
	}
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uid := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { kubetest.PreCheck(t) },
		CheckDestroy: testAccCheckWebhookConfigurationsDestroyed,
		Steps: []resource.TestStep{
			{
				ExternalProviders:  kubetest.ReleasedProvider(webhookConfigurationSDKv2Release),
				Config:             config([]string{"validating"}, empty),
				ExpectNonEmptyPlan: true,
				ConfigStateChecks:  []statecheck.StateCheck{sameUID.AddStateValue(upgraded, uid)},
			},
			{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   config([]string{"validating", "mutating"}, empty),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(upgraded, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(upgraded, uid)},
				Check:             selectors("1"),
			},
			{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   config([]string{"validating", "mutating"}, ""),
				Check:                    selectors("0"),
			},
		},
	})
}

// Values that are not known while planning, such as a CA bundle created in
// the same apply, plan and apply on create and on update.
func TestAccKubernetesMutatingWebhookConfigurationV1_unknownValues(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_mutating_webhook_configuration_v1.test"
	config := func(value string) string {
		return fmt.Sprintf(`resource "terraform_data" "test" {
  input = %[2]q
}

resource "kubernetes_mutating_webhook_configuration_v1" "test" {
  metadata {
    name = "%[1]s.terraform.io"
  }
  webhook {
    name                      = "%[1]s.terraform.io"
    admission_review_versions = ["v1"]
    side_effects              = "None"
    client_config {
      ca_bundle = terraform_data.test.output
      service {
        name      = terraform_data.test.output
        namespace = "default"
      }
    }
  }
}
`, name, value)
	}
	step := func(value string) resource.TestStep {
		return resource.TestStep{
			Config: config(value),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(resourceName, "webhook.0.client_config.0.ca_bundle", value),
				resource.TestCheckResourceAttr(resourceName, "webhook.0.client_config.0.service.0.name", value),
				resource.TestCheckResourceAttr(resourceName, "webhook.0.client_config.0.service.0.port", "443"),
			),
		}
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_4_0)},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckWebhookConfigurationsDestroyed,
		Steps:                    []resource.TestStep{step("first"), step("second")},
	})
}

// Webhooks keep the configured order. A change made in Kubernetes is put
// back, and an object deleted there is created again. Kubernetes requires
// side_effects, and its error is reported.
func TestAccKubernetesValidatingWebhookConfigurationV1_reorderDriftAndDeletion(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	objectName := name + ".terraform.io"
	resourceName := "kubernetes_validating_webhook_configuration_v1.test"
	webhook := func(prefix, attributes string) string {
		return fmt.Sprintf(`
  webhook {
    name                      = "%s.%s"
    admission_review_versions = ["v1"]
    failure_policy            = "Ignore"
    %s
    client_config {
      url = "https://webhook.invalid/validate"
    }
  }
`, prefix, objectName, attributes)
	}
	config := func(webhooks ...string) string {
		return fmt.Sprintf(`resource "kubernetes_validating_webhook_configuration_v1" "test" {
  metadata {
    name = %q
  }
  %s
}
`, objectName, strings.Join(webhooks, ""))
	}
	first, second := webhook("first", `side_effects = "None"`), webhook("second", `side_effects = "NoneOnDryRun"`)
	live := func(t *testing.T, change func(context.Context) error) func() {
		return func() {
			if err := change(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckWebhookConfigurationsDestroyed,
		Steps: []resource.TestStep{
			{
				Config:      config(webhook("first", "")),
				ExpectError: regexp.MustCompile(`sideEffects:\s+Unsupported value`),
			},
			{
				Config: config(first, second),
				Check:  resource.TestCheckResourceAttr(resourceName, "webhook.1.side_effects", "NoneOnDryRun"),
			},
			{
				Config: config(second, first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "webhook.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "webhook.0.name", "second."+objectName),
					resource.TestCheckResourceAttr(resourceName, "webhook.0.side_effects", "NoneOnDryRun"),
					resource.TestCheckResourceAttr(resourceName, "webhook.1.name", "first."+objectName),
				),
			},
			{
				PreConfig: live(t, func(ctx context.Context) error {
					conn, err := kubetest.Clientset()
					if err != nil {
						return err
					}
					_, err = conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Patch(ctx, objectName, k8stypes.JSONPatchType,
						[]byte(`[{"op":"replace","path":"/webhooks/0/timeoutSeconds","value":7}]`), metav1.PatchOptions{})
					return err
				}),
				Config: config(second, first),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(resourceName, "webhook.0.timeout_seconds", "10"),
			},
			{
				PreConfig: live(t, func(ctx context.Context) error {
					conn, err := kubetest.Clientset()
					if err != nil {
						return err
					}
					return conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Delete(ctx, objectName, metav1.DeleteOptions{})
				}),
				Config: config(second, first),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}

func testAccWebhookConfigurationAddresses(suffix string) []string {
	var addresses []string
	for _, kind := range []string{"mutating", "validating"} {
		for _, name := range []string{"minimal", "full"} {
			addresses = append(addresses, fmt.Sprintf("kubernetes_%s_webhook_configuration%s.%s", kind, suffix, name))
		}
	}
	return addresses
}

// testAccWebhookConfigurationsKept returns a function that gives, for each
// test step, the state checks that the objects of the migration configuration
// still have the UID and the resource version of the earlier steps.
func testAccWebhookConfigurationsKept() func(suffix string) []statecheck.StateCheck {
	metadata := tfjsonpath.New("metadata").AtSliceIndex(0)
	same := map[string]interface {
		AddStateValue(string, tfjsonpath.Path) statecheck.StateCheck
	}{}
	return func(suffix string) []statecheck.StateCheck {
		var checks []statecheck.StateCheck
		for i, address := range testAccWebhookConfigurationAddresses(suffix) {
			for _, field := range []string{"uid", "resource_version"} {
				key := fmt.Sprint(i, field)
				if same[key] == nil {
					same[key] = statecheck.CompareValue(compare.ValuesSame())
				}
				checks = append(checks, same[key].AddStateValue(address, metadata.AtMapKey(field)))
			}
		}
		return checks
	}
}

func testAccCheckWebhookConfigurationsDestroyed(s *terraform.State) error {
	conn, err := kubetest.Clientset()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		switch strings.TrimSuffix(rs.Type, "_v1") {
		case "kubernetes_mutating_webhook_configuration":
			_, err = conn.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		case "kubernetes_validating_webhook_configuration":
			_, err = conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		default:
			continue
		}
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("%s %s still exists or could not be read: %v", rs.Type, rs.Primary.ID, err)
		}
	}
	return nil
}

// testAccWebhookConfigurationMigrationConfig declares, for both kinds, a
// minimal configuration and one that sets every argument, with selector
// values left out in one webhook and explicitly empty in the other. suffix
// selects the deprecated types ("") or the versioned ones ("_v1").
func testAccWebhookConfigurationMigrationConfig(name, suffix string) string {
	var config strings.Builder
	for _, kind := range []string{"mutating", "validating"} {
		reinvocation := ""
		if kind == "mutating" {
			reinvocation = `reinvocation_policy       = "IfNeeded"`
		}
		fmt.Fprintf(&config, `
resource "kubernetes_%[1]s_webhook_configuration%[2]s" "minimal" {
  metadata {
    name = "%[3]s-%[1]s.terraform.io"
  }
  webhook {
    name                      = "%[3]s.terraform.io"
    admission_review_versions = ["v1"]
    side_effects              = "None"
    client_config {
      url = "https://webhook.invalid/minimal"
    }
  }
}

resource "kubernetes_%[1]s_webhook_configuration%[2]s" "full" {
  metadata {
    generate_name = "%[3]s-%[1]s-"
    labels = {
      app = "webhook"
    }
    annotations = {
      "example.com/owner" = "terraform"
    }
  }
  webhook {
    name                      = "service.%[3]s.terraform.io"
    admission_review_versions = ["v1", "v1beta1"]
    failure_policy            = "Ignore"
    match_policy              = "Exact"
    side_effects              = "NoneOnDryRun"
    timeout_seconds           = 5
    %[4]s
    client_config {
      ca_bundle = "test"
      service {
        name      = "example-service"
        namespace = "example-namespace"
        path      = "/webhook"
        port      = 8443
      }
    }
    namespace_selector {
      match_labels = {
        webhook = "enabled"
      }
      match_expressions {
        key      = "environment"
        operator = "In"
        values   = ["staging", "production"]
      }
    }
    object_selector {
      match_expressions {
        key      = "webhook"
        operator = "Exists"
      }
    }
    rule {
      api_groups   = ["apps"]
      api_versions = ["v1"]
      operations   = ["CREATE", "UPDATE"]
      resources    = ["pods"]
      scope        = "Namespaced"
    }
    rule {
      api_groups   = [""]
      api_versions = ["v1"]
      operations   = ["*"]
      resources    = ["nosuchresources"]
    }
  }
  webhook {
    name                      = "url.%[3]s.terraform.io"
    admission_review_versions = ["v1"]
    failure_policy            = "Ignore"
    side_effects              = "None"
    client_config {
      url = "https://webhook.invalid:8443/full"
    }
    object_selector {
      match_labels = {}
      match_expressions {
        key      = "webhook"
        operator = "DoesNotExist"
        values   = []
      }
    }
  }
}
`, kind, suffix, name, reinvocation)
	}
	return config.String()
}
