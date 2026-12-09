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
// state, then a refresh plan). The resource has no generate_name and SDKv2 declares no resource
// identity, so there is no generate_name shape and no pre-identity (2.37.1) requirement; one
// shape is still upgraded from 2.37.1 because it is a listed upgrade source.

// secretV1DataSDKv2ProviderVersion is the latest release serving kubernetes_secret_v1_data from SDKv2.
const secretV1DataSDKv2ProviderVersion = "3.5.0"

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

// Required arguments only: metadata.namespace comes from the SDKv2 Default "default".
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_minimal(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)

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
		},
	})
}

// Every argument, a dotted key, a multi-line value, an empty value and a value that looks like base64.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_full(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_all(name)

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
		},
	})
}

// data = {}: SDKv2 stores null for it, and plans nothing on the next run. With the usual
// refresh, the upgrade plans nothing either: Read stores what the Secret holds for Terraform, {}.
// (Without a refresh the framework cannot plan nothing: see _noRefreshEmptyData.) Then the first
// framework apply adds a key; a key another client wrote stays.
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
				// and plan with refresh differ in emptiness, and here they must differ after the
				// switch. This step is what `terraform apply` does after upgrading.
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
// stored null into {} before this plan. The result is a one-time in-place update from null to {}:
// it sends no PATCH (the Secret's resourceVersion is unchanged and it keeps only the other
// client's key), and the next plan is empty. This matches kubernetes_config_map_v1 at schema
// version 0.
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

// data = { key = null }: SDKv2 drops the null element and never stores it. The framework must
// store the configured map, so the first plan after upgrading is a one-time in-place update that
// adds the null element to state. Update sends nothing for it, so the Secret is not modified
// (its resourceVersion is unchanged), and the next plan is empty.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_nullDataValue(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_nullDataValue(name)
	var beforeRV string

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
				Check:             testAccCaptureSecretV1DataResourceVersion(namespace, name, &beforeRV),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"outside": "keep"}),
					testAccCheckSecretV1DataNoOwnedKeys(namespace, name, "Terraform"),
					testAccCheckSecretV1DataSameObject(namespace, name),
					testAccCheckSecretV1DataResourceVersion(namespace, name, &beforeRV),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.Null(),
					})),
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

// An existing Secret with a key Terraform adopted and one it never configured (filtered out of
// the SDKv2 state).
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_existingKeys(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_requiredForce(name, "admin")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{
				"username": "admin",
				"extra":    "keep",
			})
		},
		// username is still co-owned by the create-time entry (same value), so it stays.
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin", "extra": "keep"}),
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
		},
	})
}

// A key kept in the SDKv2 state only because the configured field manager name owns it (it was
// written at create time under that name) while data = {}. SDKv2 never settles on this shape: it
// plans data back to {} after its own apply. The upgrade plans the same in-place update (only
// data.extra removed), never a replacement. Applying it with the framework releases nothing the
// create-time entry owns: extra stays on the Secret, and the next refreshed plan is the same
// update again, as with SDKv2.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_managerOwnedKey(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_managerOwnedKey(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-up-own", map[string]string{"extra": "keep"})
			testAccMarkSecretV1DataFixture(t, namespace, name)
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"extra": "keep"}),
			testAccCheckSecretV1DataSameObject(namespace, name),
		),
		Steps: []resource.TestStep{
			{
				ExternalProviders:  testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:             config,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionCreate),
					},
					// SDKv2 reads the manager-owned key back into state, so its own next plan
					// is an in-place update of data back to {}.
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"extra": "keep"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"extra": "keep"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
				},
			},
			{
				// The framework applies the update. Only the refreshed plan afterwards is
				// checked: SDKv2 reads extra back into state at the end of its apply, while the
				// framework must store the planned {}, so the plan without a refresh differs.
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"extra": "keep"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"extra": "keep"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"extra": "keep"}),
					testAccCheckSecretV1DataOwner(namespace, name, "tf-acc-up-own", metav1.ManagedFieldsOperationUpdate, "extra"),
					testAccCheckSecretV1DataSameObject(namespace, name),
				),
			},
		},
	})
}

// A stored ID whose namespace is not "default": the upgrade must read the Secret in the stored
// namespace. Another client changes the managed value there after the SDKv2 apply, and a Secret
// of the same name in "default" holds a decoy value: the refreshed plan must start from the
// changed value, which only a Read in the stored namespace can find (Read keeps the prior state
// when the Secret is not found, so an empty plan alone would not show where it looked).
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_otherNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1DataConfig_namespace(name, namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataNamespace(t, namespace)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-kubectl", map[string]string{})
			testAccCreateSecretV1DataFixture(t, "default", name, "Terraform", map[string]string{"username": "decoy"})
		},
		// The other client took username, so destroy has nothing of Terraform's to release; the
		// decoy in "default" is never touched.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "changed"}),
			testAccCheckSecretV1DataLive("default", name, map[string]string{"username": "decoy"}),
		),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-other", map[string]string{"username": "changed"})
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1DataPriorData(map[string]string{"username": "changed"}),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
							"username": knownvalue.StringExact("admin"),
						})),
					},
				},
			},
		},
	})
}

// The full shape from an older release.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_olderRelease(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_all(name)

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

// The same without a refresh for the full shape (explicit namespace, custom field manager,
// force), then an update that changes data and force.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_noRefreshFull(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_all(name)
	configUpdated := testAccKubernetesSecretV1DataConfig_allUpdated(name)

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
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataForcePath, knownvalue.Bool(false)),
				},
			},
		},
	})
}

// The Secret is deleted outside Terraform after the SDKv2 apply. Read only warns and keeps the
// state (SDKv2 behaviour), so the upgrade plans nothing; destroy then finds nothing to patch.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_disappeared(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_required(name)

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
			},
			{
				PreConfig: func() {
					testAccDeleteSecretV1DataFixture(t, namespace, name)
				},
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

// After the upgrade, the first update with the local provider: the dangerous step. It is an
// in-place apply under the stored field manager (id stays known in the plan, the Secret is the
// same object), and the foreign key on the Secret survives.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_thenUpdate(t *testing.T) {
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

// After the SDKv2 apply, another server-side apply under the resource's own field manager adds an
// unconfigured key (the same Apply entry now owns it). The plan without a refresh is empty; the
// refresh reads the key back, so the plan removes it in place. The framework apply releases it,
// and with a single entry for that manager the next plan is empty.
func TestAccKubernetesSecretV1Data_UpgradeFromSDKV2_sameManagerDrift(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesSecretV1DataConfig_sameManagerDrift(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateSecretV1DataFixture(t, namespace, name, "tf-acc-fixture", map[string]string{"foreign": "outside"})
		},
		CheckDestroy: testAccCheckSecretV1DataLive(namespace, name, map[string]string{"foreign": "outside"}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSecretV1DataExternalProvider(secretV1DataSDKv2ProviderVersion),
				Config:            config,
			},
			{
				PreConfig: func() {
					testAccApplySecretV1DataFixture(t, namespace, name, "tf-acc-up-drift", map[string]string{
						"keep":  "configured",
						"extra": "drift",
					})
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
							"keep": knownvalue.StringExact("configured"),
						})),
					},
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
					testAccCheckSecretV1DataLive(namespace, name, map[string]string{"keep": "configured", "foreign": "outside"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1DataResourceName, secretV1DataPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"keep": knownvalue.StringExact("configured"),
					})),
				},
			},
		},
	})
}

func testAccKubernetesSecretV1DataConfig_sameManagerDrift(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name = %q
  }

  data = {
    "keep" = "configured"
  }

  field_manager = "tf-acc-up-drift"
}
`, name)
}

func testAccKubernetesSecretV1DataConfig_managerOwnedKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1_data" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }

  data = {}

  field_manager = "tf-acc-up-own"
}
`, name)
}
