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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// ── upgrade (same type, SDKv2 state → Framework) ─────────────────────────────

// sdkv2LimitRangeProviderVersion is a released SDKv2 version that served
// kubernetes_limit_range_v1 (3.5.0 is the last one); any such release can be pinned.
const sdkv2LimitRangeProviderVersion = "3.2.1"

// sdkv2PreIdentityLimitRangeProviderVersion predates resource identity (2.38.0).
// State it writes carries identity_schema_version 0 and no identity, so upgrading
// exercises UpgradeIdentity rather than carrying an existing identity across.
const sdkv2PreIdentityLimitRangeProviderVersion = "2.37.1"

func testAccLimitRangeMigration(t *testing.T, config string) {
	t.Helper()
	testAccLimitRangeMigrationFrom(t, sdkv2LimitRangeProviderVersion, config)
}

func testAccLimitRangeMigrationFrom(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccLimitRangeMigrationWithAction(t, sdkv2Version, config, plancheck.ResourceActionNoop)
}

// testAccLimitRangeMigrationExpectingUpdate is testAccLimitRangeMigration for the shapes that
// cannot migrate with an empty plan: SDKv2 stored null for `annotations = {}` and `min = {}`
// because its type system cannot tell them apart. The framework can, and Read keeps the null
// it was given, but config still says `{}`, so the first plan after the upgrade is a
// state-only update.
func testAccLimitRangeMigrationExpectingUpdate(t *testing.T, config string) {
	t.Helper()
	testAccLimitRangeMigrationWithAction(t, sdkv2LimitRangeProviderVersion, config, plancheck.ResourceActionUpdate)
}

// testAccLimitRangeMigrationWithAction applies config under an SDKv2 release, then plans the
// identical config under the framework provider and asserts the planned action. Whether the
// action is a no-op or an update, the object keeps its uid (not replaced) and resource_version
// (not modified), and an import afterwards matches state.
//
// Step 2 runs the framework Read path, so these tests exercise FlattenNamespacedMetadata and
// its filtering rather than Create. The two configs must stay byte-identical.
func testAccLimitRangeMigrationWithAction(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2Version,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, action),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				ResourceName:             limitRangeResourceName,
				ImportState:              true,
				ImportStateVerify:        true,
			},
		},
	})
}

// testAccLimitRangeMigrationNoRefresh is the upgrade as `terraform plan -refresh=false` sees
// it; a refreshing plan rewrites state through Read first and hides it.
//
// Step 2 is a PlanOnly step directly after the SDKv2 step. NoRefresh applies to every plan in
// the test case, so both of its plans compare config with the upgraded state itself. SDKv2
// stored an unset generate_name as "", which the framework holds as null, so shapes configured
// with name plan a one-time update. Step 3 applies it: the update must not replace or modify
// the object, so uid and resource_version stay the same.
func testAccLimitRangeMigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(limitRangeResourceName, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2LimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				// The kubernetes_namespace_v1 in the config is upgraded from SDKv2 too and
				// plans its own one-time generate_name update, so the plan is never empty;
				// the plan checks assert this resource's action.
				ExpectNonEmptyPlan: true,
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
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
		},
	})
}

// Minimal shape: name + namespace, no spec.
func TestAccLimitRange_UpgradeFromSDKV2_empty(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_empty(name)
	testAccLimitRangeMigration(t, config)
}

// Container limit with default and default_request — exercises Optional+Computed map.
func TestAccLimitRange_UpgradeFromSDKV2_basic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMigration(t, config)
}

// generate_name: the server assigns a name, so this settles UseStateForUnknown / RequiresReplace.
func TestAccLimitRange_UpgradeFromSDKV2_generatedName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns)
	testAccLimitRangeMigration(t, config)
}

// Annotations populated, labels absent — one map stored null and one not, in the direction
// where the API also adds an internal annotation that has to be filtered back out on Read.
func TestAccLimitRange_UpgradeFromSDKV2_annotations(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_annotations(name)
	testAccLimitRangeMigration(t, config)
}

// The mirror: labels populated, annotations absent.
func TestAccLimitRange_UpgradeFromSDKV2_labels(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_labels(name)
	testAccLimitRangeMigration(t, config)
}

// A key that the filtering rules would normally strip, declared in config so it must
// survive. Covers the branch where prior state exempts a key from removal.
func TestAccLimitRange_UpgradeFromSDKV2_declaredInternalLabel(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_declaredInternalLabel(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2LimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				ResourceName:             limitRangeResourceName,
				ImportState:              true,
				ImportStateVerify:        true,
				// Import has no prior state to exempt the internal-prefix label, so Read
				// filters it out, as for any key nobody declared.
				ImportStateVerifyIgnore: []string{"metadata.0.labels.%", "metadata.0.labels.kubernetes.io/metadata.name"},
			},
		},
	})
}

// Every optional metadata field declared but empty. SDKv2 stores null for `annotations = {}`
// so the first plan after the upgrade reconciles null→{} with an in-place update.
func TestAccLimitRange_UpgradeFromSDKV2_emptyMapsName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsName(name)
	testAccLimitRangeMigrationExpectingUpdate(t, config)
}

// The same empty-maps shape named by generate_name rather than name.
func TestAccLimitRange_UpgradeFromSDKV2_emptyMapsGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsGenerateName(prefix, ns)
	testAccLimitRangeMigrationExpectingUpdate(t, config)
}

// Every attribute at once, in all three limit types — catches a field dropped from
// FlattenNamespacedMetadata or from the spec conversion.
func TestAccLimitRange_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMigration(t, config)
}

// The complete shape named by generate_name.
func TestAccLimitRange_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	testAccLimitRangeMigration(t, config)
}

// Spec limit maps explicitly set to empty map `{}`: SDKv2 stores null for `min = {}`,
// so the first plan after upgrade reconciles null→{} with a one-time in-place update.
// Subsequent plans remain empty.
func TestAccLimitRange_UpgradeFromSDKV2_emptySpecMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptySpecMaps(name)
	testAccLimitRangeMigrationExpectingUpdate(t, config)
}

// `spec {}`: SDKv2 stored spec = [] for an empty block and planned `+ spec {}` after every
// apply. The first framework plan is a one-time update that adds the empty block to state,
// without replacing or modifying the object, and the plan is empty after it.
func TestAccLimitRange_UpgradeFromSDKV2_emptySpecBlock(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptySpecBlock(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2LimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				// SDKv2's endless `+ spec {}` update.
				ExpectNonEmptyPlan: true,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
					statecheck.ExpectKnownValue(limitRangeResourceName, tfjsonpath.New("spec"), knownvalue.ListSizeExact(1)),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Multiple limits in a single spec block.
func TestAccLimitRange_UpgradeFromSDKV2_multipleLimits(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_multipleLimits(name)
	testAccLimitRangeMigration(t, config)
}

// Upgrade from SDKv2, planned with -refresh=false

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_generatedName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionNoop)
}

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_emptyMapsName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsName(name)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_emptySpecMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptySpecMaps(name)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

func TestAccLimitRange_UpgradeFromSDKV2NoRefresh_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	testAccLimitRangeMigrationNoRefresh(t, config, plancheck.ResourceActionNoop)
}

// Pre-identity: state from before 2.38.0 has no identity at all — exercises UpgradeIdentity.
func TestAccLimitRange_UpgradeFromSDKV2PreIdentity_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMigrationFrom(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

func TestAccLimitRange_UpgradeFromSDKV2PreIdentity_basicGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns)
	testAccLimitRangeMigrationFrom(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

func TestAccLimitRange_UpgradeFromSDKV2PreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMigrationFrom(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

func TestAccLimitRange_UpgradeFromSDKV2PreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	testAccLimitRangeMigrationFrom(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

// ignoredLimitRangeMetadataKey is filtered out of state by FlattenNamespacedMetadata
// so Terraform never manages it — the API server does not restore it, which makes it
// usable as evidence in a live-object assertion.
const ignoredLimitRangeMetadataKey = "example.kubernetes.io/owner"

// testAccInjectIgnoredLimitRangeMetadata writes ignoredLimitRangeMetadataKey into one
// of the limit range's metadata maps, standing in for another controller.
func testAccInjectIgnoredLimitRangeMetadata(t *testing.T, ns, name, field, key string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := fmt.Sprintf(`{"metadata":{%q:{%q:"controller-owned"}}}`, field, key)
	if _, err := client.CoreV1().LimitRanges(ns).Patch(context.Background(), name,
		k8stypes.MergePatchType, []byte(patch), metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
}

// testAccCheckIgnoredLimitRangeMetadata reads the live object: the ignored key is absent
// from both plan and state, so only the API server can say whether it survived.
func testAccCheckIgnoredLimitRangeMetadata(ns, name, field, key string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := mainClientset()
		if err != nil {
			return err
		}
		lr, err := client.CoreV1().LimitRanges(ns).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		live := map[string]map[string]string{"annotations": lr.Annotations, "labels": lr.Labels}
		if got := live[field][key]; got != "controller-owned" {
			return fmt.Errorf("ignored %s[%q] = %q, expected %q (live: %v)",
				field, key, got, "controller-owned", live[field])
		}
		return nil
	}
}

// Metadata written by another controller must survive the upgrade AND the first update
// after it. The dangerous half is the update: prior SDKv2 state has no keys for the
// unmanaged map, so Update would replace the live map with {} without common.MetadataPatchOps'
// skip guard. Both annotation↔label directions are covered.
func TestAccLimitRange_UpgradeFromSDKV2_ignoredMetadataSurvivesUpdate(t *testing.T) {
	t.Run("annotations", func(t *testing.T) {
		name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
		beforeConfig := testAccKubernetesLimitRangeV1MigrationConfig_managedLabel(name, "before")
		afterConfig := testAccKubernetesLimitRangeV1MigrationConfig_managedLabel(name, "after")
		testAccLimitRangeIgnoredMetadataSurvivesUpdate(t, name, "annotations", beforeConfig, afterConfig)
	})
	t.Run("labels", func(t *testing.T) {
		name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
		beforeConfig := testAccKubernetesLimitRangeV1MigrationConfig_managedAnnotation(name, "before")
		afterConfig := testAccKubernetesLimitRangeV1MigrationConfig_managedAnnotation(name, "after")
		testAccLimitRangeIgnoredMetadataSurvivesUpdate(t, name, "labels", beforeConfig, afterConfig)
	})
}

// testAccLimitRangeIgnoredMetadataSurvivesUpdate applies beforeConfig under SDKv2, injects
// ignoredLimitRangeMetadataKey into the ignored map (labels or annotations) that the config
// never mentions, upgrades, then applies afterConfig, which changes the one managed key in the
// other map. The object keeps its uid, and the injected key is still on the live object.
func testAccLimitRangeIgnoredMetadataSurvivesUpdate(t *testing.T, name, ignored, beforeConfig, afterConfig string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2LimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: beforeConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
				},
			},
			{
				// Another controller writes to the unmanaged map while SDKv2 still owns it.
				PreConfig: func() {
					testAccInjectIgnoredLimitRangeMetadata(t, name, name, ignored, ignoredLimitRangeMetadataKey)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   beforeConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckIgnoredLimitRangeMetadata(name, name, ignored, ignoredLimitRangeMetadataKey),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   afterConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
				},
				Check: testAccCheckIgnoredLimitRangeMetadata(name, name, ignored, ignoredLimitRangeMetadataKey),
			},
		},
	})
}

// ── migration HCL configs ─────────────────────────────────────────────────────

func testAccKubernetesLimitRangeV1MigrationConfig_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = "200m"
        memory = "512M"
      }

      default_request = {
        cpu    = "100m"
        memory = "256M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    generate_name = %[2]q
    namespace     = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"
    }
  }
}
`, ns, prefix)
}

func testAccKubernetesLimitRangeV1MigrationConfig_multipleLimits(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Pod"

      max = {
        cpu    = "200m"
        memory = "1024M"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "24M"
      }
    }

    limit {
      type = "Container"

      default = {
        cpu    = "50m"
        memory = "24M"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_annotations(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_labels(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

// kubernetes.io/metadata.name has an internal (kubernetes.io/) prefix, so the filtering
// rules drop it unless the practitioner declared it. The API server does not set it on a
// LimitRange (it does on a Namespace); declaring it here exercises that exemption.
func testAccKubernetesLimitRangeV1MigrationConfig_declaredInternalLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    labels = {
      "kubernetes.io/metadata.name" = %[1]q
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

// generate_name is omitted rather than set to "": both providers validate it as a DNS
// label prefix, and an empty string fails validation before the migration is exercised.
func testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {}
    labels      = {}
    name        = %[1]q
    namespace   = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_emptySpecMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type                    = "Container"
      default                 = { cpu = "200m", memory = "256Mi" }
      min                     = {}
      max_limit_request_ratio = {}
    }

    limit {
      type = "Pod"
      max  = { cpu = "2" }
      min  = {}
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_emptySpecBlock(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {}
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsGenerateName(prefix, ns string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations   = {}
    generate_name = %[2]q
    labels        = {}
    namespace     = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, ns, prefix)
}

func testAccKubernetesLimitRangeV1MigrationConfig_complete(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      default_request = {
        cpu               = "250m"
        memory            = "256Mi"
        ephemeral-storage = "256Mi"
      }

      default = {
        cpu               = "500m"
        memory            = "512Mi"
        ephemeral-storage = "512Mi"
      }

      max = {
        cpu               = "2"
        memory            = "4Gi"
        ephemeral-storage = "2Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "Pod"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      max = {
        cpu               = "4"
        memory            = "8Gi"
        ephemeral-storage = "4Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "1Gi"
      }

      max = {
        storage = "50Gi"
      }
    }
  }
}
`, name)
}

func testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    generate_name = %[2]q

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }

  spec {
    limit {
      type = "Container"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      default_request = {
        cpu               = "250m"
        memory            = "256Mi"
        ephemeral-storage = "256Mi"
      }

      default = {
        cpu               = "500m"
        memory            = "512Mi"
        ephemeral-storage = "512Mi"
      }

      max = {
        cpu               = "2"
        memory            = "4Gi"
        ephemeral-storage = "2Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "Pod"

      min = {
        cpu               = "100m"
        memory            = "128Mi"
        ephemeral-storage = "100Mi"
      }

      max = {
        cpu               = "4"
        memory            = "8Gi"
        ephemeral-storage = "4Gi"
      }

      max_limit_request_ratio = {
        cpu    = "4"
        memory = "2"
      }
    }

    limit {
      type = "PersistentVolumeClaim"

      min = {
        storage = "1Gi"
      }

      max = {
        storage = "50Gi"
      }
    }
  }
}
`, ns, prefix)
}

// testAccKubernetesLimitRangeV1MigrationConfig_managedLabel manages one label and never
// mentions annotations, for the ignored-metadata coverage.
func testAccKubernetesLimitRangeV1MigrationConfig_managedLabel(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    labels = {
      managed = %[2]q
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name, value)
}

// testAccKubernetesLimitRangeV1MigrationConfig_managedAnnotation manages one annotation and
// never mentions labels, for the ignored-metadata coverage.
func testAccKubernetesLimitRangeV1MigrationConfig_managedAnnotation(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_limit_range_v1" "test" {
  metadata {
    annotations = {
      managed = %[2]q
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata.0.name
  }
}
`, name, value)
}
