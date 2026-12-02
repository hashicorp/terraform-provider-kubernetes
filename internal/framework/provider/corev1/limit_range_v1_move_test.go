// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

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

// testAccLimitRangeMoveState applies a config as kubernetes_limit_range under the given
// SDKv2 release, then re-plans it as kubernetes_limit_range_v1 under the local build with
// a moved block, and asserts the move plans nothing.
//
// Without MoveState these fail outright: Terraform moves state across resource types only
// when the destination provider implements it. Cross-type moved needs Terraform 1.8+.
func testAccLimitRangeMoveState(t *testing.T, config string) {
	t.Helper()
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
						VersionConstraint: sdkv2LimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccLimitRangeMoveStateSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccLimitRangeMoveStateTarget(config),
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// ── acceptance tests ──────────────────────────────────────────────────────────

// Minimal shape: name + namespace, no spec.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_empty(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccLimitRangeMoveState(t, testAccKubernetesLimitRangeV1MigrationConfig_empty(name))
}

// Container limit with default and default_request — the most common production shape.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_basic(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccLimitRangeMoveState(t, testAccKubernetesLimitRangeV1MigrationConfig_basic(name))
}

// generate_name: the server assigns a name, so this is the shape where metadata.name is
// unknown at plan time and exercises the RequiresReplace / UseStateForUnknown contract.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_generatedName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	ns := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccLimitRangeMoveState(t, testAccKubernetesLimitRangeV1MigrationConfig_generatedName(prefix, ns))
}

// Multiple limits in one spec: each item is translated separately, so this catches a
// field dropped from sdkv2LimitRangeSpecToFramework for any single item type.
func TestAccLimitRange_MoveStateFromDeprecatedAlias_multipleLimits(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccLimitRangeMoveState(t, testAccKubernetesLimitRangeV1MigrationConfig_multipleLimits(name))
}

// Pre-identity: state from before 2.38.0 carries no identity at all. MoveState builds it
// from the moved state rather than carrying it across, so this exercises that branch.
func TestAccLimitRange_MoveStateFromDeprecatedAliasPreIdentity_basic(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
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
						VersionConstraint: sdkv2PreIdentityLimitRangeProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccLimitRangeMoveStateSource(testAccKubernetesLimitRangeV1MigrationConfig_basic(name)),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccLimitRangeMoveStateTarget(testAccKubernetesLimitRangeV1MigrationConfig_basic(name)),
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
