// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	k8sv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Upgrade tests: state written by a released SDKv2 provider, then planned by this build with
// the same configuration.

// testAccSecretV1Factories is the framework provider alone, or the muxed server when config
// declares a resource that the SDKv2 provider serves (kubernetes_service_account_v1) or a
// provider block (ignore_annotations, ignore_labels), which only the muxed server applies.
func testAccSecretV1Factories(config string) map[string]func() (tfprotov6.ProviderServer, error) {
	if strings.Contains(config, "kubernetes_service_account_v1") || strings.Contains(config, `provider "kubernetes"`) {
		return testAccMuxProtoV6ProviderFactories
	}
	return testAccProtoV6ProviderFactories
}

// secretV1SDKv2ProviderVersion is the last release that served kubernetes_secret_v1 from the
// SDKv2 implementation. (namespace_v1 keeps its own sdkv2ProviderVersion in this package.)
const secretV1SDKv2ProviderVersion = "3.5.0"

// secretV1SDKv2PreIdentityProviderVersion predates resource identity (2.38.0). State it writes
// has no identity, so the upgrade goes through the identity upgrader.
const secretV1SDKv2PreIdentityProviderVersion = "2.37.1"

// secretV1GenerateName is the path of the one-time update an upgrade plans without refresh
// for a Secret configured with name: SDKv2 stored the unset generate_name as "", the
// framework holds it as null (an accepted difference).
const secretV1GenerateName = "metadata.0.generate_name"

// testAccSecretV1Migration applies config under an SDKv2 release, then plans and applies it
// under this build with a normal, refreshing plan, and asserts the planned action and that
// the plan changes exactly changedPaths (none for a no-op). The object keeps its uid (not
// replaced) and resource_version (not modified) either way.
func testAccSecretV1Migration(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType, changedPaths ...string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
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
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccSecretV1Factories(config),
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, action),
						testAccExpectSecretV1ChangedPaths(secretV1Address, changedPaths...),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
		},
	})
}

// testAccSecretV1MigrationNoRefresh is the upgrade as `terraform plan -refresh=false` sees it;
// a refreshing plan rewrites state through Read first and hides a "" vs null mismatch that
// would otherwise plan an update or a replacement.
//
// Step 2 is a PlanOnly step directly after the SDKv2 step. NoRefresh applies to every plan in
// the test case, so both of its plans compare the configuration with the upgraded state
// itself; each must have the given action and change exactly changedPaths. Step 3 applies the
// plan: it must not replace or modify the object, so uid and resource_version stay the same.
func testAccSecretV1MigrationNoRefresh(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType, changedPaths ...string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, action),
		testAccExpectSecretV1ChangedPaths(secretV1Address, changedPaths...),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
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
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccSecretV1Factories(config),
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccSecretV1Factories(config),
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.5.0)

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnly(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

// SDKv2 stored null for `labels = {}` and `annotations = {}`; the framework stores what is
// configured, so the first plan after the upgrade is a one-time, state-only update of the two
// maps (an accepted difference).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_emptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyMetadataMaps(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate,
		"metadata.0.labels", "metadata.0.annotations")
}

// `data = {}` and `binary_data = {}`: SDKv2 stored data as {} (computed from the API) and
// binary_data as null (checked in the SDKv2 step). binary_data is Optional and not Computed,
// so this build must plan the configured {}: a one-time, state-only update of binary_data
// alone, with no write (same resource_version) and the live Secret unchanged. SDKv2 planned
// nothing, because its type system treats null and {} as equal.
// Framework only: SDKv2 cannot pass it. It is the upgrade form of the maintainer's decision
// for immutable-binary_data-null-vs-empty, and needs the matching upgrade allowlist rule
// (upgrade_update, path binary_data, null against {}, as configured).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_emptyDataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyDataMaps(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			// SDKv2 stores binary_data = {} as null.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{}),
			},
			// This build plans the configured {}: an update of binary_data alone, stored as {},
			// with no write and the same object.
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), secretV1EmptyMap),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{}),
			},
		},
	})
}

// An immutable Secret whose binary_data was removed under 3.5.0 in the same apply that set
// immutable = true (in place, as immutable was false before). SDKv2 stored binary_data = {}
// for the removed map (checked in the SDKv2 step), and the Read at the end of its Update
// stored labels = {} and annotations = {}, which the configuration omits. This build plans
// the configured null for all three: a one-time, state-only update of binary_data, labels
// and annotations that must not replace the immutable Secret, with no write and the live
// data unchanged.
// Framework only: SDKv2 cannot pass it (it planned nothing). Same allowlist need as
// _emptyDataMaps.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_immutableBinaryDataRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_immutableBinaryDataRemoved(name)
	live := map[string]string{"username": "admin"}
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			// A mutable Secret with data and binary_data.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccKubernetesSecretV1Config_mutableWithBinaryData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			// binary_data removed and immutable set in one in-place update: SDKv2 stores {}.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), secretV1EmptyMap),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
			// This build plans the configured null: an update of binary_data, labels and
			// annotations ({} written by SDKv2's Update, null configured), stored as null,
			// with no write and no replacement of the immutable Secret.
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data",
							"metadata.0.labels", "metadata.0.annotations"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
		},
	})
}

// immutable = true: an upgrade that planned a data, binary_data or immutable difference would
// replace the Secret (CustomizeDiff ForceNew).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_immutable(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_immutableWithData(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

// A non-default type (ForceNew) must not plan a replacement.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_basicAuthType(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_typeSpecified(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_customType(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_customType(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

// "" values in data, binary_data, a label and an annotation.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyValues(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

// binary_data only: data is not configured and holds what Read returned.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_binaryDataOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_binaryDataOnly(name)
	testAccSecretV1Migration(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

// A Secret created with both write-only maps under 3.5.0: SDKv2 Read never stored data, so the
// payload is not in state. The upgrade must plan nothing and keep both revisions, each its own
// value (1 and 3).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_writeOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_writeOnly(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data_wo_revision", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data_wo_revision", "3"),
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "0"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data.%", "0"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "s3cr3t", "frame.bin": "\x01\x02\x03"}),
				),
			},
			// The first rotation after the upgrade writes both new payloads in place.
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_writeOnlyRotated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data_wo_revision", "2"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data_wo_revision", "4"),
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "0"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data.%", "0"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "rotated", "frame.bin": "\x04\x05\x06"}),
				),
			},
		},
	})
}

// testAccSecretV1MigrationUpdate applies config under an SDKv2 release, plans it under this
// build (no-op), then applies updatedConfig: the first write this build makes to state an
// SDKv2 release wrote. It must be an in-place update with the name known in the plan,
// keep the object, write what is configured and set the identity.
//
// The name the SDKv2 step stored (for generate_name, the full server-generated name) is
// captured, and the planned name and the identity name after the update must equal it, not
// only match namePattern.
func testAccSecretV1MigrationUpdate(t *testing.T, sdkv2Version, config, updatedConfig string, namePattern *regexp.Regexp) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// In state, metadata.name stays the one the SDKv2 release stored.
	sameName := statecheck.CompareValue(compare.ValuesSame())
	// The capture stays for the plan and identity checks: no plugin-testing built-in compares
	// a planned or identity value with a value from an earlier step's state.
	var storedName string
	isStoredName := knownvalue.StringFunc(func(v string) error {
		if storedName == "" || v != storedName {
			return fmt.Errorf("name is not the one the SDKv2 release stored")
		}
		return nil
	})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		// The identity check needs Terraform 1.12.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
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
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(secretV1Address, "metadata.0.name", namePattern),
					func(s *terraform.State) error {
						storedName = s.RootModule().Resources[secretV1Address].Primary.Attributes["metadata.0.name"]
						return nil
					},
				),
			},
			{
				ProtoV6ProviderFactories: testAccSecretV1Factories(config),
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccSecretV1Factories(updatedConfig),
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1Address, secretV1NamePath, isStoredName),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
					statecheck.ExpectIdentityValue(secretV1Address, tfjsonpath.New("namespace"), knownvalue.StringExact("default")),
					statecheck.ExpectIdentityValue(secretV1Address, tfjsonpath.New("name"), isStoredName),
					statecheck.ExpectIdentityValue(secretV1Address, tfjsonpath.New("api_version"), knownvalue.StringExact("v1")),
					statecheck.ExpectIdentityValue(secretV1Address, tfjsonpath.New("kind"), knownvalue.StringExact("Secret")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.TestLabelOne", "updated"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.TestAnnotationOne", "updated"),
					resource.TestCheckResourceAttr(secretV1Address, "timeouts.create", "3m"),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{
						"username":  "root",
						"token":     "abc",
						"raw.bin":   "\x01\x02\x03",
						"extra.bin": "hello",
					}),
				),
			},
		},
	})
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_completeNameUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	updatedConfig := testAccKubernetesSecretV1Config_completeNameUpdated(name)
	namePattern := regexp.MustCompile("^" + name + "$")
	testAccSecretV1MigrationUpdate(t, secretV1SDKv2ProviderVersion, config, updatedConfig, namePattern)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2_completeGenerateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	updatedConfig := testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix)
	namePattern := regexp.MustCompile("^" + prefix)
	testAccSecretV1MigrationUpdate(t, secretV1SDKv2ProviderVersion, config, updatedConfig, namePattern)
}

// A service-account-token Secret: data holds the controller-written token, and the
// controller's kubernetes.io/service-account.uid annotation is filtered. After the first
// Read by this build, state still holds the token (equal to the live one), the configured
// service-account.name annotation is the only annotation, and nothing is planned.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_serviceAccountToken(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_service_account_token(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
						testAccExpectSecretV1ChangedPaths(secretV1Address),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, secretV1AnnotationsPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"kubernetes.io/service-account.name": knownvalue.StringExact(name),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					// A token is in state, and every data key in state equals the live one.
					resource.TestCheckResourceAttrSet(secretV1Address, "data.token"),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
				),
			},
		},
	})
}

// A Secret deleted outside Terraform right after the upgrade: the first Read by this build
// finds it gone, removes it from state, and the plan creates it again. State written by 3.5.0
// carries an identity.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_disappears(t *testing.T) {
	testAccSecretV1MigrationDisappears(t, secretV1SDKv2ProviderVersion)
}

// As _disappears, from 2.37.1 state, which has no identity at all: Read on the missing object
// must still end without "Missing Resource Identity After Read" (Terraform 1.12 and later),
// and before 1.12 no identity is involved.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_disappears(t *testing.T) {
	testAccSecretV1MigrationDisappears(t, secretV1SDKv2PreIdentityProviderVersion)
}

// testAccSecretV1MigrationDisappears applies a Secret under an SDKv2 release, deletes it
// outside Terraform, and expects this build to plan and apply its creation.
func testAccSecretV1MigrationDisappears(t *testing.T, sdkv2Version string) {
	t.Helper()
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_withData(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2Version,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
			},
			// Delete in this step's PreConfig, not in the SDKv2 step's Check: there the SDKv2
			// provider could refresh the object out of state, and the create plan below would
			// pass without this build's Read seeing the 404.
			{
				PreConfig: func() {
					if err := testAccKubernetesSecretV1DeleteOutOfBand("default", name)(nil); err != nil {
						t.Fatal(err)
					}
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionCreate),
					},
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin", "password": "s3cr3t"}),
			},
		},
	})
}

// A Secret created outside Terraform and imported under 3.5.0, with nothing else applied:
// SDKv2 Read never sets wait_for_service_account_token, so state holds it unset, and it
// stores labels = {} and annotations = {}, which the configuration omits. The framework's Read
// stores the default true for the unset argument, so with wait_for_service_account_token =
// false configured the upgrade plans a one-time, state-only update of labels, annotations
// ({} -> null) and wait_for_service_account_token (true -> false), with no write. Removing the
// argument then plans the in-place change back to the default true.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_imported(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	importedConfig := testAccKubernetesSecretV1Config_importedNoWait(name)
	updatedConfig := testAccKubernetesSecretV1Config_imported(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					testAccKubernetesSecretV1CreateOutOfBand(t, "default", name, map[string]string{"username": "admin"})
				},
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: importedConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   importedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "metadata.0.labels", "metadata.0.annotations", "wait_for_service_account_token"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "wait_for_service_account_token", "true"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// Upgrade from SDKv2 (v3.5.0), planned with -refresh=false

// SDKv2 stored an unset generate_name as ""; the framework holds it as null, so shapes
// configured with name plan a one-time, state-only update of generate_name (an accepted
// difference).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnly(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_emptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyMetadataMaps(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate,
		secretV1GenerateName, "metadata.0.labels", "metadata.0.annotations")
}

// The generate_name update on an immutable Secret must stay in place: generate_name is not in
// the CustomizeDiff list that forces a replacement.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_immutable(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_immutableWithData(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

// The shapes below have no accepted difference other than generate_name: "" values,
// binary_data alone, a ForceNew type and a controller-filled token must plan exactly the
// one-time generate_name update, nothing else and no replacement. (`binary_data = {}` and a
// removed binary_data also plan binary_data; see _emptyDataMaps and
// _immutableBinaryDataRemoved.)

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyValues(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

// `data = {}` and `binary_data = {}` without refresh: SDKv2 stored binary_data as null
// (checked), so besides generate_name the plan holds the configured {} for binary_data, a
// state-only update; data ({} in state and in the configuration) does not change. After the
// apply binary_data is {}, nothing was written and the next plan is empty.
// Framework only: SDKv2 cannot pass it (see _UpgradeFromSDKV2_emptyDataMaps).
func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_emptyDataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyDataMaps(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data"),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			// SDKv2 stores binary_data = {} as null.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{}),
			},
			// Both plans of this PlanOnly step compare the configuration with the upgraded
			// state itself.
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data"),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data"),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectUpdate,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), secretV1EmptyMap),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{}),
			},
		},
	})
}

// _UpgradeFromSDKV2_immutableBinaryDataRemoved without refresh: generate_name, binary_data,
// labels and annotations ({} written by SDKv2's Update, null configured) change once in
// place; the immutable Secret is not replaced.
// Framework only: SDKv2 cannot pass it.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_immutableBinaryDataRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_immutableBinaryDataRemoved(name)
	live := map[string]string{"username": "admin"}
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data",
			"metadata.0.labels", "metadata.0.annotations"),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			// A mutable Secret with data and binary_data.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccKubernetesSecretV1Config_mutableWithBinaryData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			// binary_data removed and immutable set in one in-place update: SDKv2 stores {}.
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), secretV1EmptyMap),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
			// Both plans of this PlanOnly step compare the configuration with the upgraded
			// state itself.
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data",
							"metadata.0.labels", "metadata.0.annotations"),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName, "binary_data",
							"metadata.0.labels", "metadata.0.annotations"),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectUpdate,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
		},
	})
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_binaryDataOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_binaryDataOnly(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_basicAuthType(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_typeSpecified(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_customType(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_customType(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_serviceAccountToken(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_service_account_token(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2ProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

// Both write-only maps under 3.5.0, planned without refresh: only the generate_name update;
// the revisions stay, the payload stays out of state, and the live bytes are not rewritten.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2NoRefresh_writeOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_writeOnly(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, secretV1GenerateName),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectUpdate,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data_wo_revision", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data_wo_revision", "3"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "s3cr3t", "frame.bin": "\x01\x02\x03"}),
				),
			},
		},
	})
}

// Upgrade from SDKv2 (v2.37.1, before resource identity)

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnly(name)
	testAccSecretV1Migration(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	testAccSecretV1Migration(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	testAccSecretV1Migration(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	testAccSecretV1Migration(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

// The state 2.37.1 wrote has no identity: the first update must set it.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_completeNameUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	updatedConfig := testAccKubernetesSecretV1Config_completeNameUpdated(name)
	namePattern := regexp.MustCompile("^" + name + "$")
	testAccSecretV1MigrationUpdate(t, secretV1SDKv2PreIdentityProviderVersion, config, updatedConfig, namePattern)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentity_completeGenerateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	updatedConfig := testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix)
	namePattern := regexp.MustCompile("^" + prefix)
	testAccSecretV1MigrationUpdate(t, secretV1SDKv2PreIdentityProviderVersion, config, updatedConfig, namePattern)
}

// Upgrade from SDKv2 (v2.37.1), planned with -refresh=false: the same one-time generate_name
// update as from 3.5.0, on state that has no identity.

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentityNoRefresh_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnly(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentityNoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeName(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionUpdate, secretV1GenerateName)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentityNoRefresh_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentityNoRefresh_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_UpgradeFromSDKV2PreIdentityNoRefresh_emptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesSecretV1Config_emptyMetadataMaps(name)
	testAccSecretV1MigrationNoRefresh(t, secretV1SDKv2PreIdentityProviderVersion, config, plancheck.ResourceActionUpdate,
		secretV1GenerateName, "metadata.0.labels", "metadata.0.annotations")
}

// Labels and annotations added outside Terraform that the provider filters (an ignore_labels /
// ignore_annotations pattern, and example.kubernetes.io) are on the object when it is
// upgraded. The upgrade plans nothing, and the first update this build makes changes the
// managed keys only: the filtered keys stay on the live object.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_ignoredMetadataSurvivesUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	externalLabels := map[string]string{
		"ignored.example/external":    "yes",
		"example.kubernetes.io/owner": "outside",
	}
	externalAnnotations := map[string]string{
		"skip.example/external":       "yes",
		"example.kubernetes.io/owner": "outside",
	}
	updatedLiveLabels := map[string]string{
		"managed":                     "two",
		"ignored.example/configured":  "b",
		"ignored.example/external":    "yes",
		"example.kubernetes.io/owner": "outside",
	}
	updatedLiveAnnotations := map[string]string{
		"note":                        "two",
		"skip.example/configured":     "b",
		"skip.example/external":       "yes",
		"example.kubernetes.io/owner": "outside",
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccKubernetesSecretV1Config_ignoreMetadata(name, "one", "a"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectMetadata(t, "default", name, externalLabels, externalAnnotations)
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_ignoreMetadata(name, "one", "a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_ignoreMetadata(name, "two", "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.managed", "two"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.note", "two"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.ignored.example/configured", "b"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.skip.example/configured", "b"),
					// The live object holds the updated configured keys (also the ones that
					// match an ignore pattern) next to the external ones, and nothing else.
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name, updatedLiveLabels, updatedLiveAnnotations),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
				),
			},
		},
	})
}

// A Secret in a namespace other than "default", upgraded from 3.5.0: the upgrade plans
// nothing, and the first update keeps the object and sets the identity with that namespace.
func TestAccKubernetesSecretV1_UpgradeFromSDKV2_namespacedUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccKubernetesSecretV1Namespace(t, namespace) },
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccKubernetesSecretV1Config_namespaced(name, namespace),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_namespaced(name, namespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
						testAccExpectSecretV1ChangedPaths(secretV1Address),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_namespacedWithLabel(name, namespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectIdentity(secretV1Address, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact(namespace),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("Secret"),
					}),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "id", namespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.app", "mig"),
					testAccCheckKubernetesSecretV1DataByName(namespace, name, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// testAccKubernetesSecretV1CreateOutOfBand creates an Opaque Secret outside Terraform, as
// `kubectl create secret generic <name> --from-literal=<key>=<value>...` would, and returns
// its uid. A fallback cleanup for that object (by uid) is registered at once, so an import
// that fails leaves nothing behind; it runs after CheckDestroy.
func testAccKubernetesSecretV1CreateOutOfBand(t *testing.T, namespace, name string, data map[string]string) string {
	t.Helper()
	return testAccKubernetesSecretV1CreateOutOfBandSecret(t, namespace, name, data, false)
}

// testAccKubernetesSecretV1CreateOutOfBandImmutable is testAccKubernetesSecretV1CreateOutOfBand
// for a Secret with immutable = true.
func testAccKubernetesSecretV1CreateOutOfBandImmutable(t *testing.T, namespace, name string, data map[string]string) string {
	t.Helper()
	return testAccKubernetesSecretV1CreateOutOfBandSecret(t, namespace, name, data, true)
}

func testAccKubernetesSecretV1CreateOutOfBandSecret(t *testing.T, namespace, name string, data map[string]string, immutable bool) string {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	secret := &k8sv1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Type:       k8sv1.SecretTypeOpaque,
		Data:       map[string][]byte{},
	}
	if immutable {
		secret.Immutable = &immutable
	}
	for k, v := range data {
		secret.Data[k] = []byte(v)
	}
	out, err := conn.CoreV1().Secrets(namespace).Create(context.Background(), secret, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create Secret %s/%s: %v", namespace, name, err)
	}
	testAccKubernetesSecretV1CleanupUID(t, namespace, name, string(out.UID))
	return string(out.UID)
}

// HCL configurations shared by the upgrade and move tests

func testAccKubernetesSecretV1Config_emptyMetadataMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name        = %q
    labels      = {}
    annotations = {}
  }

  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_emptyDataMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data        = {}
  binary_data = {}
}
`, name)
}

func testAccKubernetesSecretV1Config_mutableWithBinaryData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableBinaryDataRemoved(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_emptyValues(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      "empty-label" = ""
    }

    annotations = {
      "example.com/empty" = ""
    }
  }

  data = {
    "empty-value" = ""
    username      = "admin"
  }

  binary_data = {
    "empty.bin" = ""
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }
}
`, name)
}

// testAccKubernetesSecretV1Config_writeOnly sets both write-only maps with their revisions,
// and a label and an annotation (see testAccKubernetesSecretV1Config_dataWoRevision). The two
// revisions differ (1 and 3), so a conversion that swaps them or copies one into the other
// shows.
func testAccKubernetesSecretV1Config_writeOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = 1
  data_wo = {
    password = "s3cr3t"
  }

  binary_data_wo_revision = 3
  binary_data_wo = {
    "frame.bin" = "AQID"
  }
}
`, name)
}

// testAccKubernetesSecretV1Config_writeOnlyRotated is testAccKubernetesSecretV1Config_writeOnly
// with new payloads and both revisions raised (to 2 and 4, still different).
func testAccKubernetesSecretV1Config_writeOnlyRotated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = 2
  data_wo = {
    password = "rotated"
  }

  binary_data_wo_revision = 4
  binary_data_wo = {
    "frame.bin" = "BAUG"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_importedNoWait(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    username = "admin"
  }

  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_imported(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    username = "admin"
  }
}
`, name)
}
