// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"regexp"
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
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1api "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const limitRangeResourceName = "kubernetes_limit_range_v1.test"

var (
	limitRangeUIDPath             = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	limitRangeResourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
)

// limitPath is the state path of an attribute of spec.0.limit.<index>.
func limitPath(index int, attribute string) tfjsonpath.Path {
	return tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("limit").AtSliceIndex(index).AtMapKey(attribute)
}

// ── lifecycle tests ───────────────────────────────────────────────────────────

// _basic starts from the required fields only, then sets the SDKv2 test's fields, then
// updates metadata and spec. Its steps and assertions are a superset of SDKv2's
// TestAccKubernetesLimitRange_basic.
func TestAccKubernetesLimitRangeV1_basic(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	requiredConfig := testAccKubernetesLimitRangeV1Config_empty(name)
	basicConfig := testAccKubernetesLimitRangeV1Config_basic(name)
	metaModifiedConfig := testAccKubernetesLimitRangeV1Config_metaModified(name)
	specModifiedConfig := testAccKubernetesLimitRangeV1Config_specModified(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: requiredConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.#", "0"),
				),
			},
			{
				Config: basicConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelFour", "four"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "512M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.cpu", "100m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.memory", "256M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Container"),
				),
			},
			// Import round-trip: the ID is "namespace/name".
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// An import block plans the config against the imported state (not the state
			// from apply) and must be a no-op.
			{
				Config:          basicConfig,
				ResourceName:    limitRangeResourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: metaModifiedConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "512M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.cpu", "100m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.memory", "256M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Container"),
				),
			},
			{
				// default_request leaves the config: Optional+Computed keeps the prior value,
				// as SDKv2 did.
				Config: specModifiedConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "1024M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.cpu", "100m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.memory", "256M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.%", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.cpu", "500m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.cpu", "10m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.memory", "10M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Container"),
				),
			},
			{
				// The API holds the updated values, not only state.
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccKubernetesLimitRangeV1_empty(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_empty(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.#", "0"),
				),
			},
		},
	})
}

func TestAccKubernetesLimitRangeV1_generatedName(t *testing.T) {
	var conf corev1api.LimitRange
	prefix := "tf-acc-test-"
	ns := fmt.Sprintf("%s-%s", prefix, acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_generatedName(prefix, ns)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.generate_name", prefix),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Pod"),
				),
			},
		},
	})
}

func TestAccKubernetesLimitRangeV1_typeChange(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	containerConfig := testAccKubernetesLimitRangeV1Config_typeChange(name)
	podConfig := testAccKubernetesLimitRangeV1Config_typeChangeModified(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	annotationsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations")
	labelsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: containerConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, annotationsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, labelsPath, knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "1024M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Container"),
				),
			},
			{
				Config: podConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, annotationsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, labelsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.memory", "1024M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Pod"),
				),
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccKubernetesLimitRangeV1_multipleLimits(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_multipleLimits(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(limitRangeResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "3"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.memory", "1024M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Pod"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.1.min.%", "1"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.1.min.storage", "24M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.1.type", "PersistentVolumeClaim"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.2.default.%", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.2.default.cpu", "50m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.2.default.memory", "24M"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.2.type", "Container"),
				),
			},
		},
	})
}

// Every attribute in all three limit types, named by name: create, import, update every
// limit (including a configured default_request and max_limit_request_ratio), import again.
func TestAccKubernetesLimitRangeV1_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	updatedConfig := testAccKubernetesLimitRangeV1Config_completeNameUpdated(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("250m"), "memory": knownvalue.StringExact("256Mi"), "ephemeral-storage": knownvalue.StringExact("256Mi"),
					})),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "max_limit_request_ratio"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("4"), "memory": knownvalue.StringExact("2"),
					})),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "max_limit_request_ratio"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("4"), "memory": knownvalue.StringExact("2"),
					})),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(2, "max"), knownvalue.MapExact(map[string]knownvalue.Check{
						"storage": knownvalue.StringExact("50Gi"),
					})),
				},
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("300m"), "memory": knownvalue.StringExact("256Mi"), "ephemeral-storage": knownvalue.StringExact("256Mi"),
					})),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "max_limit_request_ratio"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("3"), "memory": knownvalue.StringExact("2"),
					})),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(2, "max"), knownvalue.MapExact(map[string]knownvalue.Check{
						"storage": knownvalue.StringExact("100Gi"),
					})),
				},
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// The complete shape named by generate_name.
func TestAccKubernetesLimitRangeV1_completeGenerateName(t *testing.T) {
	prefix := "tf-acc-test-"
	ns := fmt.Sprintf("%s-%s", prefix, acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	updatedConfig := testAccKubernetesLimitRangeV1Config_completeGenerateNameUpdated(prefix, ns)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("generate_name"), knownvalue.StringExact(prefix)),
				},
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.MapExact(map[string]knownvalue.Check{
						"cpu": knownvalue.StringExact("300m"), "memory": knownvalue.StringExact("256Mi"), "ephemeral-storage": knownvalue.StringExact("256Mi"),
					})),
				},
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// `labels = {}` and `annotations = {}` stay {} in state through create and update, and the
// plan after each apply is empty.
func TestAccKubernetesLimitRangeV1_emptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	emptyMapsConfig := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsName(name)
	labelledConfig := testAccKubernetesLimitRangeV1MigrationConfig_labels(name)
	emptyMaps := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{})),
		statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.MapExact(map[string]knownvalue.Check{})),
	}
	emptyPlan := resource.ConfigPlanChecks{
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            emptyMapsConfig,
				ConfigPlanChecks:  emptyPlan,
				ConfigStateChecks: emptyMaps,
			},
			{
				Config:           labelledConfig,
				ConfigPlanChecks: emptyPlan,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("TestLabelOne"), knownvalue.StringExact("one")),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
				},
			},
			{
				Config:            emptyMapsConfig,
				ConfigPlanChecks:  emptyPlan,
				ConfigStateChecks: emptyMaps,
			},
		},
	})
}

// Explicit empty map `{}` on spec.limit attributes: ensures fresh apply and subsequent plan
// produce no perpetual diffs.
func TestAccKubernetesLimitRangeV1_emptySpecMaps(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_emptySpecMaps(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.#", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.type", "Container"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "200m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "256Mi"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.1.type", "Pod"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.1.max.cpu", "2"),
				),
			},
			{
				// Subsequent plan must be completely empty (no perpetual diff).
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// An import block plans the config against the imported state. Import has
				// no config to tell `min = {}` from an omitted min, so it stores null, as for
				// labels and annotations: the plan is a one-time state-only update.
				Config:             config,
				ResourceName:       limitRangeResourceName,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithID,
				ExpectNonEmptyPlan: true,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
			},
		},
	})
}

// Identity import: an `import { identity = {...} }` block carries no ID string, so
// ImportState must build the ID from the identity.
func TestAccKubernetesLimitRangeV1_identityImport(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLimitRangeV1Config_basic(name),
				Check:  testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(limitRangeResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact(name),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("LimitRange"),
					}),
				},
			},
			{
				// Import blocks already assert a no-op plan and unchanged identity;
				// plugin-testing only supports ImportStateVerify for CLI imports.
				ResourceName:    limitRangeResourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config: testAccKubernetesLimitRangeV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// ── write-back regressions (live-cluster findings) ───────────────────────────

// The API server canonicalises quantities ("1000m" -> "1", "1024Mi" -> "1Gi"). The
// quantity type's semantic equality keeps the configured spelling in state, so the plan
// after a refresh is empty. SDKv2 planned an update here on every plan.
func TestAccKubernetesLimitRangeV1_nonCanonicalQuantities(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_nonCanonical(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "1000m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.memory", "1024Mi"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.cpu", "1000m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.memory", "1024Mi"),
				),
			},
			{
				// A refreshing plan: Read gets "1" and "1Gi" back and keeps the spelling.
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "1000m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.memory", "1024Mi"),
				),
			},
			{
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// Import has no prior state to keep the spelling from, so it stores the
				// API's canonical form.
				ImportStateVerifyIgnore: []string{
					"spec.0.limit.0.default.%", "spec.0.limit.0.default.cpu", "spec.0.limit.0.default.memory",
					"spec.0.limit.0.max.%", "spec.0.limit.0.max.cpu", "spec.0.limit.0.max.memory",
				},
			},
		},
	})
}

// A null value inside a limit map is rejected at plan time, as null label and annotation
// values are. SDKv2 dropped the entry; the framework would otherwise fail at apply with a
// Value Conversion Error after creating nothing.
func TestAccKubernetesLimitRangeV1_nullSpecMapValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	nullDefaultConfig := testAccKubernetesLimitRangeV1Config_nullDefaultValue(name)
	nullMinConfig := testAccKubernetesLimitRangeV1Config_nullMinValue(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      nullDefaultConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value.*default\["cpu"\].*quantity`),
			},
			{
				Config:      nullMinConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value.*min\["cpu"\].*quantity`),
			},
		},
	})
}

// A quantity that does not parse is rejected at plan time. SDKv2 had no check for it and
// failed at apply.
func TestAccKubernetesLimitRangeV1_invalidQuantity(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_invalidQuantity(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value.*max\["cpu"\]`),
			},
		},
	})
}

// A Container limit with max/min but no default: the API server back-fills default
// from max. default is Optional (not Computed), so the apply must still succeed with
// the planned null. SDKv2 reported the back-filled value as drift on the next plan;
// that behaviour is preserved, hence ExpectNonEmptyPlan.
func TestAccKubernetesLimitRangeV1_serverBackfilledDefault(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLimitRangeV1Config_maxMinOnly(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.max.cpu", "2"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.min.cpu", "100m"),
					resource.TestCheckNoResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.%"),
				),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// `spec {}` (a block with no limit) is a configured block; state keeps it, also after the
// last limit is removed, so length(spec) is 1 and the plan after apply is empty. 3.5.0
// stored spec = [] here and planned `+ spec {}` on every plan; keeping the block is a
// deliberate bug fix.
func TestAccKubernetesLimitRangeV1_emptySpecBlock(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	emptySpecConfig := testAccKubernetesLimitRangeV1Config_emptySpecBlock(name)
	oneLimitConfig := testAccKubernetesLimitRangeV1Config_typeChange(name)
	emptySpecBlock := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("spec"), knownvalue.ListSizeExact(1)),
		statecheck.ExpectKnownValue(limitRangeResourceName,
			tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("limit"), knownvalue.ListSizeExact(0)),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            emptySpecConfig,
				Check:             testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
				ConfigStateChecks: emptySpecBlock,
			},
			{
				Config: emptySpecConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: oneLimitConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName,
						tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("limit"), knownvalue.ListSizeExact(1)),
				},
			},
			{
				// Removing the last limit leaves the empty block in state.
				Config: emptySpecConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: emptySpecBlock,
			},
			{
				Config: emptySpecConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// If the LimitRange is deleted outside Terraform, Read must drop it from state
// (404 -> RemoveResource, setting identity first for Terraform < 1.12 and state
// upgraded from SDKv2) so the plan proposes a create, as SDKv2 did.
func TestAccKubernetesLimitRangeV1_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLimitRangeV1Config_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
					testAccKubernetesLimitRangeV1DeleteOutOfBand(limitRangeResourceName),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccKubernetesLimitRangeV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: resource.TestCheckResourceAttr(limitRangeResourceName, "metadata.0.name", name),
			},
		},
	})
}

// testAccKubernetesLimitRangeV1DeleteOutOfBand deletes the LimitRange through the
// API, simulating a deletion made outside Terraform.
func testAccKubernetesLimitRangeV1DeleteOutOfBand(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		ns, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		return conn.CoreV1().LimitRanges(ns).Delete(context.TODO(), name, metav1.DeleteOptions{})
	}
}

// default_request is Optional+Computed. Changing only default (or only a label) must
// not re-plan default_request as unknown, and must not change its value on the wire:
// SDKv2 re-sent the prior default_request, so the server never back-filled it again.
func TestAccKubernetesLimitRangeV1_defaultRequestStableOnUpdate(t *testing.T) {
	var conf corev1api.LimitRange
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	defaultRequestPath := tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("limit").
		AtSliceIndex(0).AtMapKey("default_request")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLimitRangeV1Config_defaultOnly(name, "one", "500m"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.cpu", "500m"),
				),
			},
			{
				// Label-only change: default_request must stay known in the plan.
				Config: testAccKubernetesLimitRangeV1Config_defaultOnly(name, "two", "500m"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectKnownValue(limitRangeResourceName, defaultRequestPath,
							knownvalue.MapExact(map[string]knownvalue.Check{
								"cpu": knownvalue.StringExact("500m"),
							})),
					},
				},
			},
			{
				// default-only change: default_request keeps its prior value (SDKv2 parity).
				Config: testAccKubernetesLimitRangeV1Config_defaultOnly(name, "two", "750m"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesLimitRangeV1Exists(limitRangeResourceName, &conf),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default.cpu", "750m"),
					resource.TestCheckResourceAttr(limitRangeResourceName, "spec.0.limit.0.default_request.cpu", "500m"),
					func(*terraform.State) error {
						got := conf.Spec.Limits[0].DefaultRequest.Cpu().String()
						if got != "500m" {
							return fmt.Errorf("wire defaultRequest.cpu = %q, want %q", got, "500m")
						}
						return nil
					},
				),
			},
		},
	})
}

// Two spec blocks are rejected at plan time (SDKv2 MaxItems: 1).
func TestAccKubernetesLimitRangeV1_invalidBlocks(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_twoSpecBlocks(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)spec.*at most 1`),
			},
		},
	})
}

// A CLI import ID needs a non-empty namespace and name around one "/". kubernetes.IdParts
// alone lets "default/" and "/name" through.
func TestAccKubernetesLimitRangeV1_importInvalidID(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	config := testAccKubernetesLimitRangeV1Config_empty(name)
	invalidID := regexp.MustCompile(`Invalid resource ID`)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				ResourceName:  limitRangeResourceName,
				ImportState:   true,
				ImportStateId: name + "/",
				ExpectError:   invalidID,
			},
			{
				ResourceName:  limitRangeResourceName,
				ImportState:   true,
				ImportStateId: "/" + name,
				ExpectError:   invalidID,
			},
			{
				ResourceName:  limitRangeResourceName,
				ImportState:   true,
				ImportStateId: name,
				ExpectError:   invalidID,
			},
		},
	})
}

// An import block with an identity of the wrong kind or api_version, or with an empty name,
// is rejected before anything is read.
func TestAccKubernetesLimitRangeV1_identityImportErrors(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	wrongKindConfig := testAccKubernetesLimitRangeV1Config_importIdentity(name, "v1", "Pod", name)
	wrongAPIVersionConfig := testAccKubernetesLimitRangeV1Config_importIdentity(name, "v2", "LimitRange", name)
	emptyNameConfig := testAccKubernetesLimitRangeV1Config_importIdentity(name, "v1", "LimitRange", "")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config:      wrongKindConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)invalid identity import.*got kind "Pod"`),
			},
			{
				Config:      wrongAPIVersionConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)invalid identity import.*api_version "v2"`),
			},
			{
				Config:      emptyNameConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)invalid identity import.*must not be empty`),
			},
		},
	})
}

// Errors at apply use 3.5.0's wording: a Pod limit with default_request on create, and a
// spec the API server rejects (default above max).
func TestAccKubernetesLimitRangeV1_applyErrors(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	podDefaultRequestConfig := testAccKubernetesLimitRangeV1Config_podDefaultRequest(name)
	defaultAboveMaxConfig := testAccKubernetesLimitRangeV1Config_defaultAboveMax(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      podDefaultRequestConfig,
				ExpectError: regexp.MustCompile(`limit\.0\.default_request cannot be set for Pod limit`),
			},
			{
				Config:      defaultAboveMaxConfig,
				ExpectError: regexp.MustCompile(`Failed to create limit range`),
			},
		},
	})
}

// Appending, removing and reordering limits updates the object in place, and
// default_request stays with its own limit: after the Pod limit moves to the front, it
// does not inherit the Container limit's request from that position.
func TestAccKubernetesLimitRangeV1_limitListChanges(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	initialConfig := testAccKubernetesLimitRangeV1Config_limitListInitial(name)
	appendedConfig := testAccKubernetesLimitRangeV1Config_limitListAppended(name)
	removedConfig := testAccKubernetesLimitRangeV1Config_limitListRemoved(name)
	reorderedConfig := testAccKubernetesLimitRangeV1Config_limitListReordered(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
	}
	containerRequest := knownvalue.MapExact(map[string]knownvalue.Check{"cpu": knownvalue.StringExact("100m")})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: initialConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "type"), knownvalue.StringExact("Container")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), containerRequest),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "type"), knownvalue.StringExact("PersistentVolumeClaim")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "default_request"), knownvalue.Null()),
				},
			},
			{
				Config:           appendedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: expectUpdate},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(2, "type"), knownvalue.StringExact("Pod")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(2, "default_request"), knownvalue.Null()),
				},
			},
			{
				Config:           removedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: expectUpdate},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "type"), knownvalue.StringExact("Pod")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "min"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "default_request"), knownvalue.Null()),
				},
			},
			{
				Config:           reorderedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: expectUpdate},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "type"), knownvalue.StringExact("Pod")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "type"), knownvalue.StringExact("Container")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "default_request"), containerRequest),
				},
			},
			{
				// The API holds the same limits, in the same order, as state.
				ResourceName:      limitRangeResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// Swapping a Container limit whose default_request the API server filled in with a Pod
// limit: the request stays on the Container limit, and the Pod limit gets none. Before,
// the request was carried by list position onto the Pod limit until the next refresh.
func TestAccKubernetesLimitRangeV1_limitSwapServerFilledDefaultRequest(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))
	containerFirstConfig := testAccKubernetesLimitRangeV1Config_containerThenPod(name)
	podFirstConfig := testAccKubernetesLimitRangeV1Config_podThenContainer(name)
	serverFilledRequest := knownvalue.MapExact(map[string]knownvalue.Check{
		"cpu":    knownvalue.StringExact("300m"),
		"memory": knownvalue.StringExact("256Mi"),
	})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: containerFirstConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), serverFilledRequest),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "default_request"), knownvalue.Null()),
				},
			},
			{
				Config: podFirstConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "type"), knownvalue.StringExact("Pod")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(0, "default_request"), knownvalue.Null()),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "type"), knownvalue.StringExact("Container")),
					statecheck.ExpectKnownValue(limitRangeResourceName, limitPath(1, "default_request"), serverFilledRequest),
				},
			},
			{
				// State already matches the API, so a refreshing plan is empty.
				Config: podFirstConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccKubernetesLimitRangeV1_ignoreMetadata verifies that provider-level ignore_annotations and
// ignore_labels:
//   - an annotation and a label added outside Terraform, whose keys match the patterns, do not show as drift; and
//   - an annotation and a label configured in Terraform stay managed even though their keys match the same patterns.
func TestAccKubernetesLimitRangeV1_ignoreMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandString(10))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesLimitRangeV1Config_ignoreMetadata(name),
			},
			{
				PreConfig: func() { testAccLimitRangeV1InjectExternalMetadata(t, name, name) },
				Config:    testAccKubernetesLimitRangeV1Config_ignoreMetadata(name),
				PlanOnly:  true,
			},
		},
	})
}

func testAccLimitRangeV1InjectExternalMetadata(t *testing.T, namespace, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obj, err := conn.CoreV1().LimitRanges(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get LimitRange %q/%q: %v", namespace, name, err)
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	if obj.Labels == nil {
		obj.Labels = map[string]string{}
	}
	obj.Annotations["external.io/injected"] = "outside-terraform"
	obj.Labels["external.io/injected"] = "outside-terraform"
	if _, err := conn.CoreV1().LimitRanges(namespace).Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update LimitRange %q/%q: %v", namespace, name, err)
	}
}

// ── CheckDestroy + Exists helpers ────────────────────────────────────────────

func testAccCheckKubernetesLimitRangeV1Destroy(s *terraform.State) error {
	conn, err := mainClientset()
	if err != nil {
		return err
	}
	ctx := context.TODO()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_limit_range_v1" {
			continue
		}
		ns, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		resp, err := conn.CoreV1().LimitRanges(ns).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			if resp.Namespace == ns && resp.Name == name {
				return fmt.Errorf("LimitRange still exists: %s", rs.Primary.ID)
			}
		}
	}
	return nil
}

func testAccCheckKubernetesLimitRangeV1Exists(n string, obj *corev1api.LimitRange) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		ns, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		out, err := conn.CoreV1().LimitRanges(ns).Get(context.TODO(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*obj = *out
		return nil
	}
}

// ── HCL configs ──────────────────────────────────────────────────────────────

func testAccKubernetesLimitRangeV1Config_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = "200m"
        memory = "512M"
      }

      default_request = {
        cpu    = "100m"
        memory = "256M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_metaModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = "200m"
        memory = "512M"
      }

      default_request = {
        cpu    = "100m"
        memory = "256M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_specModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = "200m"
        memory = "1024M"
      }

      max = {
        cpu = "500m"
      }

      min = {
        cpu    = "10m"
        memory = "10M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_generatedName(prefix, ns string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    generate_name = %[2]q
    namespace     = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"
    }
  }
}
`, ns, prefix)
}

func testAccKubernetesLimitRangeV1Config_emptySpecMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type                    = "Container"
      default                 = { cpu = "200m", memory = "256Mi" }
      min                     = {}
      max_limit_request_ratio = {}
    }

    limit {
      type = "Pod"
      max  = { cpu = "2" }
      min  = {}
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_typeChange(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = "200m"
        memory = "1024M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_typeChangeModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"

      min = {
        cpu    = "200m"
        memory = "1024M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_multipleLimits(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"

      max = {
        cpu    = "200m"
        memory = "1024M"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "24M"
      }
    }

    limit {
      type = "Container"

      default = {
        cpu    = "50m"
        memory = "24M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_nonCanonical(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type    = "Container"
      default = { cpu = "1000m", memory = "1024Mi" }
      max     = { cpu = "1000m", memory = "1024Mi" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_maxMinOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"
      max  = { cpu = "2" }
      min  = { cpu = "100m" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_emptySpecBlock(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {}
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_defaultOnly(name, label, cpu string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
    labels    = { app = %[2]q }
  }

  spec {
    limit {
      type    = "Container"
      default = { cpu = %[3]q }
    }
  }
}
`, name, label, cpu)
}

func testAccKubernetesLimitRangeV1Config_ignoreMetadata(name string) string {
	return fmt.Sprintf(`
provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
    annotations = {
      "external.io/managed" = "true"
    }
    labels = {
      "external.io/managed" = "true"
    }
  }

  spec {
    limit {
      type = "Container"
      default = {
        cpu = "200m"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_nullDefaultValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = null
        memory = "256Mi"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_nullMinValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      min = {
        cpu    = null
        memory = "64Mi"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_invalidQuantity(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      max = {
        cpu = "lots"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_limitListInitial(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type            = "Container"
      default         = { cpu = "200m" }
      default_request = { cpu = "100m" }
    }

    limit {
      type = "PersistentVolumeClaim"
      min  = { storage = "1Gi" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_limitListAppended(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type            = "Container"
      default         = { cpu = "200m" }
      default_request = { cpu = "100m" }
    }

    limit {
      type = "PersistentVolumeClaim"
      min  = { storage = "1Gi" }
    }

    limit {
      type = "Pod"
      max  = { cpu = "2" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_limitListRemoved(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type            = "Container"
      default         = { cpu = "200m" }
      default_request = { cpu = "100m" }
    }

    limit {
      type = "Pod"
      max  = { cpu = "2" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_limitListReordered(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"
      max  = { cpu = "2" }
    }

    limit {
      type            = "Container"
      default         = { cpu = "200m" }
      default_request = { cpu = "100m" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_containerThenPod(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type    = "Container"
      default = { cpu = "300m", memory = "256Mi" }
    }

    limit {
      type = "Pod"
      max  = { cpu = "1", memory = "1Gi" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_podThenContainer(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"
      max  = { cpu = "1", memory = "1Gi" }
    }

    limit {
      type    = "Container"
      default = { cpu = "300m", memory = "256Mi" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_podDefaultRequest(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type            = "Pod"
      default_request = { cpu = "100m" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_defaultAboveMax(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type    = "Container"
      default = { cpu = "500m" }
      max     = { cpu = "200m" }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_twoSpecBlocks(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"
    }
  }

  spec {
    limit {
      type = "Container"
    }
  }
}
`, name)
}

// testAccKubernetesLimitRangeV1Config_importIdentity imports by identity into a limit range
// in a namespace that does not need to exist: ImportState rejects the identity first.
func testAccKubernetesLimitRangeV1Config_importIdentity(namespace, apiVersion, kind, name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_limit_range_v1.test
  identity = {
    api_version = %[2]q
    kind        = %[3]q
    name        = %[4]q
    namespace   = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = "imported"
    namespace = %[1]q
  }
}
`, namespace, apiVersion, kind, name)
}

// testAccKubernetesLimitRangeV1Config_completeNameUpdated changes every limit of the complete
// config: default and default_request on the Container limit, the ratio, the PVC max, and a
// label.
func testAccKubernetesLimitRangeV1Config_completeNameUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      default_request = {
        cpu               = "300m"
        memory            = "256Mi"
        ephemeral-storage = "256Mi"
      }

      default = {
        cpu               = "600m"
        memory            = "512Mi"
        ephemeral-storage = "512Mi"
      }

      max = {
        cpu               = "2"
        memory            = "4Gi"
        ephemeral-storage = "2Gi"
      }

      max_limit_request_ratio = {
        cpu    = "3"
        memory = "2"
      }
    }

    limit {
      type = "Pod"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      max = {
        cpu               = "4"
        memory            = "8Gi"
        ephemeral-storage = "4Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "1Gi"
      }

      max = {
        storage = "100Gi"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1Config_completeGenerateNameUpdated(prefix, ns string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    generate_name = %[2]q

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      default_request = {
        cpu               = "300m"
        memory            = "256Mi"
        ephemeral-storage = "256Mi"
      }

      default = {
        cpu               = "600m"
        memory            = "512Mi"
        ephemeral-storage = "512Mi"
      }

      max = {
        cpu               = "2"
        memory            = "4Gi"
        ephemeral-storage = "2Gi"
      }

      max_limit_request_ratio = {
        cpu    = "3"
        memory = "2"
      }
    }

    limit {
      type = "Pod"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      max = {
        cpu               = "4"
        memory            = "8Gi"
        ephemeral-storage = "4Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "1Gi"
      }

      max = {
        storage = "100Gi"
      }
    }
  }
}
`, ns, prefix)
}
