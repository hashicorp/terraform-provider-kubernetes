// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// ─── Acceptance Move Tests (moved block) ────────────────────────────────────

const storageClassAliasAddress = "kubernetes_storage_class.test"

func testAccStorageClassMoveStateSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_storage_class_v1"`, `"kubernetes_storage_class"`)
}

func testAccStorageClassMoveStateTarget(config string) string {
	return config + `
moved {
  from = kubernetes_storage_class.test
  to   = kubernetes_storage_class_v1.test
}
`
}

func testAccStorageClassMoveState(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccStorageClassMoveStateWithAction(t, sdkv2Version, config, plancheck.ResourceActionNoop)
}

// testAccStorageClassMoveStateExpectingUpdate is for `labels = {}`, `parameters = {}` and
// `mount_options = []`: SDKv2 stored them as null, so the first plan after the move updates
// state in place. It must never replace the class.
func testAccStorageClassMoveStateExpectingUpdate(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccStorageClassMoveStateWithAction(t, sdkv2Version, config, plancheck.ResourceActionUpdate)
}

// testAccStorageClassMoveStateWithAction applies config as kubernetes_storage_class under an
// SDKv2 release, plans the move without applying it (PlanOnly), then applies it. The object
// keeps its uid (not replaced) and resource_version (not modified).
// Cross-type moved needs Terraform 1.8 or later.
func testAccStorageClassMoveStateWithAction(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sourceConfig := testAccStorageClassMoveStateSource(config)
	targetConfig := testAccStorageClassMoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(storageClassV1Address, action),
	}

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []tfresource.TestStep{
			{
				ExternalProviders: map[string]tfresource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2Version,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassAliasAddress, uidPath),
					sameResourceVersion.AddStateValue(storageClassAliasAddress, resourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: expectAction,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
					sameResourceVersion.AddStateValue(storageClassV1Address, resourceVersionPath),
				},
			},
		},
	})
}

// ─── Moved from SDKv2 (v3.2.1) ───────────────────────────────────────────────

func TestAccStorageClassV1_MoveStateFromUnversioned_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_basic(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_generateName(prefix))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_annotations(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_annotations(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_labels(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_labels(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_emptyValuesName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveStateExpectingUpdate(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_emptyValuesName(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_emptyValuesGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveStateExpectingUpdate(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_emptyValuesGenerateName(prefix))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_emptyCollections(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveStateExpectingUpdate(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_emptyCollections(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_parameters(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_parameters(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_allowedTopologies(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_allowedTopologies(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_completeName(name))
}

func TestAccStorageClassV1_MoveStateFromUnversioned_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2ProviderVersion, testAccKubernetesStorageClassV1Config_completeGenerateName(prefix))
}

// After moving a generate_name object, an update must keep id and metadata.name known in the
// plan, and must not replace the object.
func TestAccStorageClassV1_MoveStateFromUnversioned_generateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesStorageClassV1Config_completeGenerateName(prefix)
	sourceConfig := testAccStorageClassMoveStateSource(config)
	targetConfig := testAccStorageClassMoveStateTarget(config)
	updatedConfig := strings.ReplaceAll(config, `environment = "test"`, `environment = "updated"`)
	nameMatchesPrefix := knownvalue.StringRegexp(regexp.MustCompile("^" + prefix))
	namePath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []tfresource.TestStep{
			{
				ExternalProviders: map[string]tfresource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassAliasAddress, uidPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(storageClassV1Address, tfjsonpath.New("id"), nameMatchesPrefix),
						plancheck.ExpectKnownValue(storageClassV1Address, namePath, nameMatchesPrefix),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
				Check: tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.environment", "updated"),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				ResourceName:             storageClassV1Address,
				ImportState:              true,
				ImportStateVerify:        true,
			},
		},
	})
}

// The SDKv2 alias never had an identity, so MoveState builds one. Identity is visible in
// state only from Terraform 1.12.
func TestAccStorageClassV1_MoveStateFromUnversioned_identity(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesStorageClassV1Config_basic(name)

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []tfresource.TestStep{
			{
				ExternalProviders: map[string]tfresource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccStorageClassMoveStateSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccStorageClassMoveStateTarget(config),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(storageClassV1Address, map[string]knownvalue.Check{
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("storage.k8s.io/v1"),
						"kind":        knownvalue.StringExact("StorageClass"),
					}),
				},
			},
		},
	})
}

// MoveState must accept only kubernetes_storage_class. A move from any other type is skipped,
// and Terraform then fails the move rather than accepting state decoded with the wrong shape.
// The provider-address and schema-version guards cannot be reached from a configuration, so
// this covers the source-type guard only.
func TestAccStorageClassV1_MoveStateFromOtherTypeIsRejected(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_configMap(name),
			},
			{
				Config:      testAccStorageClassV1Config_configMapMovedToStorageClass(name),
				ExpectError: regexp.MustCompile(`Unable to Move Resource State`),
			},
			// Leave the config map under its own address so the test can destroy it.
			{
				Config: testAccStorageClassV1Config_configMap(name),
			},
		},
	})
}

func testAccStorageClassV1Config_configMap(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_config_map_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = "default"
  }
}
`, name)
}

func testAccStorageClassV1Config_configMapMovedToStorageClass(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}

moved {
  from = kubernetes_config_map_v1.test
  to   = kubernetes_storage_class_v1.test
}
`, name)
}

// ─── Moved from SDKv2 Pre-Identity (v2.37.1) ─────────────────────────────────

func TestAccStorageClassV1_MoveStateFromUnversionedPreIdentity_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_basic(name))
}

func TestAccStorageClassV1_MoveStateFromUnversionedPreIdentity_basicGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_generateName(prefix))
}

func TestAccStorageClassV1_MoveStateFromUnversionedPreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_completeName(name))
}

func TestAccStorageClassV1_MoveStateFromUnversionedPreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassMoveState(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_completeGenerateName(prefix))
}
