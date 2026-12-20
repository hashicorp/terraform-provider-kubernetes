// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// kubernetes_labels was served from SDKv2 up to and including sdkv2ProviderVersion (3.6.0).
// It never declared resource identity, so there is no pre-identity (2.37.1) state shape to
// cover separately, and it has no deprecated alias, so there is nothing to move from.

// testAccLabelsMigration applies config under the SDKv2 release, then plans the same config
// under the framework provider and asserts the action. The resource has no importer, so the
// last step re-plans to show the migrated state is stable.
func testAccLabelsMigration(t *testing.T, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc) {
	t.Helper()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: checkDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, action),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// testAccLabelsMigrationNoRefresh is the upgrade as `terraform plan -refresh=false` sees it;
// a refreshing plan rewrites state through Read first and hides it.
//
// SDKv2 stored an unset metadata.namespace as "", which the framework holds as null. Step 2
// is a PlanOnly step directly after the SDKv2 step, and NoRefresh applies to every plan in
// the test case, so both of its plans compare config with the upgraded state itself. Without
// the RequiresReplaceIf exemption on namespace, this plans a replacement, which removes and
// re-applies the labels. Step 3 applies the planned action.
func testAccLabelsMigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc) {
	t.Helper()

	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(labelsAddress, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: checkDestroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.Null()),
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0)

func TestAccKubernetesLabels_UpgradeFromSDKV2_basic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabels_basic(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesLabels_UpgradeFromSDKV2_required(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabelsConfig_required(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesLabels_UpgradeFromSDKV2_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "kube-public"
	config := testAccKubernetesLabelsConfig_namespace(name, namespace, "one")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// SDKv2 state from `namespace = ""` holds "" with no private-state marker, so Read treats it
// as unset and the first plan moves it back to "" in place. That must not replace the
// resource or write to the object, and the next plan must be empty.
func TestAccKubernetesLabels_UpgradeFromSDKV2_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabelsConfig_namespace(name, "", "one")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

// SDKv2 dropped a null element and stored the map without it. The framework keeps it as
// null, so the first framework plan is a one-time in-place update. Update must not write to
// the labelled object, and the next plan must be empty.
func TestAccKubernetesLabels_UpgradeFromSDKV2_nullValue(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabelsConfig_nullValue(name, "null")
	target := &objectVersion{kind: "ConfigMap", name: name, namespace: namespace}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		CheckDestroy: testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"keep", "test1"}, nil),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
				Check:             target.record(),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(labelsAddress, tfjsonpath.New("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"keep":  knownvalue.StringExact("1"),
						"test1": knownvalue.Null(),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					target.unchanged(),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test1"),
				),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// SDKv2 stored `labels = {}` as null; the framework keeps the configured {}, so the first
// framework plan is a one-time in-place update. Update sends nothing for it.
func TestAccKubernetesLabels_UpgradeFromSDKV2_emptyLabels(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabels_empty(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, nil, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

func TestAccKubernetesLabels_UpgradeFromSDKV2_complete(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabelsConfig_complete(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccLabelsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// After the upgrade, an edit must reach the API through the framework Update, and a label
// another client owns must survive it.
func TestAccKubernetesLabels_UpgradeFromSDKV2_update(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	unmanaged := map[string]string{"example.kubernetes.io/owner": "someone-else"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, unmanaged)
		},
		CheckDestroy: testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2", "test3"}, unmanaged),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            testAccKubernetesLabels_basic(name),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccKubernetesLabels_modified(name),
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
					testAccCheckConfigMapLabel(name, namespace, "test3", "three"),
					testAccCheckConfigMapLabelAbsent(name, namespace, "test2"),
					testAccCheckConfigMapLabel(name, namespace, "example.kubernetes.io/owner", "someone-else"),
				),
			},
		},
	})
}

// SDKv2 Read warns and keeps state when the labelled object is gone. After the upgrade the
// framework Read must do the same, so the plan stays empty rather than planning a create.
func TestAccKubernetesLabels_UpgradeFromSDKV2_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabels_basic(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		CheckDestroy: testAccCheckConfigMapLabelsDestroy(name, namespace, nil, nil),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			// Delete in this step's PreConfig, not in the SDKv2 step's Check, so the 404 is
			// seen by the framework Read rather than the SDKv2 one.
			{
				PreConfig: func() {
					deleteConfigMapOutOfBand(t, name, namespace)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0), planned with -refresh=false

func TestAccKubernetesLabels_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesLabels_basic(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMapWithLabels(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccLabelsMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

// With metadata.namespace set, SDKv2 and the framework store the same value, so even a
// non-refreshing plan is empty.
func TestAccKubernetesLabels_UpgradeFromSDKV2NoRefresh_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "kube-public"
	config := testAccKubernetesLabelsConfig_namespace(name, namespace, "one")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMapWithLabels(t, name, namespace, nil)
		},
		CheckDestroy: testAccCheckConfigMapLabelsDestroy(name, namespace, []string{"test1"}, nil),
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(labelsAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}
