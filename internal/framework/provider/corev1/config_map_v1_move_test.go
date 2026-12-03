// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// MoveState tests: moving state from the deprecated kubernetes_config_map alias, which
// stays on SDKv2, to kubernetes_config_map_v1. Cross-type moved blocks need Terraform 1.8+.
//
// Configs come from config_map_v1_resource_test.go and config_map_v1_migration_test.go so both
// families describe the same shapes.

// configMapAliasResourceName is the deprecated type's address before a move.
const configMapAliasResourceName = "kubernetes_config_map.test"

// testAccConfigMapMoveStateSource rewrites a kubernetes_config_map_v1 config to the
// deprecated alias for the step that runs under the released SDKv2 provider.
func testAccConfigMapMoveStateSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_config_map_v1"`, `"kubernetes_config_map"`)
}

// testAccConfigMapMoveStateTarget appends the moved block. Apart from that and the type
// name the two configs are identical, so a non-empty plan can only come from the move.
func testAccConfigMapMoveStateTarget(config string) string {
	return config + `
moved {
  from = kubernetes_config_map.test
  to   = kubernetes_config_map_v1.test
}
`
}

func testAccConfigMapMoveState(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccConfigMapMoveStateWithPlanCheck(t, sdkv2Version, config, plancheck.ExpectEmptyPlan())
}

// testAccConfigMapMoveStateExpectingUpdate is testAccConfigMapMoveState for shapes SDKv2 stored
// as null where the config says {}: the move plans an in-place update, never a replacement,
// and converges after one apply.
func testAccConfigMapMoveStateExpectingUpdate(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccConfigMapMoveStateWithPlanCheck(t, sdkv2Version, config,
		plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate))
}

func testAccConfigMapMoveStateWithPlanCheck(t *testing.T, sdkv2Version, config string, preApply plancheck.PlanCheck) {
	t.Helper()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: sdkv2Version, Source: "hashicorp/kubernetes"},
				},
				Config: testAccConfigMapMoveStateSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccConfigMapMoveStateTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{preApply},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccConfigMapV1_MoveStateFromUnversioned_basic(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_noData(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_noData(name)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

// A server-assigned name must survive the move; if it were dropped the plan would replace.
func TestAccConfigMapV1_MoveStateFromUnversioned_generateName(t *testing.T) {
	prefix := "tf-migration-test-gen-"
	config := testAccConfigMapV1Config_generatedName(prefix)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_binaryData(t *testing.T) {
	prefix := "tf-migration-test-gen-"
	dir := testAccConfigMapFixtureDir(t)
	config := testAccConfigMapV1Config_binaryData2(prefix, dir)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_immutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_completeName(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_completeName(name)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeGenerateName(prefix)
	testAccConfigMapMoveState(t, configMapSDKv2ProviderVersion, config)
}

// The move builds state from the deprecated type's raw JSON, a different path from the
// in-place upgrade, so the {} versus null reconciliation is covered for it separately.
func TestAccConfigMapV1_MoveStateFromUnversioned_emptyMaps(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMaps(name, false)
	testAccConfigMapMoveStateExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_MoveStateFromUnversioned_emptyMapsImmutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMaps(name, true)
	testAccConfigMapMoveStateExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// testAccConfigMapMoveStateAfterRefresh is testAccConfigMapMigrationAfterRefresh for the
// moved block: the deprecated type's state is refreshed by SDKv2, so its empty maps are {}
// when MoveState copies them across. Step 2 is the same no-op SDKv2 apply.
func testAccConfigMapMoveStateAfterRefresh(t *testing.T, config string, preApply plancheck.PlanCheck) {
	t.Helper()

	sdkv2 := map[string]resource.ExternalProvider{
		"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
	}
	aliasUIDPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sourceConfig := testAccConfigMapMoveStateSource(config)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2,
				Config:            sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapAliasResourceName, aliasUIDPath),
				},
			},
			{
				ExternalProviders: sdkv2,
				Config:            sourceConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccConfigMapMoveStateTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{preApply},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
		},
	})
}

func TestAccConfigMapV1_MoveStateFromUnversionedRefreshed_noData(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_noData(name)
	update := plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate)
	testAccConfigMapMoveStateAfterRefresh(t, config, update)
}

func TestAccConfigMapV1_MoveStateFromUnversionedRefreshed_immutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	update := plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate)
	testAccConfigMapMoveStateAfterRefresh(t, config, update)
}

// After moving a generate_name object, an update must keep id and metadata.name known in
// the plan, and must not replace the object.
func TestAccConfigMapV1_MoveStateFromUnversioned_generateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeGenerateName(prefix)
	sourceConfig := testAccConfigMapMoveStateSource(config)
	targetConfig := testAccConfigMapMoveStateTarget(config)
	updatedConfig := testAccConfigMapV1Config_completeGenerateNameUpdated(prefix)
	nameMatchesPrefix := knownvalue.StringRegexp(regexp.MustCompile("^" + prefix))
	idMatchesPrefix := knownvalue.StringRegexp(regexp.MustCompile("^default/" + prefix))
	namePath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapAliasResourceName, configMapUIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("id"), idMatchesPrefix),
						plancheck.ExpectKnownValue(configMapResourceName, namePath, nameMatchesPrefix),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.environment", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "updated"),
				),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				ResourceName:             configMapResourceName,
				ImportState:              true,
				ImportStateVerify:        true,
			},
		},
	})
}

// MoveState rebuilds the identity from the moved state rather than copying the source's.
// Identity is visible in state only from Terraform 1.12.
func TestAccConfigMapV1_MoveStateFromUnversioned_identity(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	sourceConfig := testAccConfigMapMoveStateSource(config)
	targetConfig := testAccConfigMapMoveStateTarget(config)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: sourceConfig,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(configMapResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact("default"),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ConfigMap"),
					}),
				},
			},
		},
	})
}

// Metadata another controller wrote to the unmanaged map must survive the move and the first
// update after it; see TestAccConfigMapV1_UpgradeFromSDKV2_ignoredMetadataSurvivesUpdate.
func TestAccConfigMapV1_MoveStateFromUnversioned_ignoredMetadataSurvivesUpdate(t *testing.T) {
	for _, tc := range []struct{ ignored, managed string }{
		{ignored: "annotations", managed: "labels"},
		{ignored: "labels", managed: "annotations"},
	} {
		t.Run(tc.ignored, func(t *testing.T) {
			name := testAccConfigMapMigrationName()
			beforeConfig := testAccConfigMapV1Config_managedMetadata(name, tc.managed, "before")
			afterConfig := testAccConfigMapV1Config_managedMetadata(name, tc.managed, "after")
			sourceConfig := testAccConfigMapMoveStateSource(beforeConfig)
			targetConfig := testAccConfigMapMoveStateTarget(beforeConfig)
			sameUID := statecheck.CompareValue(compare.ValuesSame())

			resource.ParallelTest(t, resource.TestCase{
				PreCheck: func() { testAccPreCheck(t) },
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_8_0),
				},
				CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
				Steps: []resource.TestStep{
					{
						ExternalProviders: map[string]resource.ExternalProvider{
							"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
						},
						Config: sourceConfig,
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(configMapAliasResourceName, configMapUIDPath),
						},
					},
					{
						// Another controller writes to the unmanaged map before the move.
						PreConfig:                func() { testAccInjectIgnoredConfigMapMetadata(t, name, tc.ignored) },
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   targetConfig,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
						},
						Check: testAccCheckIgnoredConfigMapMetadata(name, tc.ignored),
					},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   afterConfig,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate)},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(configMapResourceName, "metadata.0."+tc.managed+".managed", "after"),
							testAccCheckIgnoredConfigMapMetadata(name, tc.ignored),
						),
					},
				},
			})
		})
	}
}

func TestAccConfigMapV1_MoveStateFromUnversionedPreIdentity_basic(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMoveState(t, configMapPreIdentityProviderVersion, config)
}
