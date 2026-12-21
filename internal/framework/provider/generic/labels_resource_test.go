// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Ported from the SDKv2 suite: steps and assertions unchanged.

func TestAccKubernetesLabels_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_labels.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2", "test3"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabels_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "labels.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesLabels_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "labels.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "labels.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesLabels_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "labels.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "labels.test3", "three"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesLabels_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "labels.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

// Added in the framework migration.

// TestAccKubernetesLabels_complete goes from the required arguments to every argument, then
// changes each updatable argument in its own step so every Update path runs. The resource has
// no importer (SDKv2 had none), so there is no ImportStateVerify step; the live-object checks
// show the API holds the values instead.
func TestAccKubernetesLabels_complete(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		// After the field_manager step the first manager still co-owns the keys it applied,
		// so destroying under the second manager leaves them (unchanged from SDKv2).
		CheckDestroy: testAccCheckConfigMapLabelsDestroy(name, namespace, nil, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabelsConfig_required(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("id"), knownvalue.StringExact(fmt.Sprintf("apiVersion=v1,kind=ConfigMap,name=%s", name))),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.Null()),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
					})),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("force"), knownvalue.Null()),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("Terraform")),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesLabelsConfig_complete(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("force"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest")),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test2", "two"),
			},
			{
				Config: testAccKubernetesLabelsConfig_completeLabelsUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("uno"),
						"test5": knownvalue.StringExact("five"),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapLabel(name, namespace, "test1", "uno"),
					testAccCheckConfigMapLabel(name, namespace, "test5", "five"),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test2"),
				),
			},
			{
				Config: testAccKubernetesLabelsConfig_completeForceUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("force"), knownvalue.Bool(false)),
				},
			},
			{
				Config: testAccKubernetesLabelsConfig_completeFieldManagerUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest-updated")),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("uno"),
						"test5": knownvalue.StringExact("five"),
					})),
				},
				Check: testAccCheckConfigMapFieldManagerOwnsLabel(name, namespace, "tftest-updated", "test1"),
			},
		},
	})
}

// TestAccKubernetesLabels_namespace covers a namespaced object outside "default": the
// namespace is part of the id, and Read and Update must both target it.
func TestAccKubernetesLabels_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	checkConfigMap := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createNamespace(t, namespace)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if err := checkConfigMap(s); err != nil {
				return err
			}
			conn, err := testAccClientset()
			if err != nil {
				return err
			}
			return conn.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{})
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabelsConfig_namespace(name, namespace, "one"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("id"), knownvalue.StringExact(fmt.Sprintf("apiVersion=v1,kind=ConfigMap,name=%s,namespace=%s", name, namespace))),
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact(namespace)),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesLabelsConfig_namespace(name, namespace, "uno"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "uno"),
			},
		},
	})
}

// TestAccKubernetesLabels_emptyNamespace covers an explicit `namespace = ""`, which SDKv2
// accepted as the default namespace without a diff. Read must keep the configured "" rather
// than normalising it to null, or every plan replaces the resource.
func TestAccKubernetesLabels_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabelsConfig_namespace(name, "", "one"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("")),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesLabelsConfig_namespace(name, "", "uno"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "uno"),
			},
		},
	})
}

// TestAccKubernetesLabels_disappears covers the labelled object being deleted outside
// Terraform. SDKv2 Read warns and keeps state rather than removing it, so the plan stays
// empty instead of planning a create, and destroy still succeeds. A changed config then
// reaches Update, which reports that the object does not exist.
func TestAccKubernetesLabels_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, nil, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabels_basic(name),
			},
			{
				PreConfig: func() {
					deleteConfigMapOutOfBand(t, name, namespace)
				},
				Config: testAccKubernetesLabels_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
			},
			{
				Config:      testAccKubernetesLabels_modified(name),
				ExpectError: regexp.MustCompile(`The\s+resource\s+"` + name + `"\s+does\s+not\s+exist`),
			},
		},
	})
}

// TestAccKubernetesLabels_unmanagedLabel covers the field-manager filter in Read and the
// scope of Update and Delete. A label another client owns must stay out of state, and must
// survive both an update and a destroy. Only the live object shows it.
func TestAccKubernetesLabels_unmanagedLabel(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	unmanaged := map[string]string{"example.kubernetes.io/owner": "someone-else"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, unmanaged)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2", "test3"}, unmanaged),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabels_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "example.kubernetes.io/owner", "someone-else"),
			},
			{
				Config: testAccKubernetesLabels_modified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test3": knownvalue.StringExact("three"),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapLabel(name, namespace, "example.kubernetes.io/owner", "someone-else"),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test2"),
				),
			},
		},
	})
}

// TestAccKubernetesLabels_conflict covers server-side apply ownership: taking a key another
// client owns fails until force is set.
func TestAccKubernetesLabels_conflict(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, map[string]string{"test1": "theirs"})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil),
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesLabelsConfig_force(name, false),
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config: testAccKubernetesLabelsConfig_force(name, true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("ours"),
					})),
				},
				Check: testAccCheckConfigMapLabel(name, namespace, "test1", "ours"),
			},
		},
	})
}

// TestAccKubernetesLabels_ignoreLabels shows the provider-level ignore_labels setting does not
// apply to this resource, as in SDKv2: Read filters by field manager only.
func TestAccKubernetesLabels_ignoreLabels(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabelsConfig_ignoreLabels(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
			},
			{
				Config: testAccKubernetesLabelsConfig_ignoreLabels(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// As in SDKv2, a null element is accepted and never applied. The framework keeps it in state
// as null so config and state agree and the next plan is empty. Changing it to a value
// applies it; changing it back to null releases it, which removes it from the object.
func TestAccKubernetesLabels_nullLabelValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"keep", "test1"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLabelsConfig_nullValue(name, "null"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"keep":  knownvalue.StringExact("1"),
						"test1": knownvalue.Null(),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapLabel(name, namespace, "keep", "1"),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test1"),
				),
			},
			{
				Config: testAccKubernetesLabelsConfig_nullValue(name, `"one"`),
				Check:  testAccCheckConfigMapLabel(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesLabelsConfig_nullValue(name, "null"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapLabel(name, namespace, "keep", "1"),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test1"),
				),
			},
		},
	})
}

// Plan-time validation.

func TestAccKubernetesLabels_missingMetadata(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesLabelsConfig_missingMetadata(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)metadata.*must\s+have\s+a\s+configuration\s+value`),
			},
		},
	})
}

func TestAccKubernetesLabels_fieldManagerWhitespace(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesLabelsConfig_fieldManager("  "),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)field_manager.*must\s+not\s+be\s+empty\s+or\s+whitespace`),
			},
		},
	})
}

// HCL ported from the SDKv2 suite.

func testAccKubernetesLabels_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels        = {}
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesLabels_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "one"
    "test2" = "two"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesLabels_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "one"
    "test3" = "three"
  }
  field_manager = "tftest"
}
`, name)
}

// HCL added in the framework migration.

func testAccKubernetesLabelsConfig_required(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "one"
  }
}
`, name)
}

func testAccKubernetesLabelsConfig_complete(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "one"
    "test2" = "two"
  }
  force         = true
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesLabelsConfig_completeLabelsUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "uno"
    "test5" = "five"
  }
  force         = true
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesLabelsConfig_completeForceUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "uno"
    "test5" = "five"
  }
  force         = false
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesLabelsConfig_completeFieldManagerUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "uno"
    "test5" = "five"
  }
  force         = false
  field_manager = "tftest-updated"
}
`, name)
}

func testAccKubernetesLabelsConfig_namespace(name, namespace, value string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name      = %q
    namespace = %q
  }
  labels = {
    "test1" = %q
  }
}
`, name, namespace, value)
}

func testAccKubernetesLabelsConfig_force(name string, force bool) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "ours"
  }
  force = %t
}
`, name, force)
}

func testAccKubernetesLabelsConfig_ignoreLabels(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_labels = ["test"]
}

resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "test1" = "one"
    "test2" = "two"
  }
}
`, name)
}

func testAccKubernetesLabelsConfig_nullValue(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  labels = {
    "keep"  = "1"
    "test1" = %s
  }
}
`, name, value)
}

func testAccKubernetesLabelsConfig_missingMetadata() string {
	return `resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  labels = {
    "test1" = "one"
  }
}
`
}

func testAccKubernetesLabelsConfig_fieldManager(fieldManager string) string {
	return fmt.Sprintf(`resource "kubernetes_labels" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = "does-not-matter"
  }
  labels = {
    "test1" = "one"
  }
  field_manager = %q
}
`, fieldManager)
}
