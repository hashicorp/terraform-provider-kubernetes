// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// MoveState tests: moving state from the deprecated kubernetes_service_account alias, which
// stays on SDKv2, to kubernetes_service_account_v1.
//
// Distinct from the migration tests next door, which upgrade state in place under the same
// type name. There the Framework decodes SDKv2 state itself; here MoveState translates it
// field by field, so each stored shape is a separate branch to cover. Without MoveState these
// fail outright: Terraform moves state across resource types only when the destination
// provider implements it. Cross-type moves need Terraform 1.8.

const serviceAccountAliasResourceName = "kubernetes_service_account.test"

// testAccServiceAccountV1MoveStateSource renames the resource to the deprecated alias, which
// the released SDKv2 provider serves.
func testAccServiceAccountV1MoveStateSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_service_account_v1"`, `"kubernetes_service_account"`)
}

// testAccServiceAccountV1MoveStateTarget appends the moved block. Apart from that and the
// type name the two configs are identical, so a non-empty plan can only come from the move.
func testAccServiceAccountV1MoveStateTarget(config string) string {
	return config + `
moved {
  from = kubernetes_service_account.test
  to   = kubernetes_service_account_v1.test
}
`
}

// testAccServiceAccountV1MoveState applies config as the alias with a released SDKv2
// provider, then moves it with the local build. The move must keep the UID and
// resource_version: a one-time update after a move is state-only.
func testAccServiceAccountV1MoveState(t *testing.T, sdkv2Version, config string, preApply plancheck.PlanCheck) {
	t.Helper()
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountAliasResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountAliasResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{preApply},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
				},
			},
		},
	})
}

// The baseline shape: no optional fields, so both metadata maps are stored null.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// name is server-assigned and RequiresReplace. If the move dropped it or left it unknown, the
// first update would replace the ServiceAccount. It is also the only shape where SDKv2 stores
// a real generate_name instead of "".
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_generateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_generatedNameUpdated(prefix))
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2Version, serviceAccountAliasResourceName, sourceConfig, targetConfig, updatedConfig)
}

// annotations populated, labels absent: one map stored null and one not.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_annotations(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_annotationsOnly(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// The mirror: labels populated, annotations absent.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_labels(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_labelsOnly(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// A key the filtering rules would strip, declared in config so it must survive the move and
// the Read that follows it.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_declaredInternalLabel(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_declaredInternalLabel(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// `labels = {}` and `annotations = {}`. SDKv2 stores them as null, MoveState carries the null
// across, and the first plan updates to the {} the configuration asks for. This is the same
// one-off update the in-place upgrade produces; the post-apply plan proves it settles.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_emptyValues(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_emptyMetadataMaps(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config,
		plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionUpdate))
}

// Every optional field populated, named by generate_name. The named equivalent runs from
// every release in TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_releases.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_completeGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix)
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix))
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2Version, serviceAccountAliasResourceName, sourceConfig, targetConfig, updatedConfig)
}

// Every attribute populated, moved from the alias of every supported release, including the
// identity MoveState writes.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_releases(t *testing.T) {
	for _, version := range serviceAccountReleasedVersions {
		t.Run(version, func(t *testing.T) {
			name := testAccServiceAccountV1MigrationName()
			config := testAccKubernetesServiceAccountV1Config_completeName(name)
			sourceConfig := testAccServiceAccountV1MoveStateSource(config)
			targetConfig := testAccServiceAccountV1MoveStateTarget(config)
			testAccServiceAccountMigrationReleases(t, version, serviceAccountAliasResourceName, serviceAccountResourceName, sourceConfig, targetConfig, "default", name, serviceAccountLiveDestroy)
		})
	}
}

// The pre-identity tests are the only move coverage of state written before resource identity
// existed. There the source identity is absent, so MoveState builds the identity it writes.
// The fully populated pre-identity shape runs in the release matrix.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversionedPreIdentity_basic(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2PreIdentityVersion, config, plancheck.ExpectEmptyPlan())
}

func TestAccKubernetesServiceAccountV1_MoveStateFromUnversionedPreIdentity_basicGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_generatedNameUpdated(prefix))
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2PreIdentityVersion, serviceAccountAliasResourceName, sourceConfig, targetConfig, updatedConfig)
}

// Every optional field populated, named by name, from the pinned release. The release matrix
// covers the same shape but needs Terraform 1.12 for its identity checks.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_completeName(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_completeName(name)
	testAccServiceAccountV1MoveState(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

func TestAccKubernetesServiceAccountV1_MoveStateFromUnversionedPreIdentity_completeGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix)
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix))
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2PreIdentityVersion, serviceAccountAliasResourceName, sourceConfig, targetConfig, updatedConfig)
}

// Same hazard as the in-place twin, reached through MoveState: the moved state is free of the
// ignored key, so the first update is where an unguarded diff would replace the live map.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversioned_ignoredMetadataSurvivesUpdate(t *testing.T) {
	t.Run("labels-managed", func(t *testing.T) {
		name := testAccServiceAccountV1MigrationName()
		config := testAccKubernetesServiceAccountV1Config_managedLabel(name, "before")
		sourceConfig := testAccServiceAccountV1MoveStateSource(config)
		targetConfig := testAccServiceAccountV1MoveStateTarget(config)
		updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_managedLabel(name, "after"))
		testAccServiceAccountV1IgnoredMetadataSurvivesUpdate(t, name, sourceConfig, targetConfig, updatedConfig)
	})
	t.Run("annotations-managed", func(t *testing.T) {
		name := testAccServiceAccountV1MigrationName()
		config := testAccKubernetesServiceAccountV1Config_managedAnnotation(name, "before")
		sourceConfig := testAccServiceAccountV1MoveStateSource(config)
		targetConfig := testAccServiceAccountV1MoveStateTarget(config)
		updatedConfig := testAccServiceAccountV1MoveStateTarget(testAccKubernetesServiceAccountV1Config_managedAnnotation(name, "after"))
		testAccServiceAccountV1IgnoredMetadataSurvivesUpdate(t, name, sourceConfig, targetConfig, updatedConfig)
	})
}

// testAccServiceAccountV1MoveStateNoRefresh moves and applies with -refresh=false, so Read
// never runs on the moved object: the state checked after apply is exactly what MoveState
// wrote. MoveState turns SDKv2's "" for an unset generate_name into null, so neither shape
// plans a change. The UID and resource_version must not change.
func testAccServiceAccountV1MoveStateNoRefresh(t *testing.T, config string, generateName knownvalue.Check) {
	t.Helper()
	sourceConfig := testAccServiceAccountV1MoveStateSource(config)
	targetConfig := testAccServiceAccountV1MoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(serviceAccountSDKv2Version),
				Config:            sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountAliasResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountAliasResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
					statecheck.ExpectKnownValue(serviceAccountResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("generate_name"), generateName),
				},
			},
		},
	})
}

// Configured with name: SDKv2 stored generate_name as "", which the move writes as null.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversionedNoRefresh_basic(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1MoveStateNoRefresh(t, config, knownvalue.Null())
}

// Configured with generate_name: SDKv2 stored the real prefix, which the move keeps.
func TestAccKubernetesServiceAccountV1_MoveStateFromUnversionedNoRefresh_generateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	testAccServiceAccountV1MoveStateNoRefresh(t, config, knownvalue.StringExact(prefix))
}
