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
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// Acceptance tests: moving state from the deprecated kubernetes_resource_quota alias, which
// stays on SDKv2, to this resource. Distinct from the in-place upgrade tests in the migration
// file: there the framework decodes SDKv2 state itself, here MoveState translates it field by
// field, so each stored shape is a separate branch to cover. The scenarios come from that file,
// so both families describe the same shapes and cannot drift apart.
//
// Cross-type moved needs Terraform 1.8+, and the destination provider must implement
// MoveState or Terraform fails the move outright.

const resourceQuotaAliasResourceName = "kubernetes_resource_quota.test"

// testAccResourceQuotaMoveSource rewrites a kubernetes_resource_quota_v1 config to the
// deprecated alias for the step that runs under the released SDKv2 provider. The namespace
// block keeps its type.
func testAccResourceQuotaMoveSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_resource_quota_v1"`, `"kubernetes_resource_quota"`)
}

// testAccResourceQuotaMoveTarget appends the moved block. Apart from that and the type name
// the two steps' configs are identical, so a non-empty plan can only come from the move.
func testAccResourceQuotaMoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_resource_quota.test
  to   = kubernetes_resource_quota_v1.test
}
`
}

// testAccResourceQuotaMoveScenario applies the scenario's config as the alias under an SDKv2
// release, moves it, and asserts the outcome the scenario declares. Import is verified before
// and after the move, and the plan after the move settles. CheckDestroy matches both type
// names, since a failure at the move leaves state under the old address.
func testAccResourceQuotaMoveScenario(t *testing.T, version string, s quotaScenario) {
	t.Helper()

	name := testAccResourceQuotaMigrationName()
	config := s.config(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	ignore := quotaConcat(s.importIgnore, quotaInternalIgnore(s.internalMetadata))
	importStep := func(address string, sdkv2 bool) resource.TestStep {
		step := resource.TestStep{
			ResourceName:            address,
			ImportState:             true,
			ImportStateVerify:       true,
			ImportStateVerifyIgnore: ignore,
			ImportStateCheck:        testAccCheckResourceQuotaImportOwnership(s.internalMetadata),
		}
		if sdkv2 {
			step.ExternalProviders = testAccResourceQuotaExternalProvider(version)
		} else {
			step.ProtoV6ProviderFactories = testAccProtoV6ProviderFactories
		}
		return step
	}

	// The move must neither replace the quota nor write to the API: every update the first
	// plan may show is state-only. The values are compared across the two addresses.
	steps := []resource.TestStep{
		{
			ExternalProviders: testAccResourceQuotaExternalProvider(version),
			Config:            testAccResourceQuotaMoveSource(config),
			// See quotaScenario.sourceNotIdempotent.
			ExpectNonEmptyPlan: s.sourceNotIdempotent,
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceQuotaAliasResourceName, resourceQuotaUIDPath),
				sameResourceVersion.AddStateValue(resourceQuotaAliasResourceName, resourceQuotaResourceVersionPath),
			},
		},
		importStep(resourceQuotaAliasResourceName, true),
		{
			ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
			Config:                   testAccResourceQuotaMoveTarget(config),
			ConfigPlanChecks:         quotaUpgradePlanChecks(s),
			ConfigStateChecks: []statecheck.StateCheck{
				sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				sameResourceVersion.AddStateValue(resourceQuotaResourceName, resourceQuotaResourceVersionPath),
			},
		},
		importStep(resourceQuotaResourceName, false),
		{
			// With the moved block gone the address is simply the new type, and stays settled.
			ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
			Config:                   config,
			ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
	}
	if s.updated != nil {
		steps = append(steps,
			resource.TestStep{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   s.updated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				},
			},
			importStep(resourceQuotaResourceName, false),
		)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:               func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:           testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps:                  steps,
	})
}

func TestAccKubernetesResourceQuotaV1_MoveStateFromUnversioned_scenarios(t *testing.T) {
	for _, s := range quotaScenarios() {
		t.Run(s.name, func(t *testing.T) { testAccResourceQuotaMoveScenario(t, resourceQuotaSDKv2Version, s) })
	}
}

// Pre-identity: req.SourceIdentity is nil, so MoveState builds the identity rather than
// carrying one across.
func TestAccKubernetesResourceQuotaV1_MoveStateFromUnversionedPreIdentity_scenarios(t *testing.T) {
	for _, name := range quotaPreIdentityScenarios {
		s := quotaScenarioByName(t, name)
		t.Run(s.name, func(t *testing.T) { testAccResourceQuotaMoveScenario(t, sdkv2PreIdentityProviderVersion, s) })
	}
}

// A moved resource is as importable by identity as a created one, and carries the identity
// MoveState built.
func testAccResourceQuotaMoveIdentity(t *testing.T, version string) {
	t.Helper()
	name := testAccResourceQuotaMigrationName()
	config := testAccKubernetesResourceQuotaV1Config_withScopes(name)
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:               func() { testAccPreCheck(t) },
		CheckDestroy:           testAccCheckKubernetesResourceQuotaV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{ExternalProviders: testAccResourceQuotaExternalProvider(version), Config: testAccResourceQuotaMoveSource(config)},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccResourceQuotaMoveTarget(config),
				ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(resourceQuotaResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact(name),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ResourceQuota"),
					}),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				ResourceName:             resourceQuotaResourceName,
				ImportState:              true,
				ImportStateKind:          resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_MoveStateFromUnversioned_identity(t *testing.T) {
	testAccResourceQuotaMoveIdentity(t, resourceQuotaSDKv2Version)
}

func TestAccKubernetesResourceQuotaV1_MoveStateFromUnversionedPreIdentity_identity(t *testing.T) {
	testAccResourceQuotaMoveIdentity(t, sdkv2PreIdentityProviderVersion)
}

// The move must preserve metadata written by another controller, and so must the first update
// after it. Same hazard as the in-place upgrade twin, reached by the other route: state arrives
// through MoveState rather than UpgradeResourceState, but it is equally free of the ignored
// key, so the update that follows is where an unguarded diff would replace the live map.
func TestAccKubernetesResourceQuotaV1_MoveStateFromUnversioned_ignoredMetadataSurvivesUpdate(t *testing.T) {
	for _, tc := range []struct{ ignored, managed string }{
		{ignored: "annotations", managed: "labels"},
		{ignored: "labels", managed: "annotations"},
	} {
		t.Run(tc.ignored, func(t *testing.T) {
			name := testAccResourceQuotaMigrationName()
			sameUID := statecheck.CompareValue(compare.ValuesSame())
			beforeConfig := testAccKubernetesResourceQuotaV1Config_managedMetadata(name, tc.managed, "before")
			afterConfig := testAccKubernetesResourceQuotaV1Config_managedMetadata(name, tc.managed, "after")

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:               func() { testAccPreCheck(t) },
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
				CheckDestroy:           testAccCheckKubernetesResourceQuotaV1Destroy,
				Steps: []resource.TestStep{
					{
						ExternalProviders: testAccResourceQuotaExternalProvider(resourceQuotaSDKv2Version),
						Config:            testAccResourceQuotaMoveSource(beforeConfig),
						ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaAliasResourceName, resourceQuotaUIDPath)},
					},
					{
						// Another controller writes to the map Terraform does not manage,
						// before the move.
						PreConfig:                func() { testAccInjectIgnoredQuotaMetadata(t, name, tc.ignored) },
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   testAccResourceQuotaMoveTarget(beforeConfig),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						// The move itself must not recreate the quota.
						ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
						Check:             testAccCheckIgnoredQuotaMetadata(name, tc.ignored),
					},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   afterConfig,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate)},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0."+tc.managed+".managed", "after"),
							testAccCheckIgnoredQuotaMetadata(name, tc.ignored),
						),
					},
				},
			})
		})
	}
}
