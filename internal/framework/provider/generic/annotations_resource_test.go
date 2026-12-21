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

func TestAccKubernetesAnnotations_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_annotations.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test3", "three"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "ConfigMap"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

func TestAccKubernetesAnnotations_template_cronjob(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_annotations.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createCronJob(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCronJobAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_template_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test3", "three"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test4", "four"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

func TestAccKubernetesAnnotations_template_deployment(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_annotations.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createDeployment(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_template_deployment_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_deployment_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_deployment_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test1", "one"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test2", "two"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test3", "three"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test4", "four"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
			{
				Config: testAccKubernetesAnnotations_template_deployment_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

func TestAccKubernetesAnnotations_template_only(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_annotations.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createDeployment(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_template_only(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "template_annotations.test", "test"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

func TestAccKubernetesAnnotations_resource_only(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	resourceName := "kubernetes_annotations.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createDeployment(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_resource_only(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "annotations.test", "test"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

// Added in the framework migration.

// TestAccKubernetesAnnotations_complete goes from the required arguments to every argument,
// then changes each updatable argument in its own step so every Update path runs. The
// resource has no importer (SDKv2 had none), so there is no ImportStateVerify step; the
// live-object checks show the API holds the values instead.
func TestAccKubernetesAnnotations_complete(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createDeployment(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		// After the field_manager step the first manager still co-owns the keys it applied,
		// so destroying under the second manager leaves them (unchanged from SDKv2).
		CheckDestroy: testAccCheckDeploymentAnnotationsDestroy(name, namespace, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotationsConfig_required(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("id"), knownvalue.StringExact(fmt.Sprintf("apiVersion=apps/v1,kind=Deployment,name=%s", name))),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.Null()),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
					})),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("template_annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("force"), knownvalue.Null()),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("Terraform")),
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_complete(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("template_annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test3": knownvalue.StringExact("three"),
					})),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("force"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckDeploymentTemplateAnnotation(name, namespace, "test3", "three"),
				),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_completeAnnotationsUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("uno"),
						"test5": knownvalue.StringExact("five"),
					})),
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_completeTemplateUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("template_annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test4": knownvalue.StringExact("four"),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckDeploymentTemplateAnnotation(name, namespace, "test4", "four"),
				),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_completeForceUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("force"), knownvalue.Bool(false)),
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_completeFieldManagerUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest-updated")),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("uno"),
						"test5": knownvalue.StringExact("five"),
					})),
				},
			},
		},
	})
}

// TestAccKubernetesAnnotations_namespace covers a namespaced object outside "default": the
// namespace is part of the id, and Read and Update must both target it.
func TestAccKubernetesAnnotations_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	checkConfigMap := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createNamespace(t, namespace)
			createConfigMap(t, name, namespace, nil)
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
				Config: testAccKubernetesAnnotationsConfig_namespace(name, namespace, "one"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("id"), knownvalue.StringExact(fmt.Sprintf("apiVersion=v1,kind=ConfigMap,name=%s,namespace=%s", name, namespace))),
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact(namespace)),
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_namespace(name, namespace, "uno"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "test1", "uno"),
			},
		},
	})
}

// TestAccKubernetesAnnotations_emptyNamespace covers `namespace = ""`, which SDKv2 kept as ""
// and planned as empty. Read must not normalise a configured "" to null, or every plan
// replaces the resource. Moving between "" and unset targets the same object, so it is an
// in-place update, not a replacement.
func TestAccKubernetesAnnotations_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	namespacePath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotationsConfig_namespace(name, "", "one"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("id"), knownvalue.StringExact(fmt.Sprintf("apiVersion=v1,kind=ConfigMap,name=%s", name))),
					statecheck.ExpectKnownValue(annotationsAddress, namespacePath, knownvalue.StringExact("")),
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_namespace(name, "", "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_noNamespace(name, "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, namespacePath, knownvalue.Null()),
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_namespace(name, "", "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, namespacePath, knownvalue.StringExact("")),
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "test1", "one"),
			},
		},
	})
}

// TestAccKubernetesAnnotations_disappears covers the annotated object being deleted outside
// Terraform. SDKv2 Read warns and keeps state rather than removing it, so the plan stays
// empty instead of planning a create, and destroy still succeeds. A changed config then
// reaches Update, which reports that the object does not exist.
func TestAccKubernetesAnnotations_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, nil, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_basic(name),
			},
			{
				PreConfig: func() {
					deleteConfigMapOutOfBand(t, name, namespace)
				},
				Config: testAccKubernetesAnnotations_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
			},
			{
				Config:      testAccKubernetesAnnotations_modified(name),
				ExpectError: regexp.MustCompile(`The\s+resource\s+"` + name + `"\s+does\s+not\s+exist`),
			},
		},
	})
}

// TestAccKubernetesAnnotations_unmanagedAnnotation covers the field-manager filter in Read
// and the scope of Update and Delete. An annotation another client owns must stay out of
// state, and must survive both an update and a destroy. Only the live object shows it.
func TestAccKubernetesAnnotations_unmanagedAnnotation(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	unmanaged := map[string]string{"example.kubernetes.io/owner": "someone-else"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, unmanaged)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3"}, unmanaged),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotations_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "example.kubernetes.io/owner", "someone-else"),
			},
			{
				Config: testAccKubernetesAnnotations_modified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test3": knownvalue.StringExact("three"),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapAnnotation(name, namespace, "example.kubernetes.io/owner", "someone-else"),
					testAccCheckConfigMapAnnotationAbsent(name, namespace, "test2"),
				),
			},
		},
	})
}

// TestAccKubernetesAnnotations_conflict covers server-side apply ownership: taking a key
// another client owns fails until force is set.
func TestAccKubernetesAnnotations_conflict(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, map[string]string{"test1": "theirs"})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1"}, nil),
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesAnnotationsConfig_force(name, false),
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_force(name, true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("ours"),
					})),
				},
				Check: testAccCheckConfigMapAnnotation(name, namespace, "test1", "ours"),
			},
		},
	})
}

// TestAccKubernetesAnnotations_ignoreAnnotations shows the provider-level ignore_annotations
// setting does not apply to this resource, as in SDKv2: Read filters by field manager only.
func TestAccKubernetesAnnotations_ignoreAnnotations(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotationsConfig_ignoreAnnotations(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"test1": knownvalue.StringExact("one"),
						"test2": knownvalue.StringExact("two"),
					})),
				},
			},
			{
				Config: testAccKubernetesAnnotationsConfig_ignoreAnnotations(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// Plan-time validation. The null-value check is new: SDKv2 silently dropped the entry.

// As in SDKv2, a null element is accepted and never applied. The framework keeps it in state
// as null so config and state agree and the next plan is empty. Changing it to a value
// applies it; changing it back to null releases it, which removes it from the object.
func TestAccKubernetesAnnotations_nullAnnotationValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"keep", "test1"}, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotationsConfig_nullValue(name, "null"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"keep":  knownvalue.StringExact("1"),
						"test1": knownvalue.Null(),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapAnnotation(name, namespace, "keep", "1"),
					testAccCheckConfigMapAnnotationAbsent(name, namespace, "test1"),
				),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_nullValue(name, `"one"`),
				Check:  testAccCheckConfigMapAnnotation(name, namespace, "test1", "one"),
			},
			{
				Config: testAccKubernetesAnnotationsConfig_nullValue(name, "null"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapAnnotation(name, namespace, "keep", "1"),
					testAccCheckConfigMapAnnotationAbsent(name, namespace, "test1"),
				),
			},
		},
	})
}

func TestAccKubernetesAnnotations_nullTemplateAnnotationValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createDeployment(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"keep", "test1"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesAnnotationsConfig_nullTemplateValue(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("template_annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"keep":  knownvalue.StringExact("1"),
						"test1": knownvalue.Null(),
					})),
				},
				Check: testAccCheckDeploymentTemplateAnnotation(name, namespace, "keep", "1"),
			},
		},
	})
}

func TestAccKubernetesAnnotations_atLeastOneOf(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesAnnotationsConfig_noAnnotations(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)At\s+least\s+one\s+of\s+these\s+attributes\s+must\s+be\s+configured.*\[annotations,template_annotations\]`),
			},
		},
	})
}

func TestAccKubernetesAnnotations_fieldManagerWhitespace(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesAnnotationsConfig_fieldManager("  "),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)field_manager.*must\s+not\s+be\s+empty\s+or\s+whitespace`),
			},
		},
	})
}

// HCL ported from the SDKv2 suite.

func testAccKubernetesAnnotations_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations   = {}
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test2" = "two"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test3" = "three"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "batch/v1"
  kind        = "CronJob"
  metadata {
    name = %q
  }
  annotations          = {}
  template_annotations = {}
  field_manager        = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "batch/v1"
  kind        = "CronJob"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
  }
  template_annotations = {
    "test2" = "two"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "batch/v1"
  kind        = "CronJob"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test2" = "two"
  }
  template_annotations = {
    "test3" = "three"
    "test4" = "four"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_only(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  template_annotations = {
    "test" = "test"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_resource_only(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test" = "test"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_deployment_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations          = {}
  template_annotations = {}
  field_manager        = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_deployment_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
  }
  template_annotations = {
    "test2" = "two"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotations_template_deployment_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test2" = "two"
  }
  template_annotations = {
    "test3" = "three"
    "test4" = "four"
  }
  field_manager = "tftest"
}
`, name)
}

// HCL added in the framework migration.

func testAccKubernetesAnnotationsConfig_required(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
  }
}
`, name)
}

func testAccKubernetesAnnotationsConfig_complete(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test2" = "two"
  }
  template_annotations = {
    "test3" = "three"
  }
  force         = true
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotationsConfig_completeAnnotationsUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "uno"
    "test5" = "five"
  }
  template_annotations = {
    "test3" = "three"
  }
  force         = true
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotationsConfig_completeTemplateUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "uno"
    "test5" = "five"
  }
  template_annotations = {
    "test4" = "four"
  }
  force         = true
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotationsConfig_completeForceUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "uno"
    "test5" = "five"
  }
  template_annotations = {
    "test4" = "four"
  }
  force         = false
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesAnnotationsConfig_completeFieldManagerUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "uno"
    "test5" = "five"
  }
  template_annotations = {
    "test4" = "four"
  }
  force         = false
  field_manager = "tftest-updated"
}
`, name)
}

func testAccKubernetesAnnotationsConfig_namespace(name, namespace, value string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name      = %q
    namespace = %q
  }
  annotations = {
    "test1" = %q
    "test2" = "two"
  }
}
`, name, namespace, value)
}

func testAccKubernetesAnnotationsConfig_noNamespace(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = %q
    "test2" = "two"
  }
}
`, name, value)
}

func testAccKubernetesAnnotationsConfig_force(name string, force bool) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "ours"
  }
  force = %t
}
`, name, force)
}

func testAccKubernetesAnnotationsConfig_ignoreAnnotations(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["test"]
}

resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "test1" = "one"
    "test2" = "two"
  }
}
`, name)
}

func testAccKubernetesAnnotationsConfig_nullValue(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = %q
  }
  annotations = {
    "keep"  = "1"
    "test1" = %s
  }
}
`, name, value)
}

func testAccKubernetesAnnotationsConfig_nullTemplateValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  template_annotations = {
    "keep"  = "1"
    "test1" = null
  }
}
`, name)
}

func testAccKubernetesAnnotationsConfig_noAnnotations() string {
	return `resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = "does-not-matter"
  }
}
`
}

func testAccKubernetesAnnotationsConfig_fieldManager(fieldManager string) string {
	return fmt.Sprintf(`resource "kubernetes_annotations" "test" {
  api_version = "v1"
  kind        = "ConfigMap"
  metadata {
    name = "does-not-matter"
  }
  annotations = {
    "test1" = "one"
  }
  field_manager = %q
}
`, fieldManager)
}
