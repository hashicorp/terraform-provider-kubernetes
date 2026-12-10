// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// Migration tests: state written by SDKv2 releases of kubernetes_config_map_v1_data must plan
// clean under the Framework resource, or, for shapes SDKv2 could not store faithfully, plan a
// one-time in-place update that writes nothing to the ConfigMap. The live object's
// resource_version, read through the kubernetes_config_map_v1 data source, must not change.
// The configs read the data source with depends_on, and the mux factories serve it.

// configMapV1DataOldProviderVersion is an older SDKv2 release users may still upgrade from.
const configMapV1DataOldProviderVersion = "2.37.1"

// testAccConfigMapV1DataMigration applies config with an SDKv2 release, then plans and applies
// the same config with the Framework resource, expecting action first and an empty plan after.
func testAccConfigMapV1DataMigration(t *testing.T, sdkv2Version, namespace, name, config string, action plancheck.ResourceActionType, extraSteps ...resource.TestStep) {
	t.Helper()

	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	steps := []resource.TestStep{
		{
			ExternalProviders: map[string]resource.ExternalProvider{
				"kubernetes": {VersionConstraint: sdkv2Version, Source: "hashicorp/kubernetes"},
			},
			Config: config,
			ConfigStateChecks: []statecheck.StateCheck{
				sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
			},
		},
		{
			ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
			Config:                   config,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, action)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
			},
		},
	}
	steps = append(steps, extraSteps...)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		CheckDestroy: testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps:        steps,
	})
}

// testAccConfigMapV1DataMigrationNoRefresh plans and applies with -refresh=false straight after
// the upgrade, so the Framework sees raw SDKv2 state instead of state Read has normalised. The
// plan-only step shows the action; the apply step proves it converges without writing.
func testAccConfigMapV1DataMigrationNoRefresh(t *testing.T, namespace, name, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, action)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		CheckDestroy: testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             expectAction,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
			},
		},
	})
}

// The common shape upgrades cleanly, and the first post-upgrade change updates in place.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_basic(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnly(name)
	testAccConfigMapV1DataMigration(t, configMapSDKv2ProviderVersion, namespace, name, config, plancheck.ResourceActionNoop,
		resource.TestStep{
			ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
			Config:                   testAccConfigMapV1DataConfig_nameOnlyUpdated(name),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "2"}),
				testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
			),
		},
	)
}

func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnly(name)
	testAccConfigMapV1DataMigrationNoRefresh(t, namespace, name, config, plancheck.ResourceActionNoop)
}

// SDKv2 stored data = {} as null. Refresh turns it into {}; without refresh the null
// is visible and plans a one-time update.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_emptyData(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_empty(name)
	testAccConfigMapV1DataMigration(t, configMapSDKv2ProviderVersion, namespace, name, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2NoRefresh_emptyData(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_empty(name)
	testAccConfigMapV1DataMigrationNoRefresh(t, namespace, name, config, plancheck.ResourceActionUpdate)
}

func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_emptyDataDeletedConfigMap(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_emptyWithoutLive(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		CheckDestroy: testAccCheckConfigMapV1DataDestroy(namespace, name, nil),
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: config,
			},
			{
				PreConfig:                func() { testAccConfigMapV1DataDeleteConfigMap(t, namespace, name) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionNoop)},
				},
			},
		},
	})
}

// SDKv2 dropped a `key = null` element from state. The Framework must store it as null,
// so the first plan is an update in both modes.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_nullValue(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nullValue(name)
	testAccConfigMapV1DataMigration(t, configMapSDKv2ProviderVersion, namespace, name, config, plancheck.ResourceActionUpdate)
}

func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2NoRefresh_nullValue(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nullValue(name)
	testAccConfigMapV1DataMigrationNoRefresh(t, namespace, name, config, plancheck.ResourceActionUpdate)
}

// Every optional attribute set, in a non-default namespace.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_complete(t *testing.T) {
	namespace := testAccConfigMapV1DataName()
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_complete(namespace, name)
	testAccConfigMapV1DataMigration(t, configMapSDKv2ProviderVersion, namespace, name, config, plancheck.ResourceActionNoop)
}

// Explicit force = false upgrades cleanly in both refresh and -refresh=false modes.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_forceFalse(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnlyForceFalse(name)
	testAccConfigMapV1DataMigration(t, configMapSDKv2ProviderVersion, namespace, name, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2NoRefresh_forceFalse(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnlyForceFalse(name)
	testAccConfigMapV1DataMigrationNoRefresh(t, namespace, name, config, plancheck.ResourceActionNoop)
}

// State written by an older SDKv2 release upgrades cleanly.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_oldRelease(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnly(name)
	testAccConfigMapV1DataMigration(t, configMapV1DataOldProviderVersion, namespace, name, config, plancheck.ResourceActionNoop)
}

// Keys another manager owns stay out of state after the upgrade and survive destroy.
func TestAccKubernetesConfigMapV1Data_UpgradeFromSDKV2_externalKeys(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	config := testAccConfigMapV1DataConfig_nameOnly(name)
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
			testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"external": "E"}, false)
		},
		CheckDestroy: testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"external": "E"}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionNoop)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("1"),
					})),
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1", "external": "E"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
				),
			},
		},
	})
}
