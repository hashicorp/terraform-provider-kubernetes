// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Upgrade tests: step 1 applies with a released SDKv2 provider, step 2 plans the same
// configuration with the local provider (PlanOnly: a non-refresh plan against the raw SDKv2
// state, then a refresh plan), or applies it when a one-time update is expected. SDKv2 declares no
// resource identity for this type, so there is no identity to upgrade.

// secretV1DataSDKv2ProviderVersion is the latest release serving kubernetes_secret_v1_data from SDKv2.
const secretV1DataSDKv2ProviderVersion = "3.6.0"

// secretV1DataOlderSDKv2ProviderVersion is an older release users upgrade from.
const secretV1DataOlderSDKv2ProviderVersion = "2.37.1"

// testAccSecretV1DataExternalProvider is the released SDKv2 provider for step 1.
func testAccSecretV1DataExternalProvider(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {
			VersionConstraint: version,
			Source:            "hashicorp/kubernetes",
		},
	}
}

// Required arguments only: metadata.namespace comes from the SDKv2 Default "default". The first
// update after the upgrade changes the same Secret in place under the stored field manager, and
// another manager's key survives it.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_minimal(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"outside": "keep"})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root", "outside": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
					testAccCheckSecretV1DataSameObject(namespace, name),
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

// Every argument in a non-default namespace, with a dotted key, a multi-line value, an empty value
// and a value that looks like base64.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_full(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_all(name, namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataNamespace(t, namespace)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				Check:             resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// data = {}: SDKv2 stores null for it, and plans nothing on the next run. With the usual
// refresh, the upgrade plans nothing either: Read stores what the Secret holds for Terraform, {}.
// Then the first framework apply adds a key; a key another client wrote stays.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_emptyData(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	config := testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_required(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"outside": "keep"})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				// The SDKv2 state this upgrade starts from: null, not the configured {}.
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.Null()),
				},
			},
			{
				// Not PlanOnly: plugin-testing fails a PlanOnly step whose plan without refresh
				// and plan with refresh differ in emptiness, and here only the plan without a
				// refresh still starts from null. This step is what `terraform apply` does after upgrading.
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "outside": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "Terraform", metav1.ManagedFieldsOperationApply, "username"),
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

// data = {} upgraded without a refresh (terraform plan -refresh=false). SDKv2 stored null and its
// legacy type system planned nothing. data is Required and not computed, so Terraform requires a
// framework provider to plan exactly the configured {}, and the framework passes state stored at
// the same schema version (0) through without calling the resource, so nothing can turn the
// stored null into {} before this plan. The result is a one-time in-place update from null to {}
// that does not modify the Secret (same resourceVersion), and the next plan is empty.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_noRefreshEmptyData(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	id := namespace + "/" + name
	config := testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name)
	var beforeRV string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"outside": "keep"})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				Check:             testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.Null()),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataIDPath, knownvalue.StringExact(id)),
					},
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-kubectl", metav1.ManagedFieldsOperationUpdate, "outside"),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
					testAccCheckSecretV1DataSameObject(namespace, name),
					testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

// A null entry next to a real one: SDKv2 drops it from state. The framework must store the
// configured map, so the first plan is a one-time in-place update that adds the null entry to state.
// It does not modify the Secret (same resourceVersion), and the next plan is empty.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_nullDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_nullDataValue(name)
	var beforeRV string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"outside": "keep"})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				Check:             testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
				// The SDKv2 state this upgrade starts from has no password entry.
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
					})),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "outside": "keep"}),
					testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"password": knownvalue.Null(),
					})),
				},
			},
		},
	})
}

// The same upgrade without a refresh plans the same one-time update.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_noRefreshNullDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_nullDataValue(name)
	var beforeRV string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{"outside": "keep"})
		},
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				Check:             testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "outside": "keep"}),
					testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"password": knownvalue.Null(),
					})),
				},
			},
		},
	})
}

// force = true applied and then removed, both with SDKv2, which then stores false. The framework
// plans null for an omitted force, so the first plan is a one-time in-place update from false to
// null. It does not modify the Secret (same resourceVersion).
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_forceRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	configForce := testAccKubernetesSecretV1DataConfig_requiredForce(name)
	configNoForce := testAccKubernetesSecretV1DataConfig_required(name)
	var beforeRV string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            configForce,
			},
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            configNoForce,
				Check:             testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configNoForce,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
					},
				},
				Check: testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Null()),
				},
			},
		},
	})
}

// field_manager and force written with their default values. Then the first framework apply
// changes data and keeps the written defaults.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_defaultsExplicit(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_defaultsExplicit(name, "admin")
	configUpdated := testAccKubernetesSecretV1DataConfig_defaultsExplicit(name, "root")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "field_manager", "Terraform"),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("root"),
					})),
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
		},
	})
}

// The full shape from an older release.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_olderRelease(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_all(name, namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataOlderSDKv2ProviderVersion),
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// No refresh at all (terraform plan -refresh=false after upgrading): the stored namespace
// ("default", from the SDKv2 Default) must not plan a replacement. Then a data change applies
// in place, still without a refresh.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_noRefreshMinimal(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_requiredUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1DataResourceName, "id", namespace+"/"+name),
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "root"}),
				),
			},
		},
	})
}

// data = {} is stored as null by SDKv2, and the Secret is deleted before the upgrade. Read has no
// live data to replace the null with, so it must store {} itself for the refreshed plan to be empty.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_emptyDataDeletedSecret(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_emptyDefaultManager(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
		},
		CheckDestroy: testAccCheckSecretV1DataAbsent(namespace, name),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.Null()),
				},
			},
			{
				// Not PlanOnly: the plan without a refresh still starts from null and is not empty.
				PreConfig: func() {
					testAccDeleteSecretV1DataFixture(t, namespace, name)
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: testAccCheckSecretV1DataAbsent(namespace, name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}
