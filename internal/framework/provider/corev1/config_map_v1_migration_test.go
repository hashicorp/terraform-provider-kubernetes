// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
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
	k8sv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Migration tests: state written by the last SDKv2 release of kubernetes_config_map_v1 must
// plan clean under the Framework resource, with no replacement and no spurious update.
//
// Step 2 refreshes that state through the Framework Read, so these exercise the flattening
// of metadata, data and binary_data and the null-versus-empty handling, not Create. The
// two steps use byte-identical configs, so a non-empty plan can only come from the upgrade.

// configMapSDKv2ProviderVersion is the last release that served kubernetes_config_map_v1 from
// SDKv2, so it is the version users upgrade from. The package's sdkv2ProviderVersion (3.2.1)
// is namespace_v1's equivalent; ConfigMap stayed on SDKv2 for later releases.
const configMapSDKv2ProviderVersion = "3.6.0"

// configMapPreIdentityProviderVersion is the last release whose kubernetes_config_map_v1 and
// kubernetes_config_map state carries no resource identity. ConfigMap gained identity in
// 2.37.0, earlier than most resources, so the package's sdkv2PreIdentityProviderVersion
// (2.37.1) already writes a ConfigMap identity and never reaches the absent-identity path.
const configMapPreIdentityProviderVersion = "2.36.0"

func testAccConfigMapMigrationFrom(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccConfigMapMigrationWithPlanCheck(t, sdkv2Version, config, plancheck.ExpectEmptyPlan())
}

// testAccConfigMapMigrationExpectingUpdate is for shapes SDKv2 could not store faithfully,
// such as an explicitly empty map, which it wrote as null. The first plan after the upgrade
// must be an in-place update, never a replacement, and must converge after one apply.
func testAccConfigMapMigrationExpectingUpdate(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccConfigMapMigrationWithPlanCheck(t, sdkv2Version, config,
		plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate))
}

// testAccConfigMapMigrationWithPlanCheck also asserts that the UID and resource_version do not
// change: any one-time update after an upgrade is state-only, never a write or a replacement.
func testAccConfigMapMigrationWithPlanCheck(t *testing.T, sdkv2Version, config string, preApply plancheck.PlanCheck) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		// Without this a failed run leaks ConfigMaps, and the next run collides on the
		// same names.
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: sdkv2Version, Source: "hashicorp/kubernetes"},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, configMapResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{preApply},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, configMapResourceVersionPath),
				},
			},
		},
	})
}

// configMapResourceVersionPath is metadata.0.resource_version: unchanged across steps means
// Terraform sent no write to the API server.
var configMapResourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")

// testAccConfigMapMigrationIdentity upgrades and asserts the resource identity the framework
// writes, from an identity-era and a pre-identity release.
func testAccConfigMapMigrationIdentity(t *testing.T, sdkv2Version, name, config string) {
	t.Helper()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: sdkv2Version, Source: "hashicorp/kubernetes"},
				},
				Config: config,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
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

// testAccConfigMapMigrationAfterImport imports an existing object with the released SDKv2
// provider, then upgrades. An SDKv2 import stores every unset map as {}; the framework plans a
// one-time {} to null update for them that writes nothing to the API server.
func testAccConfigMapMigrationAfterImport(t *testing.T, name, config string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccCreateConfigMapV1DataOnlyOutOfBand(t, name) },
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, configMapResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, configMapResourceVersionPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
			},
		},
	})
}

// testAccCreateConfigMapV1DataOnlyOutOfBand creates a ConfigMap with only data, so labels,
// annotations and binary_data are unset when it is imported.
func testAccCreateConfigMapV1DataOnlyOutOfBand(t *testing.T, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	obj := &k8sv1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Data:       map[string]string{"one": "first"},
	}
	if _, err := conn.CoreV1().ConfigMaps("default").Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create ConfigMap %q: %v", name, err)
	}
}

func testAccConfigMapMigrationName() string {
	return fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

// testAccConfigMapMigrationAfterRefresh persists a refresh with the released SDKv2 provider
// before upgrading. Real state has almost always been refreshed, and an SDKv2 refresh saves
// every empty map as {} where Create saved null, so an omitted map then plans a one-time
// {} to null update. That update must stay in place, never replace (not even an immutable
// ConfigMap), keep the UID, and converge after one apply.
//
// Step 2 re-applies the unchanged config with SDKv2: a no-op apply still saves the
// refreshed state. A RefreshState step cannot be used, because its follow-up plan runs
// without configuration and plans a destroy.
func testAccConfigMapMigrationAfterRefresh(t *testing.T, config string, preApply plancheck.PlanCheck) {
	t.Helper()

	sdkv2 := map[string]resource.ExternalProvider{
		"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
	}
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2,
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
			{
				ExternalProviders: sdkv2,
				Config:            config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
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

// testAccConfigMapMigrationNoRefresh plans and applies with -refresh=false straight after the
// upgrade, so the Framework sees raw SDKv2 state instead of state Read has already normalised.
// SDKv2 stored an unset generate_name as "", which the Framework holds as null: a ConfigMap
// configured with name plans a one-time in-place update, never a replacement. The UID and
// resource_version must not change, which proves the update rewrote nothing on the API server.
func testAccConfigMapMigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType) {
	t.Helper()

	uidPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	resourceVersionPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapResourceName, action)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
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
					sameUID.AddStateValue(configMapResourceName, uidPath),
					sameResourceVersion.AddStateValue(configMapResourceName, resourceVersionPath),
				},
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
					sameUID.AddStateValue(configMapResourceName, uidPath),
					sameResourceVersion.AddStateValue(configMapResourceName, resourceVersionPath),
				},
			},
		},
	})
}

// -refresh=false straight after the upgrade, configured with name: the one-time
// generate_name "" to null update.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

// With generate_name set, SDKv2 stored the real prefix, so there is nothing to normalise.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_generatedName(prefix)
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionNoop)
}

// The same update on an immutable ConfigMap must stay in place: generate_name is metadata,
// which ModifyPlan never treats as a change requiring replacement.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_immutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

// Explicit {} maps on an immutable ConfigMap, planned against raw SDKv2 state (null maps,
// generate_name ""). ModifyPlan treats null and {} as equal, so this is an in-place update
// and never a replacement, even without the refresh that would normalise state first.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_emptyMapsImmutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMaps(name, true)
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

// Every attribute with name, planned against raw SDKv2 state.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_completeName(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_completeName(name)
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

// Every attribute with generate_name, planned against raw SDKv2 state.
func TestAccConfigMapV1_UpgradeFromSDKV2NoRefresh_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeGenerateName(prefix)
	testAccConfigMapMigrationNoRefresh(t, config, plancheck.ResourceActionNoop)
}

// Name, both metadata maps and data: the baseline shape.
func TestAccConfigMapV1_UpgradeFromSDKV2_basic(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// Name only: data, binary_data, labels and annotations all stored null.
func TestAccConfigMapV1_UpgradeFromSDKV2_noData(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_noData(name)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// metadata.name is server-assigned, the only shape where a metadata value is unknown at
// plan time. SDKv2 also stored generate_name, which the Framework must carry across.
func TestAccConfigMapV1_UpgradeFromSDKV2_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_generatedName(prefix)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// binary_data: SDKv2 stored the base64 text; the Framework re-encodes the API's bytes on
// Read and must land on the same string.
func TestAccConfigMapV1_UpgradeFromSDKV2_binaryData(t *testing.T) {
	prefix := "tf-migration-test-gen-"
	dir := testAccConfigMapFixtureDir(t)
	config := testAccConfigMapV1Config_binaryData2(prefix, dir)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// immutable = true: the Framework's replacement rule must not fire on an unchanged config.
func TestAccConfigMapV1_UpgradeFromSDKV2_immutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_UpgradeFromSDKV2_namespace(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_namespace(name)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// Every attribute with name.
func TestAccConfigMapV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_completeName(name)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// Every attribute with generate_name.
func TestAccConfigMapV1_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeGenerateName(prefix)
	testAccConfigMapMigrationFrom(t, configMapSDKv2ProviderVersion, config)
}

// labels, annotations, data and binary_data all written as {}: SDKv2 stored each as null,
// so the first plan reconciles null to {} in place (the one-time update in the changelog).
func TestAccConfigMapV1_UpgradeFromSDKV2_emptyMaps(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMaps(name, false)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// The same empty maps on an immutable ConfigMap. ModifyPlan replaces an immutable ConfigMap
// whose data or binary_data changes, so null to {} must not count as a change here:
// replacing would delete and recreate an object the user did not touch.
func TestAccConfigMapV1_UpgradeFromSDKV2_emptyMapsImmutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMaps(name, true)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// A data entry set to null (an unset variable, in practice). SDKv2 dropped it and never stored
// it; the Framework keeps `missing = null` in state to match the config, so the first plan is
// a one-time in-place update that changes nothing on the API object.
func TestAccConfigMapV1_UpgradeFromSDKV2_nullDataValue(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_nullDataValue(name)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// The same on an immutable ConfigMap: a null entry is not content, so it must not replace.
func TestAccConfigMapV1_UpgradeFromSDKV2_nullDataValueImmutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_nullDataValueImmutable(name)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// The empty-map shapes split so each plan check sees one kind of change: metadata maps only
// (the accepted labels/annotations normalisation) and data maps only.
func TestAccConfigMapV1_UpgradeFromSDKV2_emptyMetadataMaps(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyMetadataMaps(name)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_UpgradeFromSDKV2_emptyDataMaps(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyDataMaps(name, false)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

func TestAccConfigMapV1_UpgradeFromSDKV2_emptyDataMapsImmutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_emptyDataMaps(name, true)
	testAccConfigMapMigrationExpectingUpdate(t, configMapSDKv2ProviderVersion, config)
}

// Identity after upgrading from an identity-era release and from one before identity existed.
func TestAccConfigMapV1_UpgradeFromSDKV2_identity(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMigrationIdentity(t, configMapSDKv2ProviderVersion, name, config)
}

func TestAccConfigMapV1_UpgradeFromSDKV2PreIdentity_identity(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMigrationIdentity(t, configMapPreIdentityProviderVersion, name, config)
}

// Imported with the released SDKv2 provider, then upgraded.
func TestAccConfigMapV1_UpgradeFromSDKV2_imported(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_importDataOnly(name)
	testAccConfigMapMigrationAfterImport(t, name, config)
}

// Name only, after an SDKv2 refresh: labels, annotations, data and binary_data are stored
// as {} and omitted in config, so the first plan is the one-time {} to null update.
func TestAccConfigMapV1_UpgradeFromSDKV2Refreshed_noData(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_noData(name)
	update := plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate)
	testAccConfigMapMigrationAfterRefresh(t, config, update)
}

// binary_data is omitted and stored as {} after the refresh. On an immutable ConfigMap
// that must be an in-place update: ModifyPlan treats {} and null as the same content.
func TestAccConfigMapV1_UpgradeFromSDKV2Refreshed_immutable(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	update := plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate)
	testAccConfigMapMigrationAfterRefresh(t, config, update)
}

// Every map is configured with entries, so the refresh stores nothing empty and the
// upgrade plans clean.
func TestAccConfigMapV1_UpgradeFromSDKV2Refreshed_completeName(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_completeName(name)
	testAccConfigMapMigrationAfterRefresh(t, config, plancheck.ExpectEmptyPlan())
}

// Metadata written by another controller to the map Terraform does not manage must survive
// the upgrade and the first update after it. Prior SDKv2 state holds null for that map, so
// without common.BaseMetadataPatchOps' skip guard the update would replace the live map.
func TestAccConfigMapV1_UpgradeFromSDKV2_ignoredMetadataSurvivesUpdate(t *testing.T) {
	for _, tc := range []struct{ ignored, managed string }{
		{ignored: "annotations", managed: "labels"},
		{ignored: "labels", managed: "annotations"},
	} {
		t.Run(tc.ignored, func(t *testing.T) {
			name := testAccConfigMapMigrationName()
			beforeConfig := testAccConfigMapV1Config_managedMetadata(name, tc.managed, "before")
			afterConfig := testAccConfigMapV1Config_managedMetadata(name, tc.managed, "after")
			sameUID := statecheck.CompareValue(compare.ValuesSame())

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:     func() { testAccPreCheck(t) },
				CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
				Steps: []resource.TestStep{
					{
						ExternalProviders: map[string]resource.ExternalProvider{
							"kubernetes": {VersionConstraint: configMapSDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
						},
						Config: beforeConfig,
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
						},
					},
					{
						// Another controller writes to the unmanaged map while SDKv2 still owns it.
						PreConfig:                func() { testAccInjectIgnoredConfigMapMetadata(t, name, tc.ignored) },
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   beforeConfig,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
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

// testAccInjectIgnoredConfigMapMetadata writes ignoredMetadataKey (shared with the namespace
// tests) into one of a default-namespace ConfigMap's metadata maps, standing in for another
// controller.
func testAccInjectIgnoredConfigMapMetadata(t *testing.T, name, field string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := fmt.Sprintf(`{"metadata":{%q:{%q:"controller-owned"}}}`, field, ignoredMetadataKey)
	if _, err := client.CoreV1().ConfigMaps("default").Patch(context.Background(), name,
		k8stypes.MergePatchType, []byte(patch), metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
}

// testAccCheckIgnoredConfigMapMetadata reads the live object: the ignored key is in neither
// plan nor state, so only the API server can say whether it survived.
func testAccCheckIgnoredConfigMapMetadata(name, field string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := mainClientset()
		if err != nil {
			return err
		}
		cm, err := client.CoreV1().ConfigMaps("default").Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		live := map[string]map[string]string{"annotations": cm.Annotations, "labels": cm.Labels}
		if got := live[field][ignoredMetadataKey]; got != "controller-owned" {
			return fmt.Errorf("ignored %s[%q] = %q, expected %q (live: %v)",
				field, ignoredMetadataKey, got, "controller-owned", live[field])
		}
		return nil
	}
}

// Migration and move configs: shapes only the upgrade and move tests use. Configs shared with
// the resource tests stay in config_map_v1_resource_test.go.

// testAccConfigMapV1Config_emptyMaps writes every optional map as an explicit {}. SDKv2 stored
// each one as null, so upgraded or moved state differs from this config until the first apply.
func testAccConfigMapV1Config_emptyMetadataMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {}
    labels      = {}
    name        = "%s"
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_emptyDataMaps(name string, immutable bool) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  binary_data = {}
  data        = {}
  immutable   = %t
}
`, name, immutable)
}

func testAccConfigMapV1Config_importDataOnly(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_config_map_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%[1]s"
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_emptyMaps(name string, immutable bool) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {}
    labels      = {}
    name        = "%s"
  }

  binary_data = {}
  data        = {}
  immutable   = %t
}
`, name, immutable)
}

// testAccConfigMapV1Config_managedMetadata manages one key in field and never mentions the
// other metadata map, which another controller then writes to.
func testAccConfigMapV1Config_managedMetadata(name, field, value string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    %s = {
      managed = %q
    }

    name = %q
  }

  data = {
    one = "first"
  }
}
`, field, value, name)
}

// State written before ConfigMap had resource identity (2.36.0 and older) has none, so this
// goes through UpgradeIdentity's absent-identity path.
func TestAccConfigMapV1_UpgradeFromSDKV2PreIdentity_basic(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)
	testAccConfigMapMigrationFrom(t, configMapPreIdentityProviderVersion, config)
}

func TestAccConfigMapV1_UpgradeFromSDKV2PreIdentity_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_generatedName(prefix)
	testAccConfigMapMigrationFrom(t, configMapPreIdentityProviderVersion, config)
}

// Pre-identity state whose ConfigMap was deleted outside Terraform before the first
// Framework refresh. Read sees the all-null identity UpgradeIdentity produced and must still
// remove the resource, so the plan proposes a create instead of failing with "Missing
// Resource Identity After Read" (which also blocked terraform destroy).
func TestAccConfigMapV1_UpgradeFromSDKV2PreIdentity_disappears(t *testing.T) {
	name := testAccConfigMapMigrationName()
	config := testAccConfigMapV1Config_basic(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {VersionConstraint: configMapPreIdentityProviderVersion, Source: "hashicorp/kubernetes"},
				},
				Config: config,
			},
			{
				PreConfig: func() {
					conn, err := mainClientset()
					if err != nil {
						t.Fatal(err)
					}
					if err := conn.CoreV1().ConfigMaps("default").Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
						t.Fatal(err)
					}
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}
