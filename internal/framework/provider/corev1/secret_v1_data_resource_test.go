// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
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
	secretV1DataForcePath     = tfjsonpath.New("force")
	secretV1DataNamePath      = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	secretV1DataNamespacePath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace")
)

// Ported from SDKv2: TestAccKubernetesSecretV1Data_empty. The Secret exists with no data and
// the configuration manages none.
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
					// SDKv2 stores null for a configured {} after create; the framework must store
					// {} (Terraform requires the configured value). The SDKv2 test's "0" check
					// passes for both and is kept as is; _emptyDataStoredAsConfigured pins {}.
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tftest"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
				),
			},
		},
	})
}

// Ported from SDKv2: TestAccKubernetesSecretV1Data_basic_data. The Secret already holds the
// configured keys, written at create time under the same field manager name.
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

// Ported from SDKv2: TestAccKubernetesSecretV1Data_modified.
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

// Ported from SDKv2: TestAcctKubernetesSecretV1Data_validation (the SDKv2 name has a typo).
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
// then the field manager. metadata.namespace stays "default" throughout (it is ForceNew). Every
// update plan keeps id known and changes the same Secret in place (never deleted and recreated).
func TestAccKubernetesSecretV1Data_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configRequired := testAccKubernetesSecretV1DataConfig_required(name)
	configAll := testAccKubernetesSecretV1DataConfig_all(name)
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

// Removing a key from data releases it; Terraform was its only owner, so the API removes it.
// force is never configured: the update plan keeps it null and keeps id known.
func TestAccKubernetesSecretV1Data_dataRemoveKey(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configTwoKeys := testAccKubernetesSecretV1DataConfig_twoKeys(name)
	configOneKey := testAccKubernetesSecretV1DataConfig_required(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				Config: configTwoKeys,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
				),
			},
			{
				Config: configOneKey,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
				},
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
					// SDKv2 stores null here after create, the framework must store {} (the
					// configured value); _emptyDataStoredAsConfigured pins the framework value.
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.%", "0"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
				),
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
					// After an update SDKv2 stores {} (not null).
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

// data = {} on create. SDKv2 stores null (its legacy type system does not tell null from {}).
// data is Required and not computed, so Terraform requires a framework provider to store exactly
// the configured {}: storing null fails with "Provider produced inconsistent result after apply".
// This is a difference from SDKv2 the framework cannot avoid, so this test fails before the switch
// (listed as expected red) and pins the framework value after it. Nothing is written for it: the
// Secret keeps only the other manager's key.
func TestAccKubernetesSecretV1Data_emptyDataStoredAsConfigured(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

// An empty string is a value: it is sent as an empty byte slice and read back as "".
func TestAccKubernetesSecretV1Data_emptyStringValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configEmptyValue := testAccKubernetesSecretV1DataConfig_emptyStringValue(name, "")
	configSetValue := testAccKubernetesSecretV1DataConfig_emptyStringValue(name, "set")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: configEmptyValue,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "note": ""}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"note":     knownvalue.StringExact(""),
					})),
				},
			},
			{
				Config: configSetValue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "note": "set"}),
				),
			},
		},
	})
}

// field_manager and force written with their default values, then removed: SDKv2 plans no
// change, and keeps force = false in state (it does not tell an unset bool from false).
func TestAccKubernetesSecretV1Data_defaultsExplicit(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configExplicit := testAccKubernetesSecretV1DataConfig_defaultsExplicit(name, "admin")
	configOmitted := testAccKubernetesSecretV1DataConfig_required(name)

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
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				Config: configOmitted,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
		},
	})
}

// The opposite direction: metadata.namespace and field_manager omitted, then written with their
// default values. SDKv2 plans no change, and the state holds the same metadata.
func TestAccKubernetesSecretV1Data_defaultsAdded(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configOmitted := testAccKubernetesSecretV1DataConfig_required(name)
	configWritten := testAccKubernetesSecretV1DataConfig_requiredDefaultsWritten(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
		Steps: []resource.TestStep{
			{
				Config: configOmitted,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep", "username": "admin"}),
				),
			},
			{
				Config: configWritten,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, tfjsonpath.New("metadata"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"name":      knownvalue.StringExact(name),
							"namespace": knownvalue.StringExact(namespace),
						}),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("Terraform")),
					statecheck.ExpectKnownValue(secretV1DataResourceName, tfjsonpath.New("id"), knownvalue.StringExact(namespace+"/"+name)),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
				},
			},
		},
	})
}

// Only force changes (false -> true): an in-place update that re-applies the same data. The
// re-apply changes nothing on the Secret, so an acceptance test cannot see whether it was sent
// (migration guide section 7); _conflictOnUpdate shows that Update sends the planned force.
func TestAccKubernetesSecretV1Data_forceOnly(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configForceFalse := testAccKubernetesSecretV1DataConfig_force(name, false)
	configForceTrue := testAccKubernetesSecretV1DataConfig_force(name, true)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				Config: configForceFalse,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				Config: configForceTrue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-force", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
		},
	})
}

// force = true removed from the configuration. force has no default, so the plan changes it to
// null in place, and Update stops forcing: when another manager then takes the key, the next
// update conflicts instead of taking it back.
func TestAccKubernetesSecretV1Data_forceRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	configForce := testAccKubernetesSecretV1DataConfig_requiredForce(name, "admin")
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
				// The stored force is not pinned: SDKv2 plans null but stores false after the
				// apply (its legacy type system allows that), while a framework provider must
				// store what it planned. What matters to users is that force is no longer sent,
				// which the next step shows.
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
				),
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

// The Secret is deleted outside Terraform and then the resource is destroyed: destroy finds
// nothing to patch and succeeds.
func TestAccKubernetesSecretV1Data_disappearsThenDestroy(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)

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
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// The Secret is deleted outside Terraform and the data changes: the update fails with the
// error SDKv2 gives, and destroy still succeeds afterwards.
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

// Read on a Secret that does not exist warns (it names the Secret and says what to do) and keeps
// the state: no error, and the resource is not removed. plugin-testing reports only errors, so no
// acceptance step can see the warning that tells the user why the empty plan in _disappears is
// empty. This test is below the acceptance level for that reason only: it calls ReadResource on
// the mux provider server, configured from the same environment as the acceptance tests, against
// the run's cluster.
func TestAccKubernetesSecretV1Data_disappearsWarning(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC=1 to run it")
	}
	testAccPreCheck(t)
	ctx := context.Background()
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	server, err := testAccMuxProtoV6ProviderFactories["kubernetes"]()
	if err != nil {
		t.Fatal(err)
	}
	schemaResp, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	testAccRequireNoSecretV1DataErrors(t, "GetProviderSchema", schemaResp.Diagnostics)

	providerConfig := testAccSecretV1DataEmptyConfig(schemaResp.Provider.Block)
	providerConfigValue, err := tfprotov6.NewDynamicValue(providerConfig.Type(), providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	configureResp, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		TerraformVersion: "1.11.0",
		Config:           &providerConfigValue,
	})
	if err != nil {
		t.Fatal(err)
	}
	testAccRequireNoSecretV1DataErrors(t, "ConfigureProvider", configureResp.Diagnostics)

	resourceSchema, ok := schemaResp.ResourceSchemas["kubernetes_secret_v1_data"]
	if !ok {
		t.Fatal("kubernetes_secret_v1_data is not in the provider schema")
	}
	resourceType := resourceSchema.ValueType().(tftypes.Object)
	metadataListType := resourceType.AttributeTypes["metadata"].(tftypes.List)
	metadataType := metadataListType.ElementType.(tftypes.Object)
	values := map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, namespace+"/"+name),
		"metadata": tftypes.NewValue(metadataListType, []tftypes.Value{
			tftypes.NewValue(metadataType, map[string]tftypes.Value{
				"name":      tftypes.NewValue(tftypes.String, name),
				"namespace": tftypes.NewValue(tftypes.String, namespace),
			}),
		}),
		"data": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, map[string]tftypes.Value{
			"username": tftypes.NewValue(tftypes.String, "admin"),
		}),
		"force":         tftypes.NewValue(tftypes.Bool, nil),
		"field_manager": tftypes.NewValue(tftypes.String, "Terraform"),
	}
	// Any attribute not listed above is null (the SDKv2 schema has none).
	for attrName, attrType := range resourceType.AttributeTypes {
		if _, ok := values[attrName]; !ok {
			values[attrName] = tftypes.NewValue(attrType, nil)
		}
	}
	priorState := tftypes.NewValue(resourceType, values)
	priorStateValue, err := tfprotov6.NewDynamicValue(resourceType, priorState)
	if err != nil {
		t.Fatal(err)
	}

	readResp, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
		TypeName:     "kubernetes_secret_v1_data",
		CurrentState: &priorStateValue,
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(readResp.Diagnostics) != 1 {
		t.Fatalf("Read returned %d diagnostics, want one warning: %v", len(readResp.Diagnostics), readResp.Diagnostics)
	}
	warning := readResp.Diagnostics[0]
	if warning.Severity != tfprotov6.DiagnosticSeverityWarning {
		t.Errorf("Read diagnostic severity is %v, want a warning: %s: %s", warning.Severity, warning.Summary, warning.Detail)
	}
	if warning.Summary != "Secret deleted" {
		t.Errorf("Read warning summary is %q, want %q", warning.Summary, "Secret deleted")
	}
	wantDetail := fmt.Sprintf("The underlying secret %q has been deleted. You should recreate the underlying secret, or remove it from your configuration.", name)
	if warning.Detail != wantDetail {
		t.Errorf("Read warning detail is %q, want %q", warning.Detail, wantDetail)
	}

	if readResp.NewState == nil {
		t.Fatal("Read returned no state, want the prior state kept")
	}
	newState, err := readResp.NewState.Unmarshal(resourceType)
	if err != nil {
		t.Fatal(err)
	}
	if !newState.Equal(priorState) {
		diffs, _ := newState.Diff(priorState)
		t.Fatalf("Read changed the state of a Secret that does not exist, want it kept: %v", diffs)
	}
}

// A managed value changed outside Terraform: the refresh shows it, the plan reverts it, and
// force = true takes the field back from the other manager.
func TestAccKubernetesSecretV1Data_drift(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_twoKeysForce(name)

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
			},
			{
				PreConfig: func() {
					// "ZHJpZnRlZA==" is "drifted".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-drift", `{"data":{"password":"ZHJpZnRlZA=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "password"),
				),
			},
		},
	})
}

// The Secret already holds a key Terraform adopts (same value) and one it never configures.
// The unconfigured key stays out of state and survives the update of the adopted one.
func TestAccKubernetesSecretV1Data_existingKeys(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_requiredForce(name, "admin")
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredForce(name, "root")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{
				"username": "admin",
				"extra":    "keep",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// username was taken over by Terraform in step 2, so destroy removes it.
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"extra": "keep"}),
		Steps: []resource.TestStep{
			{
				Config: config,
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
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root", "extra": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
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

// The Secret was created with key1/key2 under the field manager name the configuration uses
// (operation Update). Read keeps the data keys of one managedFields entry of that name, so key2,
// dropped from the configuration, is still read back after the update and SDKv2 never settles:
// every later plan wants to remove key2 again.
func TestAccKubernetesSecretV1Data_sameManagerExisting(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_sameManager(name)
	configModified := testAccKubernetesSecretV1DataConfig_sameManagerModified(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-same", map[string]string{
				"key1": "value1",
				"key2": "value2",
			})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// key1 and key3 were owned only by the apply, so destroy removes them; key2 is still owned
		// by the create-time entry.
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"key2": "value2"}),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"key1": knownvalue.StringExact("value1"),
						"key2": knownvalue.StringExact("value2"),
					})),
				},
			},
			{
				Config: configModified,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key1", "one"),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.key3", "three"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"key1": "one", "key2": "value2", "key3": "three"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-same", metav1.ManagedFieldsOperationApply, "key3"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-same", metav1.ManagedFieldsOperationUpdate, "key2"),
				),
			},
		},
	})
}

// Outside writes after the first apply: an unconfigured key under the resource's own manager
// name (a second managedFields entry of that name, operation Update), and another manager
// changing the configured key and adding an unconfigured one. The refresh shows the changed
// value and the key owned by the same manager name; the apply reverts the value; the key owned
// by the Update entry stays, so SDKv2 plans to remove it again after every apply.
func TestAccKubernetesSecretV1Data_sameManagerOutsideWrites(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_wanted(name, "tf-acc-extm")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{
			"extra":   "x",
			"foreign": "foreign",
			"outside": "keep",
		}),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					// "eA==" is "x".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-extm", `{"data":{"extra":"eA=="}}`)
					// "ZHJpZnQ=" is "drift", "Zm9yZWlnbg==" is "foreign".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-outside", `{"data":{"wanted":"ZHJpZnQ=","foreign":"Zm9yZWlnbg=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.wanted", "desired"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"wanted":  "desired",
						"extra":   "x",
						"foreign": "foreign",
						"outside": "keep",
					}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-extm", metav1.ManagedFieldsOperationApply, "wanted"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-extm", metav1.ManagedFieldsOperationUpdate, "extra"),
				),
			},
		},
	})
}

// Two managedFields entries share the resource's manager name: the Apply entry gets an
// unconfigured key from an outside apply, the Update entry gets another from a merge patch.
// Read keeps the keys of one entry only (the Update one, which the API lists after the Apply
// one), so the plan removes that key. The apply releases the Apply entry's extra key; the
// Update entry's key stays.
func TestAccKubernetesSecretV1Data_sameManagerTwoEntries(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_wanted(name, "tf-acc-sel")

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
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-sel", map[string]string{
						"wanted":     "desired",
						"apply-only": "a",
					})
					// "dQ==" is "u".
					testAccPatchSecretV1DataFixture(t, namespace, name, "tf-acc-sel", `{"data":{"update-only":"dQ=="}}`)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						// The refresh read the Update entry's key only: not apply-only (the Apply
						// entry's) and not the fixture's key. A union of both entries would show
						// apply-only here too.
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
					resource.TestCheckResourceAttr(secretV1DataResourceName, "data.wanted", "desired"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{
						"wanted":      "desired",
						"update-only": "u",
						"outside":     "keep",
					}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-sel", metav1.ManagedFieldsOperationApply, "wanted"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-sel", metav1.ManagedFieldsOperationUpdate, "update-only"),
				),
			},
		},
	})
}

// metadata.name is ForceNew. The replacement first releases Terraform's keys on the old Secret
// (which stays, with its foreign key), then applies the data to the new one.
func TestAccKubernetesSecretV1Data_forceNewName(t *testing.T) {
	nameA := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	nameB := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configA := testAccKubernetesSecretV1DataConfig_required(nameA)
	configB := testAccKubernetesSecretV1DataConfig_required(nameB)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, nameA, "tf-acc-kubectl", map[string]string{"outside": "keep"})
			testAccCreateSecretV1DataFixture(t, namespace, nameB, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"outside": "keep"}),
			testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{}),
		),
		Steps: []resource.TestStep{
			{
				Config: configA,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"outside": "keep", "username": "admin"}),
				),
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
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, nameB, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
				),
			},
		},
	})
}

// The same replacement under a custom field manager: the destroy half releases that manager's
// keys on the old Secret. A key it shared with another apply stays with that owner.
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

// metadata.namespace is ForceNew with the default "default". Changing it, or removing it from a
// configuration that set another namespace, plans a replacement. Both are plan-only (applying
// would write outside the test's namespace). Going back to the applied configuration plans nothing.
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
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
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
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// force = true takes a key from another apply with a different value (adoption). Then force is
// turned off, keys are rotated, dropped and added (an empty value, and a value that looks like
// base64 and must be stored as those bytes). Finally field_manager and force are removed: the
// apply moves to the default manager, and SDKv2 keeps force = false in state.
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
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
		},
	})
}

// Another manager owns the key with a different value and force is not set: the server-side
// apply conflicts, create fails with SDKv2's error, nothing is stored (the next plan is a create
// again), and the other value stays.
func TestAccKubernetesSecretV1Data_conflictWithoutForce(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"username": "admin"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
		),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)Field manager conflict.*Set 'force'\s+to\s+true\s+to\s+override.*conflict\s+with\s+"tf-acc-kubectl"`),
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

// force = false written explicitly conflicts exactly like an omitted force, and stores nothing.
func TestAccKubernetesSecretV1Data_conflictForceFalse(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_requiredForceFalse(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"username": "admin"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
		),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)Field manager conflict.*Set 'force'\s+to\s+true\s+to\s+override.*conflict\s+with\s+"tf-acc-kubectl"`),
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

// A key written at create time by another client (an Update entry) with a different value:
// create conflicts with force omitted and with force = false, and stores nothing either time.
// force = true then creates the resource and takes the key; destroy releases it, so only the
// other client's untouched key is left.
func TestAccKubernetesSecretV1Data_conflictThenForce(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	conflict := regexp.MustCompile(`(?s)Field manager conflict.*conflict\s+with\s+"tf-acc-writer"`)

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
				Config:      testAccKubernetesSecretV1DataConfig_conflict(name, ""),
				ExpectError: conflict,
			},
			{
				Config:      testAccKubernetesSecretV1DataConfig_conflict(name, "force = false"),
				ExpectError: conflict,
			},
			{
				Config: testAccKubernetesSecretV1DataConfig_conflict(name, "force = true"),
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

// SDKv2 has no validator for data keys: the API rejects the key at apply, and nothing is stored.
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

// SDKv2 has no validator for field_manager: the API refuses an apply without a manager, and
// nothing is stored.
func TestAccKubernetesSecretV1Data_invalidEmptyFieldManager(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_emptyFieldManager(name)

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
				ExpectError: regexp.MustCompile(`(?s)fieldManager: Required value`),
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

// A null value inside data: SDKv2 drops the key, the apply succeeds and the next plan is empty.
func TestAccKubernetesSecretV1Data_nullDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_nullDataValue(name)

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
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
				),
			},
		},
	})
}

// data is Required.
func TestAccKubernetesSecretV1Data_missingData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_missingData(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)(Missing required argument.*"data" is required|Missing Configuration for Required Attribute.*data)`),
			},
		},
	})
}

// metadata.name is Required (this schema has no generate_name).
func TestAccKubernetesSecretV1Data_missingName(t *testing.T) {
	config := testAccKubernetesSecretV1DataConfig_missingName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)(Missing required argument.*"name" is required|Missing Configuration for Required Attribute.*name)`),
			},
		},
	})
}

// The metadata block is Required (MinItems 1).
func TestAccKubernetesSecretV1Data_missingMetadata(t *testing.T) {
	config := testAccKubernetesSecretV1DataConfig_missingMetadata()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)(Insufficient metadata blocks|Invalid Block.*metadata must have a configuration value|metadata.*at least 1)`),
			},
		},
	})
}

// The metadata block allows one instance (MaxItems 1).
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
				ExpectError: regexp.MustCompile(`(?s)(Too many metadata blocks|metadata.*at most 1)`),
			},
		},
	})
}

// id cannot be set in a configuration.
func TestAccKubernetesSecretV1Data_configuredID(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_configuredID(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataNotInState,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)(Invalid or unknown key|Invalid Configuration for Read-Only Attribute)`),
			},
		},
	})
}

// SDKv2 declares no importer: terraform import fails, and so does an import block.
func TestAccKubernetesSecretV1Data_importNotSupported(t *testing.T) {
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
			},
			{
				Config:        config,
				ResourceName:  secretV1DataResourceName,
				ImportState:   true,
				ImportStateId: namespace + "/" + name,
				ExpectError:   regexp.MustCompile(`(?i)(doesn't|does not) support import`),
			},
		},
	})
}

func TestAccKubernetesSecretV1Data_importBlockNotSupported(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_importBlock(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"username": "admin"})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?i)(doesn't|does not) support import`),
			},
		},
	})
}

// metadata.name known only at apply, on create and on a replacement.
func TestAccKubernetesSecretV1Data_unknownName(t *testing.T) {
	nameA := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	nameB := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configA := testAccKubernetesSecretV1DataConfig_unknownName(nameA)
	configB := testAccKubernetesSecretV1DataConfig_unknownName(nameB)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, nameA, "tf-acc-kubectl", map[string]string{})
			testAccCreateSecretV1DataFixture(t, namespace, nameB, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{}),
			testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{}),
		),
		Steps: []resource.TestStep{
			{
				Config: configA,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+nameA),
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{"username": "admin"}),
				),
			},
			{
				Config: configB,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+nameB),
					testAccCheckSecretV1DataLive(namespace, nameA, map[string]string{}),
					testAccCheckSecretV1DataLive(namespace, nameB, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// metadata.namespace known only at apply. On update it resolves to the same namespace, but an
// unknown ForceNew value plans a replacement in SDKv2.
func TestAccKubernetesSecretV1Data_unknownNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownNamespace(name, "1")
	configRevised := testAccKubernetesSecretV1DataConfig_unknownNamespace(name, "2")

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
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamespacePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.namespace", namespace),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				Config: configRevised,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamespacePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.namespace", namespace),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// metadata.namespace known only at apply and resolving to another namespace that holds a Secret
// of the same name: the replacement is applied. The old Secret loses Terraform's key and stays;
// the Secret in the new namespace gets it.
func TestAccKubernetesSecretV1Data_unknownNamespaceReplacement(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	otherNamespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataNamespace(t, otherNamespace)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccCreateSecretV1DataFixture(t, otherNamespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
			testAccCheckSecretV1DataLive(otherNamespace, name, map[string]string{}),
		),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1DataConfig_unknownNamespaceValue(name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1DataConfig_unknownNamespaceValue(name, otherNamespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataNamespacePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", otherNamespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1DataResourceName, "metadata.0.namespace", otherNamespace),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
					testAccCheckSecretV1DataLive(otherNamespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(otherNamespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
				),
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

// One data value known only at apply, on create and on update. There is no plan check on the
// unknown itself: SDKv2 plans the whole data map unknown when one value is (its flatmap cannot
// hold a partly unknown map), the framework plans only that value unknown, so no single path
// holds for both. terraform_data.password.output is unknown in both steps because its input
// changes.
func TestAccKubernetesSecretV1Data_unknownDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownDataValue(name, "s3cr3t")
	configUpdated := testAccKubernetesSecretV1DataConfig_unknownDataValue(name, "changed")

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
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "s3cr3t"}),
				),
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "password": "changed"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"password": knownvalue.StringExact("changed"),
					})),
				},
			},
		},
	})
}

// field_manager (Optional with a Default) known only at apply, on create and on update.
func TestAccKubernetesSecretV1Data_unknownFieldManager(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownFieldManager(name, "tf-acc-fm-a")
	configUpdated := testAccKubernetesSecretV1DataConfig_unknownFieldManager(name, "tf-acc-fm-b")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// tf-acc-fm-a still shares username (same value) after destroy releases tf-acc-fm-b, the
		// manager configured last. Releasing tf-acc-fm-a instead leaves the same bytes, so the
		// owners are checked too.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
			testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-fm-a", metav1.ManagedFieldsOperationApply, "username"),
			testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "tf-acc-fm-b"),
		),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, tfjsonpath.New("field_manager")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tf-acc-fm-a"),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-fm-a", metav1.ManagedFieldsOperationApply, "username"),
				),
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, tfjsonpath.New("field_manager")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "tf-acc-fm-b"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-fm-b", metav1.ManagedFieldsOperationApply, "username"),
				),
			},
		},
	})
}

// force known only at apply, on create and on update.
func TestAccKubernetesSecretV1Data_unknownForce(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_unknownForce(name, true)
	configUpdated := testAccKubernetesSecretV1DataConfig_unknownForce(name, false)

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
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataForcePath),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(true)),
				},
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1DataResourceName, secretV1DataForcePath),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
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
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("Secret %s/%s data is %q, want %q", namespace, name, got, want)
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
		if err := json.Unmarshal(entry.FieldsV1.Raw, &fields); err != nil {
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
// equals *want, proving no server-side mutation occurred.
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
		if !reflect.DeepEqual(got, c.want) {
			resp.Error = fmt.Errorf("%s prior data is %q, want %q", secretV1DataResourceName, got, c.want)
		}
		return
	}
	resp.Error = fmt.Errorf("%s is not in the plan", secretV1DataResourceName)
}

// testAccSecretV1DataEmptyConfig is a provider configuration with every argument unset and every
// block absent, as Terraform sends for an empty provider block.
func testAccSecretV1DataEmptyConfig(block *tfprotov6.SchemaBlock) tftypes.Value {
	objectType := block.ValueType().(tftypes.Object)
	values := make(map[string]tftypes.Value, len(objectType.AttributeTypes))
	for _, attr := range block.Attributes {
		values[attr.Name] = tftypes.NewValue(objectType.AttributeTypes[attr.Name], nil)
	}
	for _, nested := range block.BlockTypes {
		blockType := objectType.AttributeTypes[nested.TypeName]
		switch nested.Nesting {
		case tfprotov6.SchemaNestedBlockNestingModeList, tfprotov6.SchemaNestedBlockNestingModeSet:
			values[nested.TypeName] = tftypes.NewValue(blockType, []tftypes.Value{})
		case tfprotov6.SchemaNestedBlockNestingModeMap:
			values[nested.TypeName] = tftypes.NewValue(blockType, map[string]tftypes.Value{})
		default:
			values[nested.TypeName] = tftypes.NewValue(blockType, nil)
		}
	}
	return tftypes.NewValue(objectType, values)
}

// testAccRequireNoSecretV1DataErrors stops the test on any error diagnostic from the provider.
func testAccRequireNoSecretV1DataErrors(t *testing.T, call string, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %s: %s", call, d.Summary, d.Detail)
		}
	}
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

func testAccKubernetesSecretV1DataConfig_requiredForce(name, username string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = %q
  }

  force = true
}
`, name, username)
}

func testAccKubernetesSecretV1DataConfig_requiredForceFalse(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "root"
  }

  force = false
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_all(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = "default"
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
`, name)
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

func testAccKubernetesSecretV1DataConfig_twoKeys(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
    "password" = "s3cr3t"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_twoKeysForce(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
    "password" = "s3cr3t"
  }

  force = true
}
`, name)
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

func testAccKubernetesSecretV1DataConfig_emptyStringValue(name, note string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
    "note"     = %q
  }
}
`, name, note)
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
    "key1" = "value1"
    "key2" = "value2"
  }

  field_manager = "tf-acc-same"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_sameManagerModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "key1" = "one"
    "key3" = "three"
  }

  field_manager = "tf-acc-same"
  force         = true
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_wanted(name, fieldManager string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "wanted" = "desired"
  }

  field_manager = %q
  force         = true
}
`, name, fieldManager)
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

func testAccKubernetesSecretV1DataConfig_emptyFieldManager(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }

  field_manager = ""
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_nullDataValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = null
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_missingData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_missingName() string {
	return `resource "kubernetes_secret_v1_data" "test" {
  metadata {
    namespace = "default"
  }

  data = {
    "username" = "admin"
  }
}
`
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

func testAccKubernetesSecretV1DataConfig_configuredID(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  id = "default/%[1]s"

  metadata {
    name = %[1]q
  }

  data = {
    "username" = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_importBlock(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1_data.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    "username" = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_unknownName(name string) string {
	return fmt.Sprintf(`resource "terraform_data" "name" {
  input = %q
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = terraform_data.name.output
  }

  data = {
    "username" = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_unknownNamespace(name, revision string) string {
	return fmt.Sprintf(`resource "terraform_data" "namespace" {
  input = {
    namespace = "default"
    revision  = %q
  }
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = terraform_data.namespace.output.namespace
  }

  data = {
    "username" = "admin"
  }
}
`, revision, name)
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

func testAccKubernetesSecretV1DataConfig_unknownDataValue(name, password string) string {
	return fmt.Sprintf(`resource "terraform_data" "password" {
  input = %q
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
    "password" = terraform_data.password.output
  }
}
`, password, name)
}

func testAccKubernetesSecretV1DataConfig_unknownFieldManager(name, fieldManager string) string {
	return fmt.Sprintf(`resource "terraform_data" "field_manager" {
  input = %q
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }

  field_manager = terraform_data.field_manager.output
}
`, fieldManager, name)
}

func testAccKubernetesSecretV1DataConfig_unknownForce(name string, force bool) string {
	return fmt.Sprintf(`resource "terraform_data" "force" {
  input = %t
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "username" = "admin"
  }

  force = terraform_data.force.output
}
`, force, name)
}

func testAccKubernetesSecretV1DataConfig_requiredDefaultsWritten(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }

  data = {
    "username" = "admin"
  }

  field_manager = "Terraform"
}
`, name)
}

// forceLine is "", "force = false" or "force = true".
func testAccKubernetesSecretV1DataConfig_conflict(name, forceLine string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "adopted" = "new"
  }

  field_manager = "tf-acc-conflict"
  %s
}
`, name, forceLine)
}

func testAccKubernetesSecretV1DataConfig_unknownNamespaceValue(name, namespace string) string {
	return fmt.Sprintf(`resource "terraform_data" "namespace" {
  input = %q
}

resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = terraform_data.namespace.output
  }

  data = {
    "username" = "admin"
  }
}
`, namespace, name)
}
