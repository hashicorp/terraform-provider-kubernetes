// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	k8sv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

// kubernetes_secret_v1_data does not own a Secret: it server-side applies the configured data
// keys into an existing Secret under its field manager, reads back only the keys that manager
// owns or that are configured, and on destroy applies an empty data map, which releases its keys
// and leaves the Secret in place. Most of what these tests check is therefore on the live Secret
// (which keys exist, with which values, owned by which manager), not only in state.

const secretV1DataResourceName = "kubernetes_secret_v1_data.test"

var (
	secretV1DataIDPath        = tfjsonpath.New("id")
	secretV1DataPath          = tfjsonpath.New("data")
	secretV1DataPasswordPath  = tfjsonpath.New("data").AtMapKey("password")
	secretV1DataForcePath     = tfjsonpath.New("force")
	secretV1DataNamePath      = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	secretV1DataNamespacePath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace")
)

// The Secret exists with no data and the configuration manages none.
func TestAccKubernetesSecretV1Data_empty(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_empty(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tftest", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tftest"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
				),
			},
		},
	})
}

// The Secret already holds the configured keys, written under the same field manager name.
func TestAccKubernetesSecretV1Data_basic_data(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_basic(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tftest", map[string]string{
				"key1": "value1",
				"key2": "value2",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// Destroy releases the keys from the tftest apply; the create-time (Update) entry of the
		// same manager name still owns them, so they stay.
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{
			"key1": "value1",
			"key2": "value2",
		}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key1", "value1"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key2", "value2"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

// As _basic_data, with other keys and values.
func TestAccKubernetesSecretV1Data_modified(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_modified(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tftest", map[string]string{
				"key1": "one",
				"key3": "three",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{
			"key1": "one",
			"key3": "three",
		}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key1", "one"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key3", "three"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tftest"),
				),
			},
		},
	})
}

// The Secret does not exist: create fails and stores nothing, so the next plan is a create again.
func TestAccKubernetesSecretV1Data_validation(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_empty(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataAbsent("default", name),
		Steps: []resource.TestStep{
			{
				// Testing a non-existing secret
				Config:      config,
				ExpectError: regexp.MustCompile("The Secret .* does not exist"),
			},
			{
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// _basic goes from the required arguments only, to every argument, then changes data and force,
// then the field manager. metadata.namespace stays "default" throughout (changing it forces replacement). Every
// update plan keeps id known and changes the same Secret in place (never deleted and recreated).
func TestAccKubernetesSecretV1Data_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configRequired := testAccKubernetesSecretV1DataConfig_required(name)
	configAll := testAccKubernetesSecretV1DataConfig_all(name, namespace)
	configAllUpdated := testAccKubernetesSecretV1DataConfig_allUpdated(name)
	configFieldManagerChanged := testAccKubernetesSecretV1DataConfig_allFieldManagerChanged(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// Destroy releases only what tf-acc-secret-data-2 owns. The keys stay: tf-acc-secret-data
		// still owns them all (same values), and Terraform still owns username from step 1.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{
				"username":     "admin",
				"password":     "n3w-s3cr3t",
				"config.json":  `{"debug":false}`,
				"tls.crt":      "line1\nline2\n",
				"blank":        "",
				"encoded_text": "YWI=",
			}),
			testAccCheckSecretV1DataSameObject(namespace, name),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "tf-acc-secret-data-2"),
			testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-secret-data", metav1.ManagedFieldsOperationApply, "password"),
			testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
		),
		Steps: []resource.TestStep{
			{
				Config: configRequired,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", id),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
					// force unset is stored as null, not false.
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
				},
			},
			{
				Config: configAll,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataSameObject(namespace, name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", id),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tf-acc-secret-data"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"username":     "admin",
						"password":     "s3cr3t",
						"config.json":  `{"debug":true}`,
						"tls.crt":      "line1\nline2\n",
						"blank":        "",
						"encoded_text": "YWI=",
					}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-secret-data", metav1.ManagedFieldsOperationApply, "password"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-secret-data", metav1.ManagedFieldsOperationApply, "username"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username":     knownvalue.StringExact("admin"),
						"password":     knownvalue.StringExact("s3cr3t"),
						"config.json":  knownvalue.StringExact(`{"debug":true}`),
						"tls.crt":      knownvalue.StringExact("line1\nline2\n"),
						"blank":        knownvalue.StringExact(""),
						"encoded_text": knownvalue.StringExact("YWI="),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
			{
				Config: configAllUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataSameObject(namespace, name),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"username":     "admin",
						"password":     "n3w-s3cr3t",
						"config.json":  `{"debug":false}`,
						"tls.crt":      "line1\nline2\n",
						"blank":        "",
						"encoded_text": "YWI=",
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username":     knownvalue.StringExact("admin"),
						"password":     knownvalue.StringExact("n3w-s3cr3t"),
						"config.json":  knownvalue.StringExact(`{"debug":false}`),
						"tls.crt":      knownvalue.StringExact("line1\nline2\n"),
						"blank":        knownvalue.StringExact(""),
						"encoded_text": knownvalue.StringExact("YWI="),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				Config: configFieldManagerChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataSameObject(namespace, name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tf-acc-secret-data-2"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "6"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-secret-data-2", metav1.ManagedFieldsOperationApply, "password"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-secret-data-2", metav1.ManagedFieldsOperationApply, "encoded_text"),
				),
			},
		},
	})
}

// data = {} on a Secret that holds a key another field manager applied: Read filters the foreign
// key out; a key added and removed again is released, and the foreign key stays throughout.
func TestAccKubernetesSecretV1Data_emptyData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configEmpty := testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name)
	configEmptyValue := testAccKubernetesSecretV1DataConfig_emptyValueOnly(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				Config: configEmpty,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
			{
				Config: configEmptyValue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep", "transient": ""}),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"transient": knownvalue.StringExact(""),
					})),
				},
			},
			{
				Config: configEmpty,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

// field_manager and force are written with their default values, then removed. Only force = false is
// recorded differently, as null, and the update that records it does not modify the Secret.
func TestAccKubernetesSecretV1Data_defaultsExplicit(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configExplicit := testAccKubernetesSecretV1DataConfig_defaultsExplicit(name, "admin")
	configOmitted := testAccKubernetesSecretV1DataConfig_required(name)
	var beforeRV string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: configExplicit,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
					testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				Config: configOmitted,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
					testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
				},
			},
		},
	})
}

// force = true removed from the configuration: it becomes null, and Update stops forcing. When
// another manager then takes the key, the next update conflicts instead of taking it back.
func TestAccKubernetesSecretV1Data_forceRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configForce := testAccKubernetesSecretV1DataConfig_requiredForce(name)
	configNoForce := testAccKubernetesSecretV1DataConfig_required(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// The other manager took username, so destroy has nothing of Terraform's to release.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "other"}),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
		),
		Steps: []resource.TestStep{
			{
				Config: configForce,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
			{
				Config: configNoForce,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
				},
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"username": "other"})
				},
				Config: configNoForce,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "other"}),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Field manager conflict.*conflict\s+with\s+"tf-acc-other"`),
			},
		},
	})
}

// An update conflicts like a create does: after another manager takes a configured key, the
// update with force = false fails and leaves the other value; force = true then takes the key back.
func TestAccKubernetesSecretV1Data_conflictOnUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configForceFalse := testAccKubernetesSecretV1DataConfig_force(name, false)
	configForceTrue := testAccKubernetesSecretV1DataConfig_force(name, true)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// tf-acc-force was the only owner of username at the end, so destroy removes it.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				Config: configForceFalse,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-force", metav1.ManagedFieldsOperationApply, "username"),
				),
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"username": "other"})
				},
				Config: configForceFalse,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "other"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Field manager conflict.*Set 'force'\s+to\s+true\s+to\s+override.*conflict\s+with\s+"tf-acc-other"`),
			},
			{
				Config: configForceTrue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "other"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-force", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "tf-acc-other"),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
		},
	})
}

// The Secret is deleted outside Terraform. Read only warns and keeps the state, so the same
// configuration plans no change. Once the Secret exists again (empty), the data is applied again.
func TestAccKubernetesSecretV1Data_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				PreConfig: func() {
					testAccDeleteSecretV1DataFixture(t, namespace, name)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.username", "admin"),
					testAccCheckSecretV1DataAbsent(namespace, name),
				),
			},
			{
				PreConfig: func() {
					testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// The Secret is deleted outside Terraform and the data changes: the update fails, and destroy
// still succeeds afterwards because there is nothing left to release.
func TestAccKubernetesSecretV1Data_disappearsThenUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataAbsent(namespace, name),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					testAccDeleteSecretV1DataFixture(t, namespace, name)
				},
				Config:      configUpdated,
				ExpectError: regexp.MustCompile(`The Secret ".*" does not exist`),
			},
		},
	})
}

// One managed value is changed and one managed key is deleted outside Terraform. The refresh sees
// both and the apply restores them. The Secret is in a non-default namespace: Read keeps the state
// when it finds no Secret, so only visible drift shows that it looked in the right namespace.
func TestAccKubernetesSecretV1Data_drift(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_twoKeysForce(name, namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataNamespace(t, namespace)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
			},
			{
				PreConfig: func() {
					// "ZHJpZnRlZA==" is "drifted".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-drift", `{"data":{"username":null,"password":"ZHJpZnRlZA=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"password": "drifted"}),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "password"),
				),
			},
		},
	})
}

// Another manager adds a data key, a label and an annotation. None of them shows in state or
// in the plan, and all of them survive an update of the managed key.
func TestAccKubernetesSecretV1Data_externalData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside-key": "x"}),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					// "eA==" is "x".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-outside",
						`{"metadata":{"labels":{"example.kubernetes.io/owner":"other"},"annotations":{"example.kubernetes.io/note":"other"}},"data":{"outside-key":"eA=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
				},
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root", "outside-key": "x"}),
					testAccCheckSecretV1DataLiveMetadata(namespace, name,
						map[string]string{"example.kubernetes.io/owner": "other"},
						map[string]string{"example.kubernetes.io/note": "other"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("root"),
					})),
				},
			},
		},
	})
}

// Other writes under the resource's own field manager name. A key added by a server-side apply is
// read back and released. A key added by a merge patch creates a second managedFields entry of that
// name: Read then uses only that entry, which the API lists last, and applying cannot release its
// key, so the plan is never empty again.
func TestAccKubernetesSecretV1Data_sameManagerTwoEntries(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_sameManager(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{
			"update-only": "u",
			"outside":     "keep",
		}),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-same", map[string]string{
						"wanted":     "desired",
						"apply-only": "a",
					})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{
							"wanted":     "desired",
							"apply-only": "a",
						}),
					},
				},
				Check: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"wanted": "desired", "outside": "keep"}),
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-same", map[string]string{
						"wanted":     "desired",
						"apply-only": "a",
					})
					// "dQ==" is "u".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-same", `{"data":{"update-only":"dQ=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{
							"wanted":      "desired",
							"update-only": "u",
						}),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{
							"wanted":      "desired",
							"update-only": "u",
						}),
					},
				},
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"wanted":      "desired",
						"update-only": "u",
						"outside":     "keep",
					}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-same", metav1.ManagedFieldsOperationApply, "wanted"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-same", metav1.ManagedFieldsOperationUpdate, "update-only"),
				),
			},
		},
	})
}

// metadata.name forces replacement. The destroy half releases this field manager's keys on the old
// Secret, where a key shared with another manager and a foreign key both stay. The create half
// applies the data to the new Secret.
func TestAccKubernetesSecretV1Data_forceNewNameFieldManager(t *testing.T) {
	nameA := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	nameB := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configA := testAccKubernetesSecretV1DataConfig_fieldManager(nameA)
	configB := testAccKubernetesSecretV1DataConfig_fieldManager(nameB)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, nameA, "tf-acc-kubectl", map[string]string{"outside": "keep"})
			testAccApplySecretV1DataFixture(t, namespace, nameA, "tf-acc-other", map[string]string{"username": "admin"})
			testAccCreateSecretV1DataFixture(t, namespace, nameB, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"outside": "keep", "username": "admin"}),
			testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{}),
		),
		Steps: []resource.TestStep{
			{
				Config: configA,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{
						"outside":   "keep",
						"username":  "admin",
						"only-mine": "only-mine",
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username":  knownvalue.StringExact("admin"),
						"only-mine": knownvalue.StringExact("only-mine"),
					})),
				},
			},
			{
				Config: configB,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+nameB),
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"outside": "keep", "username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, nameA, "tf-acc-other", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, nameA, "tf-acc-fnm"),
					testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{"username": "admin", "only-mine": "only-mine"}),
					testAccCheckSecretV1DataOwner(namespace, nameB, "tf-acc-fnm", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataOwner(namespace, nameB, "tf-acc-fnm", metav1.ManagedFieldsOperationApply, "only-mine"),
				),
			},
		},
	})
}

// metadata.namespace forces replacement and defaults to "default". Changing it, or removing it from
// a configuration that set another namespace, plans a replacement. Both are plan-only, because no
// Secret exists in those namespaces.
func TestAccKubernetesSecretV1Data_forceNewNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	otherNamespace := namespace + "-other"
	config := testAccKubernetesSecretV1DataConfig_namespace(name, namespace)
	configOtherNamespace := testAccKubernetesSecretV1DataConfig_namespace(name, otherNamespace)
	configNamespaceOmitted := testAccKubernetesSecretV1DataConfig_required(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataNamespace(t, namespace)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				Config:             configOtherNamespace,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
			{
				Config:             configNamespaceOmitted,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataNamespacePath, knownvalue.StringExact("default")),
					},
				},
			},
		},
	})
}

// force = true takes a key from another apply with a different value (adoption). Then force is
// turned off, keys are rotated, dropped and added (an empty value, and a value that looks like
// base64 and must be stored as those bytes). Finally field_manager and force are removed: the
// apply moves to the default manager, and force becomes null.
func TestAccKubernetesSecretV1Data_adoptWithForce(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configAdopt := testAccKubernetesSecretV1DataConfig_adopt(name)
	configRotated := testAccKubernetesSecretV1DataConfig_adoptRotated(name)
	configDefaultManager := testAccKubernetesSecretV1DataConfig_adoptDefaultManager(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{
				"owned":   "seed",
				"outside": "keep",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// Destroy releases only the default manager; tf-acc-adopt still owns the same values.
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{
			"owned":    "rotated",
			"cert.pem": "first line\nsecond line\n",
			"empty":    "",
			"literal":  "YWI=",
			"outside":  "keep",
		}),
		Steps: []resource.TestStep{
			{
				Config: configAdopt,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"owned":    "adopted",
						"cert.pem": "first line\nsecond line\n",
						"dropped":  "temporary",
						"outside":  "keep",
					}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-adopt", metav1.ManagedFieldsOperationApply, "owned"),
				),
			},
			{
				Config: configRotated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"owned":    "rotated",
						"cert.pem": "first line\nsecond line\n",
						"empty":    "",
						"literal":  "YWI=",
						"outside":  "keep",
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"owned":    knownvalue.StringExact("rotated"),
						"cert.pem": knownvalue.StringExact("first line\nsecond line\n"),
						"empty":    knownvalue.StringExact(""),
						"literal":  knownvalue.StringExact("YWI="),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				Config: configDefaultManager,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "owned"),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "literal"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"owned":    knownvalue.StringExact("rotated"),
						"cert.pem": knownvalue.StringExact("first line\nsecond line\n"),
						"empty":    knownvalue.StringExact(""),
						"literal":  knownvalue.StringExact("YWI="),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
				},
			},
		},
	})
}

// Another client wrote the key with a different value: create conflicts with force omitted and with
// force = false, and stores nothing either time. force = true then creates the resource and takes
// the key. Destroy releases it, so only the other client's untouched key is left.
func TestAccKubernetesSecretV1Data_conflictThenForce(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configForceOmitted := testAccKubernetesSecretV1DataConfig_conflict(name)
	configForceFalse := testAccKubernetesSecretV1DataConfig_conflictForceFalse(name)
	configForceTrue := testAccKubernetesSecretV1DataConfig_conflictForceTrue(name)
	conflict := regexp.MustCompile(`(?s)Field manager conflict.*Set 'force'\s+to\s+true\s+to\s+override.*conflict\s+with\s+"tf-acc-writer"`)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-writer", map[string]string{
				"adopted": "old",
				"other":   "keep",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"other": "keep"}),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "tf-acc-conflict"),
		),
		Steps: []resource.TestStep{
			{
				Config:      configForceOmitted,
				ExpectError: conflict,
			},
			{
				Config:      configForceFalse,
				ExpectError: conflict,
			},
			{
				Config: configForceTrue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"adopted": "new", "other": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-conflict", metav1.ManagedFieldsOperationApply, "adopted"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-writer", metav1.ManagedFieldsOperationUpdate, "other"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"adopted": knownvalue.StringExact("new"),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
		},
	})
}

// With -refresh=false the plan cannot see that another manager took the key, so a change of only
// force must still send the apply that takes it back.
func TestAccKubernetesSecretV1Data_forceReclaimsWithoutRefresh(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configForceFalse := testAccKubernetesSecretV1DataConfig_force(name, false)
	configForceTrue := testAccKubernetesSecretV1DataConfig_force(name, true)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: configForceFalse,
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"username": "other"})
				},
				Config: configForceTrue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "admin"}),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-force", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "tf-acc-other"),
				),
			},
		},
	})
}

// A failed update must not save the planned values. Only a plan without a refresh shows this: a
// refresh would read the live value and hide what the failed update stored.
func TestAccKubernetesSecretV1Data_failedUpdateKeepsPriorState(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "other"}),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"username": "other"})
				},
				Config:      configUpdated,
				ExpectError: regexp.MustCompile(`(?s)Field manager conflict.*conflict\s+with\s+"tf-acc-other"`),
			},
			{
				Config:             configUpdated,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "admin"}),
					},
				},
			},
		},
	})
}

// The API cannot be reached: update and destroy both fail and keep the resource in state, so a
// later destroy can still release the key. -refresh=false is needed to get past Read.
func TestAccKubernetesSecretV1Data_unreachableAPI(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUnreachable := testAccKubernetesSecretV1DataConfig_unreachableAPI(name)
	lookupFailed := regexp.MustCompile(`(?s)Have\s+got\s+the\s+following\s+error\s+while\s+validating\s+the\s+existence\s+of\s+the\s+Secret.*connection\s+refused`)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				Config:      configUnreachable,
				ExpectError: lookupFailed,
			},
			{
				Config:      configUnreachable,
				Destroy:     true,
				ExpectError: lookupFailed,
			},
			{
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// The provider does not validate data keys: the API rejects the key at apply, and nothing is stored.
func TestAccKubernetesSecretV1Data_invalidDataKey(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_invalidDataKey(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)a valid config key must consist of alphanumeric characters`),
			},
			{
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// A null entry is kept in state and never sent. It stays null while another manager owns that key,
// takes the key when it gets a value, and releases it when it is null again.
func TestAccKubernetesSecretV1Data_nullDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configNull := testAccKubernetesSecretV1DataConfig_nullDataValue(name)
	configValue := testAccKubernetesSecretV1DataConfig_twoKeysForce(name, namespace)
	nullPassword := knownvalue.MapExact(map[string]knownvalue.Check{
		"username": knownvalue.StringExact("admin"),
		"password": knownvalue.Null(),
	})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: configNull,
				Check:  testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, nullPassword),
				},
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"password": "other"})
				},
				Config: configNull,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "other"}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, nullPassword),
				},
			},
			{
				Config: configValue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
			},
			{
				Config: configNull,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, nullPassword),
				},
			},
		},
	})
}

// The metadata block is required.
func TestAccKubernetesSecretV1Data_missingMetadata(t *testing.T) {
	config := testAccKubernetesSecretV1DataConfig_missingMetadata()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)Invalid Block.*metadata must have a configuration value`),
			},
		},
	})
}

// Only one metadata block is allowed.
func TestAccKubernetesSecretV1Data_multipleMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_multipleMetadata(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)metadata.*at most 1`),
			},
		},
	})
}

// The whole data map known only at apply, on create and on update.
func TestAccKubernetesSecretV1Data_unknownData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownData(name, "admin")
	configUpdated := testAccKubernetesSecretV1DataConfig_unknownData(name, "root")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataPath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
				},
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataPath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("root"),
					})),
				},
			},
		},
	})
}

// Every argument that can come from another resource is known only at apply. On update only the
// changed inputs are unknown, and the plan still shows the other data value.
func TestAccKubernetesSecretV1Data_unknownValues(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownValues(name, namespace, "s3cr3t", true)
	configUpdated := testAccKubernetesSecretV1DataConfig_unknownValues(name, namespace, "changed", false)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamePath),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamespacePath),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataPasswordPath),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataForcePath),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, tfjsonpath.New("field_manager")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-unknown", metav1.ManagedFieldsOperationApply, "password"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataPasswordPath),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataForcePath),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath.AtMapKey("username"), knownvalue.StringExact("admin")),
					},
				},
				Check: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "changed"}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"password": knownvalue.StringExact("changed"),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
		},
	})
}

// testAccCreateSecretV1DataFixture creates the Secret the resource patches, as kubectl create
// would: the data keys belong to fieldManager through an Update entry. The Secret is deleted
// when the test ends.
func testAccCreateSecretV1DataFixture(t *testing.T, namespace, name, fieldManager string, data map[string]string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	secret := &k8sv1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Data:       make(map[string][]byte, len(data)),
	}
	for k, v := range data {
		secret.Data[k] = []byte(v)
	}
	if _, err := conn.CoreV1().Secrets(namespace).Create(context.Background(), secret, metav1.CreateOptions{FieldManager: fieldManager}); err != nil {
		t.Fatalf("create Secret %s/%s: %v", namespace, name, err)
	}
	t.Cleanup(func() { testAccCleanupSecretV1DataFixture(t, namespace, name) })
}

// testAccApplySecretV1DataFixture server-side applies data keys under fieldManager (an Apply
// entry, forced), creating the Secret if it does not exist. The Secret is deleted when the test
// ends.
func testAccApplySecretV1DataFixture(t *testing.T, namespace, name, fieldManager string, data map[string]string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	encoded := make(map[string][]byte, len(data))
	for k, v := range data {
		encoded[k] = []byte(v)
	}
	body, err := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
		"data":       encoded,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.CoreV1().Secrets(namespace).Patch(context.Background(), name, k8stypes.ApplyPatchType, body,
		metav1.PatchOptions{FieldManager: fieldManager, Force: ptr.To(true)})
	if err != nil {
		t.Fatalf("server-side apply Secret %s/%s as %s: %v", namespace, name, fieldManager, err)
	}
	t.Cleanup(func() { testAccCleanupSecretV1DataFixture(t, namespace, name) })
}

// testAccPatchSecretV1DataFixture sends a JSON merge patch under fieldManager, as kubectl patch
// --type merge would. Data values in the patch are base64.
func testAccPatchSecretV1DataFixture(t *testing.T, namespace, name, fieldManager, patch string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.CoreV1().Secrets(namespace).Patch(context.Background(), name, k8stypes.MergePatchType, []byte(patch),
		metav1.PatchOptions{FieldManager: fieldManager})
	if err != nil {
		t.Fatalf("merge patch Secret %s/%s as %s: %v", namespace, name, fieldManager, err)
	}
}

// testAccDeleteSecretV1DataFixture deletes the Secret outside Terraform. It must exist.
func testAccDeleteSecretV1DataFixture(t *testing.T, namespace, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.CoreV1().Secrets(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete Secret %s/%s: %v", namespace, name, err)
	}
}

func testAccCleanupSecretV1DataFixture(t *testing.T, namespace, name string) {
	conn, err := mainClientset()
	if err != nil {
		t.Errorf("cleanup Secret %s/%s: %v", namespace, name, err)
		return
	}
	err = conn.CoreV1().Secrets(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Errorf("cleanup Secret %s/%s: %v", namespace, name, err)
	}
}

// testAccCreateSecretV1DataNamespace creates a namespace for the test and deletes it when the
// test ends.
func testAccCreateSecretV1DataNamespace(t *testing.T, namespace string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	ns := &k8sv1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
	if _, err := conn.CoreV1().Namespaces().Create(context.Background(), ns, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create namespace %s: %v", namespace, err)
	}
	t.Cleanup(func() {
		err := conn.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("cleanup namespace %s: %v", namespace, err)
		}
	})
}

// testAccSecretV1DataDiff names the keys that differ, or returns "". It leaves out the values so that
// a failing test never prints Secret data.
func testAccSecretV1DataDiff(got, want map[string]string) string {
	var diffs []string
	for k, v := range want {
		if gotValue, ok := got[k]; !ok {
			diffs = append(diffs, fmt.Sprintf("key %q is missing", k))
		} else if gotValue != v {
			diffs = append(diffs, fmt.Sprintf("key %q has an unexpected value", k))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			diffs = append(diffs, fmt.Sprintf("key %q is unexpected", k))
		}
	}
	sort.Strings(diffs)
	return strings.Join(diffs, ", ")
}

// testAccCheckSecretV1DataLive checks that the live Secret exists and holds exactly these data
// keys and values.
func testAccCheckSecretV1DataLive(namespace, name string, want map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		got := make(map[string]string, len(secret.Data))
		for k, v := range secret.Data {
			got[k] = string(v)
		}
		if diff := testAccSecretV1DataDiff(got, want); diff != "" {
			return fmt.Errorf("Secret %s/%s data: %s", namespace, name, diff)
		}
		return nil
	}
}

// testAccCheckSecretV1DataLiveMetadata checks that the live Secret carries these labels and
// annotations (other keys may exist).
func testAccCheckSecretV1DataLiveMetadata(namespace, name string, labels, annotations map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		for k, v := range labels {
			if got, ok := secret.Labels[k]; !ok || got != v {
				return fmt.Errorf("Secret %s/%s label %q is %q (present: %t), want %q", namespace, name, k, got, ok, v)
			}
		}
		for k, v := range annotations {
			if got, ok := secret.Annotations[k]; !ok || got != v {
				return fmt.Errorf("Secret %s/%s annotation %q is %q (present: %t), want %q", namespace, name, k, got, ok, v)
			}
		}
		return nil
	}
}

// testAccCheckSecretV1DataOwner checks that the managedFields entry of this manager and
// operation owns data.<key>.
func testAccCheckSecretV1DataOwner(namespace, name, manager string, operation metav1.ManagedFieldsOperationType, key string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		owned, err := testAccSecretV1DataOwnedKeys(namespace, name, manager, operation)
		if err != nil {
			return err
		}
		if _, ok := owned[key]; !ok {
			return fmt.Errorf("Secret %s/%s: %s (%s) does not own data.%s; it owns %v", namespace, name, manager, operation, key, owned)
		}
		return nil
	}
}

// testAccCheckSecretV1DataNoOwnedKeys checks that no managedFields entry of this manager owns
// any data key.
func testAccCheckSecretV1DataNoOwnedKeys(namespace, name, manager string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		for _, operation := range []metav1.ManagedFieldsOperationType{metav1.ManagedFieldsOperationApply, metav1.ManagedFieldsOperationUpdate} {
			owned, err := testAccSecretV1DataOwnedKeys(namespace, name, manager, operation)
			if err != nil {
				return err
			}
			if len(owned) > 0 {
				return fmt.Errorf("Secret %s/%s: %s (%s) still owns data keys %v", namespace, name, manager, operation, owned)
			}
		}
		return nil
	}
}

func testAccSecretV1DataOwnedKeys(namespace, name, manager string, operation metav1.ManagedFieldsOperationType) (map[string]struct{}, error) {
	conn, err := mainClientset()
	if err != nil {
		return nil, err
	}
	secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
	}
	owned := map[string]struct{}{}
	for _, entry := range secret.ManagedFields {
		if entry.Manager != manager || entry.Operation != operation || entry.FieldsV1 == nil {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(entry.FieldsV1.GetRawBytes(), &fields); err != nil {
			return nil, err
		}
		data, _ := fields["f:data"].(map[string]any)
		for k := range data {
			if len(k) > 2 && k[:2] == "f:" {
				owned[k[2:]] = struct{}{}
			}
		}
	}
	return owned, nil
}

// secretV1DataFixtureUIDAnnotation holds the Secret's own UID, written once by
// testAccMarkSecretV1DataFixture.
const secretV1DataFixtureUIDAnnotation = "example.kubernetes.io/fixture-uid"

// testAccMarkSecretV1DataFixture writes the Secret's UID into an annotation, under a field
// manager of its own, so testAccCheckSecretV1DataSameObject can later tell that the Secret was
// never deleted and recreated (the resource has no uid attribute to compare in state).
func testAccMarkSecretV1DataFixture(t *testing.T, namespace, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read Secret %s/%s: %v", namespace, name, err)
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{secretV1DataFixtureUIDAnnotation: string(secret.UID)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-uid-marker", string(patch))
}

// testAccCheckSecretV1DataSameObject checks that the live Secret is the one
// testAccMarkSecretV1DataFixture marked: its UID still matches the annotation. A Secret deleted
// and recreated has another UID and no annotation.
func testAccCheckSecretV1DataSameObject(namespace, name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		marked := secret.Annotations[secretV1DataFixtureUIDAnnotation]
		if marked != string(secret.UID) {
			return fmt.Errorf("Secret %s/%s has UID %q, but the fixture was marked with UID %q: it was replaced", namespace, name, secret.UID, marked)
		}
		return nil
	}
}

// testAccCaptureSecretV1DataResourceVersion records the live Secret's ResourceVersion into dst.
func testAccCaptureSecretV1DataResourceVersion(namespace, name string, dst *string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		if secret.ResourceVersion == "" {
			return fmt.Errorf("Secret %s/%s has empty ResourceVersion", namespace, name)
		}
		*dst = secret.ResourceVersion
		return nil
	}
}

// testAccCheckSecretV1DataResourceVersion asserts that the live Secret's ResourceVersion still
// equals *want, so the Secret was not modified. It does not prove that no request was sent.
func testAccCheckSecretV1DataResourceVersion(namespace, name string, want *string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if *want == "" {
			return fmt.Errorf("expected non-empty captured ResourceVersion for Secret %s/%s", namespace, name)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		if secret.ResourceVersion != *want {
			return fmt.Errorf("Secret %s/%s ResourceVersion changed from %q to %q", namespace, name, *want, secret.ResourceVersion)
		}
		return nil
	}
}

// testAccExpectSecretV1DataPriorData checks the data the plan starts from (change.before, the
// refreshed state when the plan refreshes). plancheck.ExpectKnownValue reads only the planned
// value.
func testAccExpectSecretV1DataPriorData(want map[string]string) plancheck.PlanCheck {
	return secretV1DataPriorDataCheck{want: want}
}

type secretV1DataPriorDataCheck struct {
	want map[string]string
}

func (c secretV1DataPriorDataCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != secretV1DataResourceName {
			continue
		}
		before, ok := rc.Change.Before.(map[string]any)
		if !ok {
			resp.Error = fmt.Errorf("%s has no prior state in the plan", secretV1DataResourceName)
			return
		}
		rawData, _ := before["data"].(map[string]any)
		got := make(map[string]string, len(rawData))
		for k, v := range rawData {
			got[k] = fmt.Sprint(v)
		}
		if diff := testAccSecretV1DataDiff(got, c.want); diff != "" {
			resp.Error = fmt.Errorf("%s prior data: %s", secretV1DataResourceName, diff)
		}
		return
	}
	resp.Error = fmt.Errorf("%s is not in the plan", secretV1DataResourceName)
}

// testAccCheckSecretV1DataAbsent checks that the Secret does not exist.
func testAccCheckSecretV1DataAbsent(namespace, name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		_, err = conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("Secret %s/%s exists, want it absent", namespace, name)
		}
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
		}
		return nil
	}
}

// testAccCheckSecretV1DataNotInState checks that no kubernetes_secret_v1_data is left in state
// (for configurations rejected before any API call).
func testAccCheckSecretV1DataNotInState(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type == "kubernetes_secret_v1_data" {
			return fmt.Errorf("kubernetes_secret_v1_data %s is still in state", rs.Primary.ID)
		}
	}
	return nil
}

func testAccKubernetesSecretV1DataConfig_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }
  data          = {}
  field_manager = "tftest"

}
`, name)
}

func testAccKubernetesSecretV1DataConfig_basic(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "key1" = "value1"
    "key2" = "value2"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_modified(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "key1" = "one"
    "key3" = "three"
  }
  field_manager = "tftest"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_required(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_requiredUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "root"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_requiredForce(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }

  force = true
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_all(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }

  data = {
    "username"     = "admin"
    "password"     = "s3cr3t"
    "config.json"  = "{\"debug\":true}"
    "tls.crt"      = "line1\nline2\n"
    "blank"        = ""
    "encoded_text" = "YWI="
  }

  field_manager = "tf-acc-secret-data"
  force         = true
}
`, name, namespace)
}

func testAccKubernetesSecretV1DataConfig_allUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }

  data = {
    "username"     = "admin"
    "password"     = "n3w-s3cr3t"
    "config.json"  = "{\"debug\":false}"
    "tls.crt"      = "line1\nline2\n"
    "blank"        = ""
    "encoded_text" = "YWI="
  }

  field_manager = "tf-acc-secret-data"
  force         = false
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_allFieldManagerChanged(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }

  data = {
    "username"     = "admin"
    "password"     = "n3w-s3cr3t"
    "config.json"  = "{\"debug\":false}"
    "tls.crt"      = "line1\nline2\n"
    "blank"        = ""
    "encoded_text" = "YWI="
  }

  field_manager = "tf-acc-secret-data-2"
  force         = false
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_twoKeysForce(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }

  data = {
    "username" = "admin"
    "password" = "s3cr3t"
  }

  force = true
}
`, name, namespace)
}

func testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {}
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_emptyValueOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "transient" = ""
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_defaultsExplicit(name, username string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = %q
  }

  field_manager = "Terraform"
  force         = false
}
`, name, username)
}

func testAccKubernetesSecretV1DataConfig_force(name string, force bool) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }

  field_manager = "tf-acc-force"
  force         = %t
}
`, name, force)
}

func testAccKubernetesSecretV1DataConfig_sameManager(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "wanted" = "desired"
  }

  field_manager = "tf-acc-same"
  force         = true
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_fieldManager(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username"  = "admin"
    "only-mine" = "only-mine"
  }

  field_manager = "tf-acc-fnm"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_namespace(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }

  data = {
    "username" = "admin"
  }
}
`, name, namespace)
}

func testAccKubernetesSecretV1DataConfig_adopt(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "owned"    = "adopted"
    "cert.pem" = "first line\nsecond line\n"
    "dropped"  = "temporary"
  }

  field_manager = "tf-acc-adopt"
  force         = true
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_adoptRotated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "owned"    = "rotated"
    "cert.pem" = "first line\nsecond line\n"
    "empty"    = ""
    "literal"  = "YWI="
  }

  field_manager = "tf-acc-adopt"
  force         = false
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_adoptDefaultManager(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "owned"    = "rotated"
    "cert.pem" = "first line\nsecond line\n"
    "empty"    = ""
    "literal"  = "YWI="
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_invalidDataKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "bad key!" = "x"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_nullDataValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
    "password" = null
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_missingMetadata() string {
	return `resource "kubernetes_secret_v1_data" "test" {
  data = {
    "username" = "admin"
  }
}
`
}

func testAccKubernetesSecretV1DataConfig_multipleMetadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = "%[1]s-a"
  }

  metadata {
    name = "%[1]s-b"
  }

  data = {
    "username" = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_unknownData(name, username string) string {
	return fmt.Sprintf(`resource "terraform_data" "data" {
  input = {
    "username" = %q
  }
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = terraform_data.data.output
}
`, username, name)
}

func testAccKubernetesSecretV1DataConfig_unknownValues(name, namespace, password string, force bool) string {
	return fmt.Sprintf(`resource "terraform_data" "name" {
  input = %q
}

resource "terraform_data" "namespace" {
  input = %q
}

resource "terraform_data" "password" {
  input = %q
}

resource "terraform_data" "force" {
  input = %t
}

resource "terraform_data" "field_manager" {
  input = "tf-acc-unknown"
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = terraform_data.name.output
    namespace = terraform_data.namespace.output
  }

  data = {
    "username" = "admin"
    "password" = terraform_data.password.output
  }

  field_manager = terraform_data.field_manager.output
  force         = terraform_data.force.output
}
`, name, namespace, password, force)
}

// Nothing listens on port 1, so every API request is refused.
func testAccKubernetesSecretV1DataConfig_unreachableAPI(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  host = "https://127.0.0.1:1"
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "root"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_conflict(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "adopted" = "new"
  }

  field_manager = "tf-acc-conflict"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_conflictForceFalse(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "adopted" = "new"
  }

  field_manager = "tf-acc-conflict"
  force         = false
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_conflictForceTrue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "adopted" = "new"
  }

  field_manager = "tf-acc-conflict"
  force         = true
}
`, name)
}
