// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	storagev1api "k8s.io/api/storage/v1"
)

// Migration tests: state written by a released SDKv2 provider, planned by this build under
// the same type name, with byte-identical configuration in both steps.

// csiDriverSDKv2ProviderVersion is the last release that served kubernetes_csi_driver_v1
// from SDKv2.
const csiDriverSDKv2ProviderVersion = "3.6.0"

// csiDriverPreIdentityProviderVersion predates resource identity (2.38.0). The CSI driver
// never had an identity under SDKv2, so state from every release reaches UpgradeIdentity;
// this version also exercises state that has no identity block at all.
const csiDriverPreIdentityProviderVersion = "2.37.1"

func testAccSDKv2Provider(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {Source: "hashicorp/kubernetes", VersionConstraint: version},
	}
}

// csiDriverUpgradedStateChecks asserts what this build adds to state the SDKv2 provider
// wrote: the identity, with the name compared against state so a server-generated name
// works, and fs_group_policy, which old state lacks and Read must fill in from the API.
func csiDriverUpgradedStateChecks() []statecheck.StateCheck {
	return []statecheck.StateCheck{
		statecheck.ExpectIdentityValue(csiDriverResourceName, tfjsonpath.New("kind"), knownvalue.StringExact("CSIDriver")),
		statecheck.ExpectIdentityValue(csiDriverResourceName, tfjsonpath.New("api_version"), knownvalue.StringExact("storage.k8s.io/v1")),
		statecheck.ExpectIdentityValueMatchesStateAtPath(csiDriverResourceName,
			tfjsonpath.New("name"), tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")),
		statecheck.ExpectKnownValue(csiDriverResourceName,
			tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("fs_group_policy"),
			knownvalue.StringExact("ReadWriteOnceWithFSType")),
	}
}

// testAccCSIDriverV1UpgradeFrom applies config under the given SDKv2 release, then plans it
// under this build and checks the first plan with firstPlan. The driver must keep its UID,
// and an import afterwards must reproduce the upgraded state.
//
// sdkv2Drifts marks configurations SDKv2 itself never settles on, so its own post-apply
// plan is expected to be non-empty.
func testAccCSIDriverV1UpgradeFrom(t *testing.T, sdkv2Version, config string, sdkv2Drifts bool, firstPlan plancheck.PlanCheck) {
	t.Helper()
	var before, after storagev1api.CSIDriver
	importStep := testAccCSIDriverV1ImportStep()
	importStep.ProtoV6ProviderFactories = testAccMuxProtoV6ProviderFactories

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		// Identity is only exchanged with Terraform 1.12 and later, and it is what this
		// upgrade changes.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		CheckDestroy: testAccCheckCSIDriverV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders:  testAccSDKv2Provider(sdkv2Version),
				Config:             config,
				Check:              testAccCheckCSIDriverV1Exists(csiDriverResourceName, &before),
				ExpectNonEmptyPlan: sdkv2Drifts,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{firstPlan},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: csiDriverUpgradedStateChecks(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCSIDriverV1Exists(csiDriverResourceName, &after),
					testAccCheckCSIDriverV1Recreated(&before, &after, false),
				),
			},
			importStep,
		},
	})
}

func TestAccCSIDriverV1_UpgradeFromSDKV2_basicName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverSDKv2ProviderVersion,
		testAccCSIDriverV1Config_basic(acctest.RandomWithPrefix(csiDriverNamePrefix), true),
		false, plancheck.ExpectEmptyPlan())
}

func TestAccCSIDriverV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverSDKv2ProviderVersion,
		testAccCSIDriverV1Config_completeName(acctest.RandomWithPrefix(csiDriverNamePrefix), "one", true),
		false, plancheck.ExpectEmptyPlan())
}

// SDKv2 stores "" for an unset generate_name and the real prefix here; both must upgrade
// without a replacement.
func TestAccCSIDriverV1_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverSDKv2ProviderVersion,
		testAccCSIDriverV1Config_completeGenerateName(csiDriverNamePrefix, "one", true),
		false, plancheck.ExpectEmptyPlan())
}

// SDKv2 plans to remove the API-defaulted volume_lifecycle_modes on every run. After the
// upgrade the attribute is Computed, so the same configuration plans nothing.
func TestAccCSIDriverV1_UpgradeFromSDKV2_apiDefaults(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverSDKv2ProviderVersion,
		testAccCSIDriverV1Config_apiDefaults(acctest.RandomWithPrefix(csiDriverNamePrefix)),
		true, plancheck.ExpectEmptyPlan())
}

// SDKv2 stores null for labels = {} and annotations = {}; the framework can hold the {} the
// configuration asks for, so the first plan is a one-off in-place update, never a replacement.
func TestAccCSIDriverV1_UpgradeFromSDKV2_emptyMaps(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverSDKv2ProviderVersion,
		testAccCSIDriverV1Config_emptyMaps(acctest.RandomWithPrefix(csiDriverNamePrefix)),
		false, plancheck.ExpectResourceAction(csiDriverResourceName, plancheck.ResourceActionUpdate))
}

// State written by SDKv2 has no identity for this type. When the driver is then deleted
// outside Terraform, Read must still set one before removing the resource, or the framework
// fails every plan with "Missing Resource Identity After Read" instead of planning a create.
func TestAccCSIDriverV1_UpgradeFromSDKV2_disappears(t *testing.T) {
	var driver storagev1api.CSIDriver
	name := acctest.RandomWithPrefix(csiDriverNamePrefix)
	config := testAccCSIDriverV1Config_basic(name, true)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckCSIDriverV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccSDKv2Provider(csiDriverSDKv2ProviderVersion),
				Config:            config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCSIDriverV1Exists(csiDriverResourceName, &driver),
					testAccDeleteCSIDriverV1(name),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(csiDriverResourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: testAccCheckCSIDriverV1Exists(csiDriverResourceName, &driver),
			},
		},
	})
}

// The pre-identity tests cover state with no identity at all. Without UpgradeIdentity
// their first plan fails with "Unable to Upgrade Resource Identity".
func TestAccCSIDriverV1_UpgradeFromSDKV2PreIdentity_basicName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverPreIdentityProviderVersion,
		testAccCSIDriverV1Config_basic(acctest.RandomWithPrefix(csiDriverNamePrefix), true),
		false, plancheck.ExpectEmptyPlan())
}

func TestAccCSIDriverV1_UpgradeFromSDKV2PreIdentity_completeName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverPreIdentityProviderVersion,
		testAccCSIDriverV1Config_completeName(acctest.RandomWithPrefix(csiDriverNamePrefix), "one", true),
		false, plancheck.ExpectEmptyPlan())
}

func TestAccCSIDriverV1_UpgradeFromSDKV2PreIdentity_completeGenerateName(t *testing.T) {
	testAccCSIDriverV1UpgradeFrom(t, csiDriverPreIdentityProviderVersion,
		testAccCSIDriverV1Config_completeGenerateName(csiDriverNamePrefix, "one", true),
		false, plancheck.ExpectEmptyPlan())
}
