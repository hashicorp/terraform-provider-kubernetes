// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"reflect"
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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Move tests: state of the deprecated kubernetes_secret alias, written by a released SDKv2
// provider, moved to kubernetes_secret_v1 with a `moved` block. SDKv2 cannot move state
// across types, so these fail until kubernetes_secret_v1 is served by the framework with
// MoveState. Cross-type `moved` needs Terraform 1.8.

const secretAliasAddress = "kubernetes_secret.test"

// testAccSecretV1MoveTarget appends the moved block to a kubernetes_secret_v1 configuration.
func testAccSecretV1MoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_secret.test
  to   = kubernetes_secret_v1.test
}
`
}

// Terraform core drops the sensitive marks when it moves state from kubernetes_secret to
// kubernetes_secret_v1. Until a refresh reads the object again, a plan without refresh shows
// an in-place update that changes no attribute value; a normal (refreshing) plan is empty.
// This is Terraform behaviour, not the provider's.
//
// A PlanOnly step runs the plan without refresh first, then the refreshing plan. plugin-testing
// has no setting for "the first plan is not empty, the second is": with ExpectNonEmptyPlan the
// step fails with this error when the refreshing plan is empty, so the step expects exactly
// that error, after both plans passed their plan checks (a failed check is a different error).
var secretV1EmptyRefreshPlan = regexp.MustCompile(`Expected a non-empty plan, but got an empty refresh plan`)

// testAccSecretV1MoveMarksOnlyUpdate is the plan without refresh right after the move of a
// Secret whose refreshing plan is empty: an update that changes no attribute value.
func testAccSecretV1MoveMarksOnlyUpdate() []plancheck.PlanCheck {
	return []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address),
	}
}

// testAccSecretV1MoveState applies sourceConfig (kubernetes_secret) under an SDKv2 release,
// plans the move without applying it (PlanOnly), then applies it. Each refreshing plan has
// the given action and changes exactly changedPaths (none for a no-op). The plan without
// refresh is the same, except that for a no-op it is the update that only restores the
// sensitive marks (see secretV1EmptyRefreshPlan). The object keeps its uid (not replaced) and
// resource_version (not modified).
func testAccSecretV1MoveState(t *testing.T, sdkv2Version, sourceConfig, targetConfig string, action plancheck.ResourceActionType, changedPaths ...string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, action),
		testAccExpectSecretV1ChangedPaths(secretV1Address, changedPaths...),
	}
	expectNoRefresh := expectAction
	var expectError *regexp.Regexp
	if action == plancheck.ResourceActionNoop {
		expectNoRefresh = testAccSecretV1MoveMarksOnlyUpdate()
		expectError = secretV1EmptyRefreshPlan
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2Version,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretAliasAddress, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ExpectError:              expectError,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectNoRefresh,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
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

// Moved from SDKv2 (v3.5.0)

func TestAccKubernetesSecretV1_MoveStateFromUnversioned_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_requiredOnly(name)
	baseConfig := testAccKubernetesSecretV1Config_requiredOnly(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversioned_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_requiredOnlyGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversioned_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeName(name)
	baseConfig := testAccKubernetesSecretV1Config_completeName(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversioned_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

// SDKv2 stored null for `labels = {}` and `annotations = {}`, so the first plan after the move
// updates state to `{}`. This one-time, state-only update is an accepted difference.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_emptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_emptyMetadataMaps(name)
	baseConfig := testAccKubernetesSecretV1Config_emptyMetadataMaps(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionUpdate,
		"metadata.0.labels", "metadata.0.annotations")
}

// The immutable flag and the stored data must move as they are: a difference would replace
// the Secret.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_immutable(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_immutableWithData(name)
	baseConfig := testAccKubernetesSecretV1Config_immutableWithData(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2ProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

// An immutable Secret whose binary_data was removed under 3.5.0 in the same apply that set
// immutable = true: SDKv2 stored binary_data = {} (checked). After the move this build plans
// the configured null, a state-only update of binary_data alone, which must not replace the
// immutable Secret; nothing is written and the live data stays. Framework only: SDKv2 cannot
// move state at all, and the binary_data update needs the same allowlist rule as
// _UpgradeFromSDKV2_immutableBinaryDataRemoved.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_immutableBinaryDataRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	baseConfig := testAccKubernetesSecretV1Config_immutableBinaryDataRemoved(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	live := map[string]string{"username": "admin"}
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data"),
	}
	sdkv2 := map[string]resource.ExternalProvider{
		"kubernetes": {
			VersionConstraint: secretV1SDKv2ProviderVersion,
			Source:            "hashicorp/kubernetes",
		},
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2,
				Config:            testAccKubernetesSecretConfig_mutableWithBinaryData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
				},
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
			},
			{
				ExternalProviders: sdkv2,
				Config:            testAccKubernetesSecretConfig_immutableBinaryDataRemoved(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretAliasAddress, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretAliasAddress, tfjsonpath.New("binary_data"), secretV1EmptyMap),
				},
				Check: testAccCheckKubernetesSecretV1DataByName("default", name, live),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data"),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data"),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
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

// Both write-only revisions move with the state, each its own value (1 and 3, so a swap or a
// copy of one into the other shows); the payload was never in it and must not
// appear in the moved state (write-only maps and both readable maps null), and the live bytes
// are not rewritten. Write-only arguments need Terraform 1.11.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_writeOnly(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_writeOnly(name)
	baseConfig := testAccKubernetesSecretV1Config_writeOnly(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectNoop := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
		testAccExpectSecretV1ChangedPaths(secretV1Address),
	}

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
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretAliasAddress, secretV1ResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				// The plan without refresh is the update that only restores the sensitive
				// marks; the refreshing plan is empty (see secretV1EmptyRefreshPlan).
				ExpectNonEmptyPlan: true,
				ExpectError:        secretV1EmptyRefreshPlan,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  testAccSecretV1MoveMarksOnlyUpdate(),
					PostApplyPostRefresh: expectNoop,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectNoop,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo_revision"), knownvalue.Int64Exact(3)),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "s3cr3t", "frame.bin": "\x01\x02\x03"}),
			},
		},
	})
}

// SDKv2 stores 0 for a write-only revision removed from the configuration. Removing data_wo
// and data_wo_revision under SDKv2 leaves data_wo_revision = 0 in state; the move turns it into
// null (as Read does), so the plan after the move changes nothing and writes nothing.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_removedRevision(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	targetConfig := testAccSecretV1MoveTarget(testAccKubernetesSecretV1Config_binaryWriteOnly(name))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectNoop := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
		testAccExpectSecretV1ChangedPaths(secretV1Address),
	}
	sdkv2 := map[string]resource.ExternalProvider{
		"kubernetes": {VersionConstraint: secretV1SDKv2ProviderVersion, Source: "hashicorp/kubernetes"},
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2,
				Config:            testAccKubernetesSecretConfig_writeOnly(name),
				Check:             testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
			},
			{
				ExternalProviders: sdkv2,
				Config:            testAccKubernetesSecretConfig_binaryWriteOnly(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretAliasAddress, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretAliasAddress, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(0)),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ExpectError:              secretV1EmptyRefreshPlan,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  testAccSecretV1MoveMarksOnlyUpdate(),
					PostApplyPostRefresh: expectNoop,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectNoop,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo_revision"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo_revision"), knownvalue.Int64Exact(3)),
				},
			},
		},
	})
}

// Labels and annotations the provider filters (an ignore_labels / ignore_annotations pattern,
// and example.kubernetes.io) are on the object when its state is moved. The move plans nothing,
// and the first update this build makes changes the managed keys only: the filtered keys stay
// on the live object.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_ignoredMetadataSurvivesUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	baseConfig := testAccKubernetesSecretV1Config_ignoreMetadata(name, "one", "a")
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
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
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAccKubernetesSecretConfig_ignoreMetadata(name),
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
				},
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectMetadata(t, "default", name, externalLabels, externalAnnotations)
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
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
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.managed", "two"),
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

// After moving a generate_name object, the move and the next update must plan id and
// metadata.name known and equal to the name SDKv2 generated (not just any name with the
// prefix), and must not replace the object.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_generateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	updatedConfig := testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix)
	namePattern := regexp.MustCompile("^" + prefix)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// In state, metadata.name stays the one the SDKv2 release generated.
	sameName := statecheck.CompareValue(compare.ValuesSame())
	// The name the SDKv2 release generated, captured in the first step: the planned name and
	// id after the move must be exactly that object's, not any name with the prefix. The
	// capture stays because no plugin-testing built-in compares a planned (or identity) value
	// with a value from an earlier step's state.
	var storedName string
	isStoredName := knownvalue.StringFunc(func(v string) error {
		if storedName == "" || v != storedName {
			return fmt.Errorf("name is not the one the SDKv2 release generated")
		}
		return nil
	})
	isStoredID := knownvalue.StringFunc(func(v string) error {
		if storedName == "" || v != "default/"+storedName {
			return fmt.Errorf("id is not default/<the name the SDKv2 release generated>")
		}
		return nil
	})
	captureName := func(s *terraform.State) error {
		storedName = s.RootModule().Resources[secretAliasAddress].Primary.Attributes["metadata.0.name"]
		if !namePattern.MatchString(storedName) {
			return fmt.Errorf("generated name %q does not start with %q", storedName, prefix)
		}
		return nil
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
					captureName,
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameName.AddStateValue(secretAliasAddress, secretV1NamePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("id"), isStoredID),
						plancheck.ExpectKnownValue(secretV1Address, secretV1NamePath, isStoredName),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("id"), isStoredID),
						plancheck.ExpectKnownValue(secretV1Address, secretV1NamePath, isStoredName),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.TestLabelOne", "updated"),
					resource.TestCheckResourceAttr(secretV1Address, "data.username", "root"),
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

// A kubernetes_secret in a namespace other than "default", moved to kubernetes_secret_v1: the
// move plans nothing, keeps the object (same uid) and keeps the namespace in id, metadata and
// identity. A label update then reaches that same object in that namespace. A mover that
// assumed "default" would plan a different object.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_namespacedUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_namespaced(name, namespace)
	baseConfig := testAccKubernetesSecretV1Config_namespaced(name, namespace)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	identity := map[string]knownvalue.Check{
		"namespace":   knownvalue.StringExact(namespace),
		"name":        knownvalue.StringExact(name),
		"api_version": knownvalue.StringExact("v1"),
		"kind":        knownvalue.StringExact("Secret"),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		// The identity checks need Terraform 1.12.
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
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
					resource.TestCheckResourceAttr(secretAliasAddress, "id", namespace+"/"+name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
						testAccExpectSecretV1ChangedPaths(secretV1Address),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("id"), knownvalue.StringExact(namespace+"/"+name)),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectIdentity(secretV1Address, identity),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "id", namespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.namespace", namespace),
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccKubernetesSecretV1Config_namespacedWithLabel(name, namespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "metadata.0.labels"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectIdentity(secretV1Address, identity),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "id", namespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.app", "mig"),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
					testAccCheckKubernetesSecretV1LiveMetadataExact(namespace, name, map[string]string{"app": "mig"}, map[string]string{}),
					testAccCheckKubernetesSecretV1DataByName(namespace, name, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// testAccSecretV1MoveStateIdentity applies a kubernetes_secret under the given SDKv2 release
// and moves it to kubernetes_secret_v1. The move itself must give the moved state the
// kubernetes_secret_v1 identity: the plan without refresh, which shows the moved state before
// Read sees it, must carry that identity as its prior identity. A refreshing plan cannot show
// this, because Read sets the identity again. After the apply the identity in state is the
// same. Identity is visible in plans and state only from Terraform 1.12.
func testAccSecretV1MoveStateIdentity(t *testing.T, sdkv2Version, name string) {
	t.Helper()

	sourceConfig := testAccKubernetesSecretConfig_requiredOnly(name)
	baseConfig := testAccKubernetesSecretV1Config_requiredOnly(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	identity := map[string]string{
		"namespace":   "default",
		"name":        name,
		"api_version": "v1",
		"kind":        "Secret",
	}
	noRefreshPlan := append(testAccSecretV1MoveMarksOnlyUpdate(),
		testAccExpectSecretV1PriorIdentity(secretV1Address, identity))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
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
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
			},
			// The move, planned without applying it. See secretV1EmptyRefreshPlan for the
			// expected error.
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ExpectError:              secretV1EmptyRefreshPlan,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: noRefreshPlan,
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(secretV1Address, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact("default"),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("Secret"),
					}),
				},
			},
		},
	})
}

// testAccExpectSecretV1PriorIdentity checks the identity a planned change starts from (the
// plan's before_identity): exactly the given attributes. Terraform before 1.12 writes no
// identity into the plan, so callers skip those versions.
func testAccExpectSecretV1PriorIdentity(address string, want map[string]string) plancheck.PlanCheck {
	return secretV1PriorIdentityCheck{address: address, want: want}
}

type secretV1PriorIdentityCheck struct {
	address string
	want    map[string]string
}

func (c secretV1PriorIdentityCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		got, ok := rc.Change.BeforeIdentity.(map[string]any)
		if !ok {
			resp.Error = fmt.Errorf("%s: the plan has no prior identity (before_identity = %v)", c.address, rc.Change.BeforeIdentity)
			return
		}
		want := map[string]any{}
		for k, v := range c.want {
			want[k] = v
		}
		if !reflect.DeepEqual(got, want) {
			resp.Error = fmt.Errorf("%s: prior identity %v, want %v", c.address, got, want)
		}
		return
	}
	resp.Error = fmt.Errorf("%s: not in the plan", c.address)
}

// The SDKv2 alias state written by 3.5.0 has an identity; after the move the identity must be
// the kubernetes_secret_v1 one.
func TestAccKubernetesSecretV1_MoveStateFromUnversioned_identity(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccSecretV1MoveStateIdentity(t, secretV1SDKv2ProviderVersion, name)
}

// MoveState must accept only kubernetes_secret. A move from any other type is refused, rather
// than accepting state decoded with the wrong shape.
func TestAccKubernetesSecretV1_MoveStateFromOtherTypeIsRejected(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretV1Config_configMap(name)
	targetConfig := testAccKubernetesSecretV1Config_configMapMovedToSecret(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				Config: sourceConfig,
				// Fallback cleanup (after CheckDestroy): if the move step fails in another
				// way, the config map can be left in the cluster.
				Check: func(s *terraform.State) error {
					uid := s.RootModule().Resources["kubernetes_config_map_v1.test"].Primary.Attributes["metadata.0.uid"]
					t.Cleanup(func() {
						conn, err := mainClientset()
						if err != nil {
							t.Error(err)
							return
						}
						opts := metav1.DeleteOptions{Preconditions: metav1.NewUIDPreconditions(uid)}
						err = conn.CoreV1().ConfigMaps("default").Delete(context.Background(), name, opts)
						if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
							t.Errorf("delete ConfigMap default/%s: %v", name, err)
						}
					})
					return nil
				},
			},
			{
				Config:      targetConfig,
				ExpectError: regexp.MustCompile(`Unable to Move Resource State`),
			},
			// Leave the config map under its own address so the test can destroy it.
			{
				Config: sourceConfig,
			},
		},
	})
}

// testAccSecretV1ForkProviderFactories serves the muxed provider twice: as "kubernetes"
// (registry.terraform.io/hashicorp/kubernetes) and as "kubernetesfork"
// (registry.terraform.io/hashicorp/kubernetesfork), a provider that has a kubernetes_secret
// type but is not this provider.
var testAccSecretV1ForkProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes":     testAccMuxProtoV6ProviderFactories["kubernetes"],
	"kubernetesfork": testAccMuxProtoV6ProviderFactories["kubernetes"],
}

// MoveState must accept kubernetes_secret only from this provider. A kubernetes_secret of
// another provider (here the same code under another address) is refused: its state need not
// have the shape MoveState decodes.
func TestAccKubernetesSecretV1_MoveStateFromOtherProviderIsRejected(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_forkProvider(name)
	targetConfig := testAccSecretV1MoveTarget(testAccKubernetesSecretV1Config_requiredOnly(name))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccSecretV1ForkProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move succeeds.
				Check: testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
			},
			{
				Config:      targetConfig,
				ExpectError: regexp.MustCompile(`(?s)Unable to Move Resource State.*kubernetesfork`),
			},
			// Leave the Secret under its own address so the test can destroy it.
			{
				Config: sourceConfig,
			},
		},
	})
}

// Moved from SDKv2 (v2.37.1, before resource identity)

func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_requiredOnly(name)
	baseConfig := testAccKubernetesSecretV1Config_requiredOnly(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2PreIdentityProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_requiredOnlyGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2PreIdentityProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeName(name)
	baseConfig := testAccKubernetesSecretV1Config_completeName(name)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2PreIdentityProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	testAccSecretV1MoveState(t, secretV1SDKv2PreIdentityProviderVersion, sourceConfig, targetConfig, plancheck.ResourceActionNoop)
}

// State 2.37.1 wrote has no identity (and no source identity reaches the mover); the move
// itself must build the kubernetes_secret_v1 identity.
func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_identity(t *testing.T) {
	name := fmt.Sprintf("tf-move-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccSecretV1MoveStateIdentity(t, secretV1SDKv2PreIdentityProviderVersion, name)
}

// State 2.37.1 wrote has no identity. After the move, the first update must stay in place
// with id and metadata.name known in the plan and equal to the name SDKv2 generated, and must
// leave the kubernetes_secret_v1 identity with that exact name in state (visible from
// Terraform 1.12).
func TestAccKubernetesSecretV1_MoveStateFromUnversionedPreIdentity_generateNameUpdate(t *testing.T) {
	prefix := fmt.Sprintf("tf-move-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sourceConfig := testAccKubernetesSecretConfig_completeGenerateName(prefix)
	baseConfig := testAccKubernetesSecretV1Config_completeGenerateName(prefix)
	targetConfig := testAccSecretV1MoveTarget(baseConfig)
	updatedConfig := testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix)
	namePattern := regexp.MustCompile("^" + prefix)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// In state, metadata.name stays the one the SDKv2 release generated.
	sameName := statecheck.CompareValue(compare.ValuesSame())
	// The name the SDKv2 release generated, captured in the first step: the planned name and
	// id after the move must be exactly that object's, not any name with the prefix. The
	// capture stays because no plugin-testing built-in compares a planned (or identity) value
	// with a value from an earlier step's state.
	var storedName string
	isStoredName := knownvalue.StringFunc(func(v string) error {
		if storedName == "" || v != storedName {
			return fmt.Errorf("name is not the one the SDKv2 release generated")
		}
		return nil
	})
	isStoredID := knownvalue.StringFunc(func(v string) error {
		if storedName == "" || v != "default/"+storedName {
			return fmt.Errorf("id is not default/<the name the SDKv2 release generated>")
		}
		return nil
	})
	captureName := func(s *terraform.State) error {
		storedName = s.RootModule().Resources[secretAliasAddress].Primary.Attributes["metadata.0.name"]
		if !namePattern.MatchString(storedName) {
			return fmt.Errorf("generated name %q does not start with %q", storedName, prefix)
		}
		return nil
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: secretV1SDKv2PreIdentityProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sourceConfig,
				// Fallback cleanup by uid (after CheckDestroy) in case the move fails.
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesSecretV1CleanupFromState(t, secretAliasAddress),
					captureName,
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretAliasAddress, secretV1UIDPath),
					sameName.AddStateValue(secretAliasAddress, secretV1NamePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("id"), isStoredID),
						plancheck.ExpectKnownValue(secretV1Address, secretV1NamePath, isStoredName),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					sameName.AddStateValue(secretV1Address, secretV1NamePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("id"), isStoredID),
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
					resource.TestCheckResourceAttr(secretV1Address, "data.username", "root"),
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

// HCL configurations for the deprecated kubernetes_secret alias: the same shapes as the
// kubernetes_secret_v1 configurations of the same name.

func testAccKubernetesSecretConfig_requiredOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccKubernetesSecretConfig_requiredOnlyGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    generate_name = %q
  }
}
`, prefix)
}

func testAccKubernetesSecretConfig_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    name      = %q
    namespace = "default"

    labels = {
      TestLabelOne       = "one"
      "example.com/team" = "a"
    }

    annotations = {
      TestAnnotationOne  = "one"
      "example.com/note" = "first"
    }
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = false

  timeouts {
    create = "2m"
  }
}
`, name)
}

func testAccKubernetesSecretConfig_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    generate_name = %q
    namespace     = "default"

    labels = {
      TestLabelOne       = "one"
      "example.com/team" = "a"
    }

    annotations = {
      TestAnnotationOne  = "one"
      "example.com/note" = "first"
    }
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = false

  timeouts {
    create = "2m"
  }
}
`, prefix)
}

func testAccKubernetesSecretConfig_emptyMetadataMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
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

func testAccKubernetesSecretConfig_immutableWithData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretConfig_mutableWithBinaryData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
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

func testAccKubernetesSecretConfig_immutableBinaryDataRemoved(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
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

func testAccKubernetesSecretConfig_namespaced(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  metadata {
    name      = %q
    namespace = %q
  }

  data = {
    username = "admin"
  }
}
`, name, namespace)
}

func testAccKubernetesSecretConfig_writeOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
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

// testAccKubernetesSecretConfig_binaryWriteOnly is testAccKubernetesSecretConfig_writeOnly
// without data_wo and data_wo_revision.
func testAccKubernetesSecretConfig_binaryWriteOnly(name string) string {
	return strings.Replace(testAccKubernetesSecretV1Config_binaryWriteOnly(name), `"kubernetes_secret_v1"`, `"kubernetes_secret"`, 1)
}

// testAccKubernetesSecretV1Config_binaryWriteOnly is testAccKubernetesSecretV1Config_writeOnly
// without data_wo and data_wo_revision.
func testAccKubernetesSecretV1Config_binaryWriteOnly(name string) string {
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

  binary_data_wo_revision = 3
  binary_data_wo = {
    "frame.bin" = "AQID"
  }
}
`, name)
}

// testAccKubernetesSecretConfig_ignoreMetadata is testAccKubernetesSecretV1Config_ignoreMetadata
// (managed "one", configured "a") for the alias.
func testAccKubernetesSecretConfig_ignoreMetadata(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^skip\\.example/"]
  ignore_labels      = ["^ignored\\.example/"]
}

resource "kubernetes_secret" "test" {
  metadata {
    name = %q

    labels = {
      managed                      = "one"
      "ignored.example/configured" = "a"
    }

    annotations = {
      note                      = "one"
      "skip.example/configured" = "a"
    }
  }

  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_configMap(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_configMapMovedToSecret(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}

moved {
  from = kubernetes_config_map_v1.test
  to   = kubernetes_secret_v1.test
}
`, name)
}

// testAccKubernetesSecretConfig_forkProvider is a kubernetes_secret served by the provider
// "kubernetesfork" (see testAccSecretV1ForkProviderFactories).
func testAccKubernetesSecretConfig_forkProvider(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret" "test" {
  provider = kubernetesfork

  metadata {
    name = %q
  }
}
`, name)
}
