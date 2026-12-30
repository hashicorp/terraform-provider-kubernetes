// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const limitRangeAliasAddress = "kubernetes_limit_range.test"

// MoveState tests: moving state from the deprecated kubernetes_limit_range alias (stays on
// SDKv2) to this Framework resource.
//
// Distinct from the migration tests next door, which upgrade state in place under the same
// type name. There the Framework decodes SDKv2 state itself; here MoveState translates it
// field by field, so each stored shape is a separate branch to cover.
//
// HCL configs come from limit_range_v1_migration_test.go so both families describe the
// same shapes and cannot drift apart.

// testAccLimitRangeMoveStateSource rewrites a kubernetes_limit_range_v1 config to the
// deprecated alias type, for the step that runs under the released SDKv2 provider.
func testAccLimitRangeMoveStateSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_limit_range_v1"`, `"kubernetes_limit_range"`)
}

// testAccLimitRangeMoveStateTarget appends the moved block. Apart from that and the type
// name, the two steps' configs are identical, so a non-empty plan can only come from the
// move itself.
func testAccLimitRangeMoveStateTarget(config string) string {
	return config + `
moved {
  from = kubernetes_limit_range.test
  to   = kubernetes_limit_range_v1.test
}
`
}

func testAccLimitRangeMoveState(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccLimitRangeMoveStateWithAction(t, sdkv2Version, config, plancheck.ResourceActionNoop)
}

// testAccLimitRangeMoveStateExpectingUpdate is for `labels = {}`, `annotations = {}` and
// `min = {}`: SDKv2 stored them as null, so the first plan after the move updates state to {}.
func testAccLimitRangeMoveStateExpectingUpdate(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccLimitRangeMoveStateWithAction(t, sdkv2Version, config, plancheck.ResourceActionUpdate)
}

// testAccLimitRangeMoveStateWithAction applies a config as kubernetes_limit_range under an
// SDKv2 release, then applies it as kubernetes_limit_range_v1 under the local build with a
// moved block, and asserts the planned action. The object keeps its uid (not replaced) and
// resource_version (not modified), and the plan after the move is empty.
//
// Without MoveState these fail outright: Terraform moves state across resource types only
// when the destination provider implements it. Cross-type moved needs Terraform 1.8+.
func testAccLimitRangeMoveStateWithAction(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sourceConfig := testAccLimitRangeMoveStateSource(config)
	targetConfig := testAccLimitRangeMoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testAccCheckKubernetesLimitRangeV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2Version,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeAliasAddress, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeAliasAddress, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(limitRangeResourceName, action),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeResourceName, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeResourceName, limitRangeResourceVersionPath),
				},
			},
		},
	})
}

// testAccLimitRangeMoveStateNoRefresh is the move as `terraform plan -refresh=false` sees it:
// the plans compare config with the state MoveState wrote, without a Read in between. The
// kubernetes_namespace_v1 in the config is upgraded from SDKv2 at the same time and plans its
// own one-time generate_name update, so the plan is never empty; the plan checks assert this
// resource's action. The apply keeps uid and resource_version.
func testAccLimitRangeMoveStateNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sourceConfig := testAccLimitRangeMoveStateSource(config)
	targetConfig := testAccLimitRangeMoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(limitRangeResourceName, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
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
				Config: sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(limitRangeAliasAddress, limitRangeUIDPath),
					sameResourceVersion.AddStateValue(limitRangeAliasAddress, limitRangeResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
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

// ── acceptance tests ──────────────────────────────────────────────────────────

// Minimal shape: name + namespace, no spec.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_empty(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_empty(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// Container limit with default and default_request — the most common production shape.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_basic(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// generate_name: the server assigns a name, so this is the shape where metadata.name is
// unknown at plan time and exercises the RequiresReplace / UseStateForUnknown contract.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_generatedName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// Annotations populated, labels absent: SDKv2MapToFramework keeps one map and nulls the other.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_annotations(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_annotations(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// The mirror: labels populated, annotations absent.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_labels(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_labels(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// `labels = {}` and `annotations = {}`: SDKv2 stored null, so the move plans a one-time
// state-only update.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_emptyMapsName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsName(name)
	testAccLimitRangeMoveStateExpectingUpdate(t, sdkv2LimitRangeProviderVersion, config)
}

// The same empty-maps shape named by generate_name rather than name.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_emptyMapsGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptyMapsGenerateName(prefix, ns)
	testAccLimitRangeMoveStateExpectingUpdate(t, sdkv2LimitRangeProviderVersion, config)
}

// Limit maps set to `{}`: SDKv2 stored null, so the move plans a one-time state-only update.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_emptySpecMaps(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptySpecMaps(name)
	testAccLimitRangeMoveStateExpectingUpdate(t, sdkv2LimitRangeProviderVersion, config)
}

// Multiple limits in one spec: each item is translated separately, so this catches a
// field dropped from sdkv2LimitRangeSpecToFramework for any single item type.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_multipleLimits(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_multipleLimits(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// Every attribute at once, in all three limit types, named by name.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// The complete shape named by generate_name.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	testAccLimitRangeMoveState(t, sdkv2LimitRangeProviderVersion, config)
}

// Moved with -refresh=false

func TestAccLimitRange_MoveStateFromDeprecatedAliasNoRefresh_basic(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMoveStateNoRefresh(t, config, plancheck.ResourceActionNoop)
}

func TestAccLimitRange_MoveStateFromDeprecatedAliasNoRefresh_generatedName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns)
	testAccLimitRangeMoveStateNoRefresh(t, config, plancheck.ResourceActionNoop)
}

func TestAccLimitRange_MoveStateFromDeprecatedAliasNoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMoveStateNoRefresh(t, config, plancheck.ResourceActionNoop)
}

func TestAccLimitRange_MoveStateFromDeprecatedAliasNoRefresh_emptySpecMaps(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_emptySpecMaps(name)
	testAccLimitRangeMoveStateNoRefresh(t, config, plancheck.ResourceActionUpdate)
}

// Pre-identity: state from before 2.38.0 carries no identity at all. MoveState builds it
// from the moved state rather than carrying it across, so these exercise that branch.
func TestAccLimitRange_MoveStateFromDeprecatedAliasPreIdentity_basic(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_basic(name)
	testAccLimitRangeMoveState(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

func TestAccLimitRange_MoveStateFromDeprecatedAliasPreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_complete(name)
	testAccLimitRangeMoveState(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}

func TestAccLimitRange_MoveStateFromDeprecatedAliasPreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesLimitRangeV1MigrationConfig_completeGenerateName(prefix, ns)
	testAccLimitRangeMoveState(t, sdkv2PreIdentityLimitRangeProviderVersion, config)
}
