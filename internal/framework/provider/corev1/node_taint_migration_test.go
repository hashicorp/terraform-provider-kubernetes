// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	v1 "k8s.io/api/core/v1"
)

// kubernetes_node_taint was served from SDKv2 up to and including
// nodeTaintSDKv2ProviderVersion. It never declared resource identity, so there is no
// pre-identity (2.37.1) state shape to cover separately, it has no importer, and it has no
// deprecated alias, so there is nothing to move from.
const nodeTaintSDKv2ProviderVersion = "3.6.0"

var nodeTaintSDKv2ExternalProviders = map[string]resource.ExternalProvider{
	"kubernetes": {
		VersionConstraint: nodeTaintSDKv2ProviderVersion,
		Source:            "hashicorp/kubernetes",
	},
}

// testAccNodeTaintMigration applies config under the SDKv2 release, then plans the same
// config under the framework provider and asserts the action and the live taints. The
// resource has no importer, so the last step re-plans to show the migrated state is stable.
//
// The framework steps use the muxed server: the configs read the node name from the SDKv2
// kubernetes_nodes data source, as the SDKv2 tests did.
func testAccNodeTaintMigration(t *testing.T, config string, preCheck func()) {
	t.Helper()

	resource.Test(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionNoop),
					},
				},
				Check: testAccKubernetesNodeTaintExists(nodeTaintAddress),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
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

// testAccNodeTaintMigrationNoRefresh is the upgrade as `terraform plan -refresh=false` sees
// it; a refreshing plan rewrites state through Read first and hides any difference between
// the SDKv2 state and the framework schema. Step 2 is a PlanOnly step directly after the
// SDKv2 step, and NoRefresh applies to every plan in the test case, so both of its plans
// compare config with the upgraded state itself.
func testAccNodeTaintMigrationNoRefresh(t *testing.T, config string, preCheck func()) {
	t.Helper()

	expectNoop := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionNoop),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: testAccKubernetesNodeTaintDestroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectNoop,
					PostApplyPostRefresh: expectNoop,
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0)

func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_basic(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_basic()
	preCheck := func() { testAccPreCheck(t) }
	testAccNodeTaintMigration(t, config, preCheck)
}

func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_multipleBasic(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_multipleBasic()
	preCheck := func() { testAccPreCheck(t) }
	testAccNodeTaintMigration(t, config, preCheck)
}

// Only the required arguments: field_manager takes its default and force stays unset.
func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_required(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_required()
	preCheck := func() {
		testAccPreCheck(t)
		testAccNodeTaintTakeOwnership(t, testAccFirstNodeName(t), nodeTaintDefaultFieldManager)
	}
	testAccNodeTaintMigration(t, config, preCheck)
}

// After the upgrade, an edit must reach the node through the framework Update.
func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_update(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            testAccKubernetesNodeTaintConfig_multipleBasic(),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesNodeTaintConfig_updateTaint(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(nodeTaintAddress),
					testAccCheckNodeTaintLive(nodeTaintAddress, taintKey+"-1", taintValue, "NoSchedule"),
					testAccCheckNodeTaintLive(nodeTaintAddress, taintKey+"-2", taintValue, "NoSchedule"),
					testAccCheckNodeTaintLive(nodeTaintAddress, taintKey+"-3", taintValue, taintEffect),
				),
			},
		},
	})
}

// Read after the upgrade: once the node has no taints, the framework Read removes the
// resource from state, as SDKv2 did, and the plan creates it again.
func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_taintsRemovedOutOfBand(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_basic()

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            config,
			},
			// Remove the taints in this step's PreConfig, not in the SDKv2 step's Check:
			// there the SDKv2 provider could refresh the resource out of state first.
			{
				PreConfig: func() {
					testAccNodeTaintApplyOutOfBand(t, testAccFirstNodeName(t), outOfBandFieldManager, []v1.Taint{})
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionCreate),
					},
				},
				Check: testAccKubernetesNodeTaintExists(nodeTaintAddress),
			},
		},
	})
}

// SDKv2 stored force=false once force was removed from a configuration that had set it. The
// framework must plan that state as unchanged, not as false -> null.
func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2_forceRemoved(t *testing.T) {
	testAccNodeTaintMigrationForceRemoved(t, false)
}

func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2NoRefresh_forceRemoved(t *testing.T) {
	testAccNodeTaintMigrationForceRemoved(t, true)
}

func testAccNodeTaintMigrationForceRemoved(t *testing.T, noRefresh bool) {
	t.Helper()

	var cliOptions *resource.AdditionalCLIOptions
	if noRefresh {
		cliOptions = &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:             func() { testAccPreCheck(t) },
		CheckDestroy:         testAccKubernetesNodeTaintDestroy,
		AdditionalCLIOptions: cliOptions,
		Steps: []resource.TestStep{
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            testAccKubernetesNodeTaintConfig_basicUpdated(),
			},
			{
				ExternalProviders: nodeTaintSDKv2ExternalProviders,
				Config:            testAccKubernetesNodeTaintConfig_basicUpdatedOmitForce(),
				Check:             resource.TestCheckResourceAttr(nodeTaintAddress, "force", "false"),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesNodeTaintConfig_basicUpdatedOmitForce(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(nodeTaintAddress),
					resource.TestCheckResourceAttr(nodeTaintAddress, "force", "false"),
				),
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0), planned with -refresh=false

func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_basic()
	preCheck := func() { testAccPreCheck(t) }
	testAccNodeTaintMigrationNoRefresh(t, config, preCheck)
}

func TestAccKubernetesResourceNodeTaint_UpgradeFromSDKV2NoRefresh_required(t *testing.T) {
	config := testAccKubernetesNodeTaintConfig_required()
	preCheck := func() {
		testAccPreCheck(t)
		testAccNodeTaintTakeOwnership(t, testAccFirstNodeName(t), nodeTaintDefaultFieldManager)
	}
	testAccNodeTaintMigrationNoRefresh(t, config, preCheck)
}
