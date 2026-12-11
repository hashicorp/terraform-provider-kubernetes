// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package rbacv1_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// These tests move the deprecated kubernetes_cluster_role_binding address to the versioned
// type. Unlike a same-type upgrade, the mover maps each source field to target state. Both test
// suites use the same resource configurations.

// testAccClusterRoleBindingMoveSource rewrites the versioned resource type to the deprecated
// alias for the initial apply.
func testAccClusterRoleBindingMoveSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_cluster_role_binding_v1"`, `"kubernetes_cluster_role_binding"`)
}

// testAccClusterRoleBindingMoveTarget appends the moved block. Apart from that and
// the type name the two steps' configs are identical, so a non-empty plan can only
// come from the move itself.
func testAccClusterRoleBindingMoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_cluster_role_binding.test
  to   = kubernetes_cluster_role_binding_v1.test
}
`
}

// testAccClusterRoleBindingMoveState creates the binding under the deprecated type and checks
// that moving it to the versioned type plans no resource changes. Cross-type moves require
// Terraform 1.8 or later.
func testAccClusterRoleBindingMoveState(t *testing.T, version, config string) {
	t.Helper()
	testAccClusterRoleBindingMoveStateWithPlanCheck(t, version, config, plancheck.ExpectEmptyPlan())
}

// testAccClusterRoleBindingMoveStateExpectingUpdate accepts a state normalization after a move,
// but never a replacement of the binding.
func testAccClusterRoleBindingMoveStateExpectingUpdate(t *testing.T, version, config string) {
	t.Helper()
	testAccClusterRoleBindingMoveStateWithPlanCheck(t, version, config,
		plancheck.ExpectResourceAction(clusterRoleBindingResourceName, plancheck.ResourceActionUpdate))
}

func testAccClusterRoleBindingMoveStateWithPlanCheck(t *testing.T, version, config string, check plancheck.PlanCheck) {
	t.Helper()

	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testAccKubernetesClusterRoleBindingV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedKubernetesProviderAt(version),
				Config:            testAccClusterRoleBindingMoveSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccClusterRoleBindingMoveTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{check},
				},
			},
		},
	})
}

// A single User subject and no metadata maps: the baseline shape.
func TestAccMoveClusterRoleBinding_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveState(t, migratedProviderVersion, testAccKubernetesClusterRoleBindingV1Config_basic(name))
}

// A generated name must retain both the assigned name and its prefix.
func TestAccMoveClusterRoleBinding_generatedName(t *testing.T) {
	testAccClusterRoleBindingMoveState(t, migratedProviderVersion, testAccKubernetesClusterRoleBindingV1Config_generateName("tf-acc-test-gen:"))
}

// User, ServiceAccount (empty api_group, kube-system) and Group subjects, so every
// subject field is translated.
func TestAccMoveClusterRoleBinding_multipleSubjects(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveState(t, migratedProviderVersion, testAccKubernetesClusterRoleBindingV1Config_modified(name))
}

// Every field set: labels and annotations, every subject kind, an explicitly
// empty subject namespace next to an omitted one, and subjects that leave
// namespace and api_group to their defaults. The name uses characters only RBAC
// names allow (uppercase, underscore, colon).
func TestAccMoveClusterRoleBinding_completeName(t *testing.T) {
	name := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	testAccClusterRoleBindingMoveState(t, migratedProviderVersion, testAccKubernetesClusterRoleBindingV1Config_completeName(name, "one"))
}

// The complete shape named by generate_name rather than name.
func TestAccMoveClusterRoleBinding_completeGeneratedName(t *testing.T) {
	prefix := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum) + "-"
	testAccClusterRoleBindingMoveState(t, migratedProviderVersion, testAccKubernetesClusterRoleBindingV1Config_completeGeneratedName(prefix, "one"))
}

// Explicitly empty metadata maps stored as null need one state update to {} after the move.
func TestAccMoveClusterRoleBinding_emptyMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveStateExpectingUpdate(t, migratedProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_emptyMetadata(name))
}

// A User's configured api_group = "" may have the server default in state. The first plan after
// the move reconciles it to "" without replacing the binding.
func TestAccMoveClusterRoleBinding_emptyUserAPIGroup(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveStateExpectingUpdate(t, migratedProviderVersion,
		testAccKubernetesClusterRoleBindingV1Config_emptyUserAPIGroup(name))
}

// The pre-identity tests below are the only move coverage of state written before
// resource identity existed (2.38.0). There the identity MoveState writes is built
// rather than carried across. As in the namespace move tests, a few shapes are
// enough: name, generate_name, every subject kind, and the complete shapes.
func TestAccMoveClusterRoleBinding_preIdentity_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveState(t, clusterRoleBindingPreIdentityProviderVersion, testAccKubernetesClusterRoleBindingV1Config_basic(name))
}

func TestAccMoveClusterRoleBinding_preIdentity_generatedName(t *testing.T) {
	testAccClusterRoleBindingMoveState(t, clusterRoleBindingPreIdentityProviderVersion, testAccKubernetesClusterRoleBindingV1Config_generateName("tf-acc-test-gen:"))
}

func TestAccMoveClusterRoleBinding_preIdentity_multipleSubjects(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test:%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccClusterRoleBindingMoveState(t, clusterRoleBindingPreIdentityProviderVersion, testAccKubernetesClusterRoleBindingV1Config_modified(name))
}

func TestAccMoveClusterRoleBinding_preIdentity_completeName(t *testing.T) {
	name := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	testAccClusterRoleBindingMoveState(t, clusterRoleBindingPreIdentityProviderVersion, testAccKubernetesClusterRoleBindingV1Config_completeName(name, "one"))
}

func TestAccMoveClusterRoleBinding_preIdentity_completeGeneratedName(t *testing.T) {
	prefix := "TF-Acc-Test_Upper:" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum) + "-"
	testAccClusterRoleBindingMoveState(t, clusterRoleBindingPreIdentityProviderVersion, testAccKubernetesClusterRoleBindingV1Config_completeGeneratedName(prefix, "one"))
}
