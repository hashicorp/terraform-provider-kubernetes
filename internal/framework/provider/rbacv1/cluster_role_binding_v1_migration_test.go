// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package rbacv1_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// These tests create a ClusterRoleBinding with the pinned release and re-plan identical
// configuration with the local provider. The binding must keep its UID and existing state
// without being replaced.
const migratedProviderVersion = "3.2.0"

// clusterRoleBindingPreIdentityProviderVersion is the last release before
// resource identity was introduced.
const clusterRoleBindingPreIdentityProviderVersion = "2.37.1"

// releasedKubernetesProvider selects the baseline version for the first step of migration
// tests.
func releasedKubernetesProvider() map[string]resource.ExternalProvider {
	return releasedKubernetesProviderAt(migratedProviderVersion)
}

// releasedKubernetesProviderAt selects a particular release so tests can cover state with and
// without identity.
func releasedKubernetesProviderAt(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {
			VersionConstraint: version,
			Source:            "hashicorp/kubernetes",
		},
	}
}

// migrationTestCase creates the binding with the baseline provider, then applies unchanged
// configuration with the local provider. Compare UIDs to detect recreation; extraChecks inspect
// the upgraded state.
func migrationTestCase(t *testing.T, config string, extraChecks ...resource.TestCheckFunc) {
	t.Helper()
	migrationTestCaseFrom(t, migratedProviderVersion, config, extraChecks...)
}

// migrationTestCaseFrom selects the release that produces the source state.
func migrationTestCaseFrom(t *testing.T, version, config string, extraChecks ...resource.TestCheckFunc) {
	t.Helper()
	checkUID := testAccClusterRoleBindingCheckSameUID()

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            config,
				Check:             checkUID,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(append(extraChecks, checkUID)...),
			},
		},
	})
}

// TestAccMigrateClusterRoleBinding_basic verifies the simplest binding (a
// single User subject) migrates in place with no diff.
func TestAccMigrateClusterRoleBinding_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCase(t,
		testAccKubernetesClusterRoleBindingV1Config_basic(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "metadata.0.name", name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "role_ref.0.name", "cluster-admin"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "notauser"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "User"),
	)
}

// A binding created with generate_name must keep its assigned name and plan no changes after
// upgrade.
func TestAccMigrateClusterRoleBinding_generatedName(t *testing.T) {
	prefix := "tf-acc-test-gen:"

	migrationTestCase(t,
		testAccKubernetesClusterRoleBindingV1Config_generateName(prefix),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "metadata.0.generate_name", prefix),
		resource.TestCheckResourceAttrSet(clusterRoleBindingResourceName, "metadata.0.name"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "notauser"),
	)
}

// Compare state from 2.37.1 (before identity) and the baseline release. Explicitly empty
// metadata maps stored as null may update once; omitted maps must plan no change. In both cases
// the UID must survive and identity must be populated.
func TestAccMigrateClusterRoleBinding_preIdentityAndEmptyMetadata(t *testing.T) {
	for _, version := range []string{clusterRoleBindingPreIdentityProviderVersion, migratedProviderVersion} {
		for _, empty := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/empty=%t", version, empty), func(t *testing.T) {
				name := "tf-acc-test:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
				config := testAccKubernetesClusterRoleBindingV1Config_basic(name)
				checkPlan := plancheck.ExpectEmptyPlan()
				var mapValue knownvalue.Check = knownvalue.Null()
				if empty {
					config = testAccKubernetesClusterRoleBindingV1Config_emptyMetadata(name)
					checkPlan = plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionUpdate)
					mapValue = knownvalue.MapExact(map[string]knownvalue.Check{})
				}
				checkUID := testAccClusterRoleBindingCheckSameUID()
				resource.Test(t, resource.TestCase{
					CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
					Steps: []resource.TestStep{
						{
							ExternalProviders: map[string]resource.ExternalProvider{
								"kubernetes": {Source: "hashicorp/kubernetes", VersionConstraint: version},
							},
							Config: config,
							Check:  checkUID,
						},
						{
							ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
							Config:                   config,
							Check:                    checkUID,
							ConfigPlanChecks: resource.ConfigPlanChecks{
								PreApply:             []plancheck.PlanCheck{checkPlan},
								PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							},
							ConfigStateChecks: []statecheck.StateCheck{
								statecheck.ExpectKnownValue(clusterRoleBindingResourceName,
									tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), mapValue),
								statecheck.ExpectKnownValue(clusterRoleBindingResourceName,
									tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), mapValue),
								statecheck.ExpectIdentity(clusterRoleBindingResourceName, map[string]knownvalue.Check{
									"api_version": knownvalue.StringExact("rbac.authorization.k8s.io/v1"),
									"kind":        knownvalue.StringExact("ClusterRoleBinding"),
									"name":        knownvalue.StringExact(name),
								}),
							},
						},
					},
				})
			})
		}
	}
}

// TestAccMigrateClusterRoleBinding_multipleSubjects verifies that a binding
// with a mix of User, ServiceAccount (namespaced, empty api_group) and Group
// subjects migrates with no diff. This exercises the computed subject.api_group
// and subject.namespace defaulting logic across the migration boundary.
func TestAccMigrateClusterRoleBinding_multipleSubjects(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCase(t,
		testAccKubernetesClusterRoleBindingV1Config_modified(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "3"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "User"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.kind", "ServiceAccount"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.namespace", "kube-system"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.api_group", ""),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.2.kind", "Group"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.2.name", "system:masters"),
	)
}

// An unchanged ServiceAccount subject must preserve its default namespace and API group across
// the upgrade.
func TestAccMigrateClusterRoleBinding_serviceAccountSubject(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCase(t,
		testAccKubernetesClusterRoleBindingV1Config_serviceAccountSubject(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "ServiceAccount"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "someservice"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", ""),
	)
}

// TestAccMigrateClusterRoleBinding_groupSubject verifies migration of a
// binding with a single Group subject (non-empty api_group).
func TestAccMigrateClusterRoleBinding_groupSubject(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCase(t,
		testAccKubernetesClusterRoleBindingV1Config_groupSubject(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "Group"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "somegroup"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", "rbac.authorization.k8s.io"),
	)
}

// TestAccMigrateClusterRoleBinding_completeName migrates a binding with every
// field set: labels and annotations, every subject kind, an explicitly empty
// subject namespace next to an omitted one, and subjects that leave namespace
// and api_group to their defaults. The name uses characters only RBAC names
// allow (uppercase, underscore, colon).
func TestAccMigrateClusterRoleBinding_completeName(t *testing.T) {
	name := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	migrationTestCase(t, testAccKubernetesClusterRoleBindingV1Config_completeName(name, "one"))
}

// TestAccMigrateClusterRoleBinding_completeGeneratedName is the complete shape
// named by generate_name rather than name.
func TestAccMigrateClusterRoleBinding_completeGeneratedName(t *testing.T) {
	prefix := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum) + "-"
	migrationTestCase(t, testAccKubernetesClusterRoleBindingV1Config_completeGeneratedName(prefix, "one"))
}

// Kubernetes defaults a User's empty API group to rbac.authorization.k8s.io. If the prior state
// contains the API value but the configuration explicitly sets "", allow one in-place update
// and require the next plan to be empty.
func TestAccMigrateClusterRoleBinding_emptyUserAPIGroup(t *testing.T) {
	testAccMigrateClusterRoleBinding_emptyUserAPIGroupFrom(t, migratedProviderVersion)
}

func testAccMigrateClusterRoleBinding_emptyUserAPIGroupFrom(t *testing.T, version string) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesClusterRoleBindingV1Config_emptyUserAPIGroup(name)
	checkUID := testAccClusterRoleBindingCheckSameUID()

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", "rbac.authorization.k8s.io"),
					checkUID,
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", ""),
					checkUID,
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// A stored empty generate_name must not trigger replacement even when -refresh=false bypasses
// normalization in Read.
func TestAccMigrateClusterRoleBinding_noRefresh(t *testing.T) {
	testAccMigrateClusterRoleBinding_noRefreshFrom(t, migratedProviderVersion)
}

func testAccMigrateClusterRoleBinding_noRefreshFrom(t *testing.T, version string) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesClusterRoleBindingV1Config_basic(name)

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{expectNotReplaced(clusterRoleBindingResourceName)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "metadata.0.name", name),
					resource.TestCheckNoResourceAttr(clusterRoleBindingResourceName, "metadata.0.generate_name"),
				),
			},
		},
	})
}

// expectNotReplaced fails when the plan destroys and recreates the resource.
type expectNotReplacedCheck struct{ address string }

func expectNotReplaced(address string) plancheck.PlanCheck {
	return expectNotReplacedCheck{address: address}
}

func (e expectNotReplacedCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != e.address {
			continue
		}
		if rc.Change.Actions.Replace() {
			resp.Error = fmt.Errorf("%s is planned for replacement: %v", e.address, rc.Change.Actions)
		}
		return
	}
	resp.Error = fmt.Errorf("%s not found in plan", e.address)
}

// A metadata edit on the first apply after upgrade must keep the binding's UID, retain the
// omitted subject API groups and yield state that matches import.
func TestAccMigrateClusterRoleBinding_thenUpdate(t *testing.T) {
	testAccMigrateClusterRoleBinding_thenUpdateFrom(t, migratedProviderVersion)
}

func testAccMigrateClusterRoleBinding_thenUpdateFrom(t *testing.T, version string) {
	name := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	checkUID := testAccClusterRoleBindingCheckSameUID()

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            testAccKubernetesClusterRoleBindingV1Config_completeName(name, "one"),
				Check:             checkUID,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesClusterRoleBindingV1Config_completeName(name, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionUpdate),
					}, testAccClusterRoleBindingExpectOmittedAPIGroupsKnown()...),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckClusterRoleBindingV1Complete("two", "default"),
					checkUID,
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				ResourceName:             clusterRoleBindingResourceName,
				ImportState:              true,
				ImportStateVerify:        true,
			},
		},
	})
}

// Changing an immutable role_ref field after upgrade must replace the binding.
func TestAccMigrateClusterRoleBinding_thenForceReplace(t *testing.T) {
	testAccMigrateClusterRoleBinding_thenForceReplaceFrom(t, migratedProviderVersion)
}

func testAccMigrateClusterRoleBinding_thenForceReplaceFrom(t *testing.T, version string) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            testAccKubernetesClusterRoleBindingV1Config_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "role_ref.0.name", "cluster-admin"),
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesClusterRoleBindingV1Config_modified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesClusterRoleBindingV1Config_modifiedRoleRef(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "role_ref.0.name", "admin"),
				),
			},
		},
	})
}

// Labels and annotations matching the provider's ignore patterns stay out of state. Neither
// upgrading nor the first subject-only patch may delete the controller's keys.
func TestAccMigrateClusterRoleBinding_externalMetadataSurvivesSubjectUpdate(t *testing.T) {
	testAccMigrateClusterRoleBinding_externalMetadataSurvivesSubjectUpdateFrom(t, migratedProviderVersion)
}

func testAccMigrateClusterRoleBinding_externalMetadataSurvivesSubjectUpdateFrom(t *testing.T, version string) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	checkUID := testAccClusterRoleBindingCheckSameUID()

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            testAccKubernetesClusterRoleBindingV1Config_ignoreExternalIO(name),
				Check:             checkUID,
			},
			{
				// Add external metadata before upgrading. The upgrade must plan no change.
				PreConfig: func() {
					testAccClusterRoleBindingInjectExternalMetadata(t, name)
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesClusterRoleBindingV1Config_ignoreExternalIO(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckClusterRoleBindingExternalMetadata(name),
					checkUID,
				),
			},
			{
				// The first update after the upgrade patches subjects only and
				// must leave the external annotation and label in place.
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesClusterRoleBindingV1Config_ignoreExternalIOModified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "3"),
					testAccCheckClusterRoleBindingExternalMetadata(name),
					checkUID,
				),
			},
		},
	})
}

// The pre-identity tests below run every migration test above from the last
// release before resource identity (2.37.1), so each shape also exercises
// UpgradeIdentity, where the stored identity is absent rather than older.
// _preIdentityAndEmptyMetadata already covers both versions itself.

func TestAccMigrateClusterRoleBinding_preIdentity_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_basic(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "metadata.0.name", name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "role_ref.0.name", "cluster-admin"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "notauser"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "User"),
	)
}

func TestAccMigrateClusterRoleBinding_preIdentity_generatedName(t *testing.T) {
	prefix := "tf-acc-test-gen:"

	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_generateName(prefix),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "metadata.0.generate_name", prefix),
		resource.TestCheckResourceAttrSet(clusterRoleBindingResourceName, "metadata.0.name"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "notauser"),
	)
}

func TestAccMigrateClusterRoleBinding_preIdentity_multipleSubjects(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_modified(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "3"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "User"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.kind", "ServiceAccount"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.namespace", "kube-system"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.1.api_group", ""),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.2.kind", "Group"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.2.name", "system:masters"),
	)
}

func TestAccMigrateClusterRoleBinding_preIdentity_serviceAccountSubject(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_serviceAccountSubject(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "ServiceAccount"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "someservice"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", ""),
	)
}

func TestAccMigrateClusterRoleBinding_preIdentity_groupSubject(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_groupSubject(name),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.#", "1"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.kind", "Group"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.name", "somegroup"),
		resource.TestCheckResourceAttr(clusterRoleBindingResourceName, "subject.0.api_group", "rbac.authorization.k8s.io"),
	)
}

func TestAccMigrateClusterRoleBinding_preIdentity_completeName(t *testing.T) {
	name := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_completeName(name, "one"))
}

func TestAccMigrateClusterRoleBinding_preIdentity_completeGeneratedName(t *testing.T) {
	prefix := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum) + "-"
	migrationTestCaseFrom(t, clusterRoleBindingPreIdentityProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_completeGeneratedName(prefix, "one"))
}

func TestAccMigrateClusterRoleBinding_preIdentity_emptyUserAPIGroup(t *testing.T) {
	testAccMigrateClusterRoleBinding_emptyUserAPIGroupFrom(t, clusterRoleBindingPreIdentityProviderVersion)
}

func TestAccMigrateClusterRoleBinding_preIdentity_noRefresh(t *testing.T) {
	testAccMigrateClusterRoleBinding_noRefreshFrom(t, clusterRoleBindingPreIdentityProviderVersion)
}

func TestAccMigrateClusterRoleBinding_preIdentity_thenUpdate(t *testing.T) {
	testAccMigrateClusterRoleBinding_thenUpdateFrom(t, clusterRoleBindingPreIdentityProviderVersion)
}

func TestAccMigrateClusterRoleBinding_preIdentity_thenForceReplace(t *testing.T) {
	testAccMigrateClusterRoleBinding_thenForceReplaceFrom(t, clusterRoleBindingPreIdentityProviderVersion)
}

func TestAccMigrateClusterRoleBinding_preIdentity_externalMetadataSurvivesSubjectUpdate(t *testing.T) {
	testAccMigrateClusterRoleBinding_externalMetadataSurvivesSubjectUpdateFrom(t, clusterRoleBindingPreIdentityProviderVersion)
}
