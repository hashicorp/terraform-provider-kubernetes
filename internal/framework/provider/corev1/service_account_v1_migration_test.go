// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Migration tests: state written by released SDKv2 providers, upgraded in place under the
// same resource type by the local Framework build. No MoveState runs here: the Framework
// decodes SDKv2 schema-0 state itself.
//
// Moves from the deprecated kubernetes_service_account alias are in
// service_account_v1_move_test.go, and the default ServiceAccount's tests are in
// default_service_account_v1_migration_test.go. All of them use the HCL functions here.

// serviceAccountSDKv2Version is a release that served both ServiceAccount resources from
// SDKv2. The per-shape tests start from it.
const serviceAccountSDKv2Version = "3.5.0"

// serviceAccountSDKv2PreIdentityVersion predates resource identity, which shipped in 2.38.0.
// Its state has no identity, so the upgrade builds one rather than carrying it across.
const serviceAccountSDKv2PreIdentityVersion = "2.37.1"

// serviceAccountReleasedVersions are the releases the fully populated shape starts from.
var serviceAccountReleasedVersions = []string{serviceAccountSDKv2Version, "3.4.0", "3.3.0", serviceAccountSDKv2PreIdentityVersion}

const serviceAccountResourceName = "kubernetes_service_account_v1.test"

var (
	serviceAccountNamePath            = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	serviceAccountUIDPath             = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	serviceAccountResourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
)

func serviceAccountReleased(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{"kubernetes": {Source: "hashicorp/kubernetes", VersionConstraint: "= " + version}}
}

func testAccServiceAccountV1MigrationName() string {
	return fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

func testAccServiceAccountV1MigrationPrefix() string {
	return fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

// testAccServiceAccountV1Migration applies config with a released SDKv2 provider, then plans
// it with the local build after a refresh. The UID and resource_version must not change: any
// one-time update after an upgrade is state-only, never a write or a replacement.
func testAccServiceAccountV1Migration(t *testing.T, sdkv2Version, config string, preApply plancheck.PlanCheck) {
	t.Helper()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   config,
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

// testAccServiceAccountV1MigrationGenerateNameUpdate covers an account named by
// generate_name. name is server-assigned, Optional+Computed and RequiresReplace: if the
// upgrade or move left it unknown, the first real update would replace the account. So after
// the empty plan, updatedConfig adds a label, which must be an in-place update that keeps the
// name and UID. It serves upgrades and moves; cross-type moves need Terraform 1.8.
func testAccServiceAccountV1MigrationGenerateNameUpdate(t *testing.T, sdkv2Version, sourceAddress, sourceConfig, targetConfig, updatedConfig string) {
	t.Helper()
	sameName := statecheck.CompareValue(compare.ValuesSame())
	sameUID := statecheck.CompareValue(compare.ValuesSame())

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
					sameName.AddStateValue(sourceAddress, serviceAccountNamePath),
					sameUID.AddStateValue(sourceAddress, serviceAccountUIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameName.AddStateValue(serviceAccountResourceName, serviceAccountNamePath),
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(serviceAccountResourceName, serviceAccountNamePath, knownvalue.NotNull()),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameName.AddStateValue(serviceAccountResourceName, serviceAccountNamePath),
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(serviceAccountResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("tf-acc-updated"), knownvalue.StringExact("true")),
				},
			},
		},
	})
}

// testAccServiceAccountMigrationReleases migrates the fully populated shape from one release
// and also checks the identity the local build writes, so it needs Terraform 1.12. It serves
// same-type upgrades and moves of both ServiceAccount resources.
func testAccServiceAccountMigrationReleases(t *testing.T, sdkv2Version, sourceAddress, targetAddress, sourceConfig, targetConfig, namespace, name string, checkDestroy resource.TestCheckFunc) {
	t.Helper()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		CheckDestroy: checkDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(sourceAddress, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(sourceAddress, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(targetAddress, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(targetAddress, serviceAccountResourceVersionPath),
					statecheck.ExpectIdentity(targetAddress, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact(namespace),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ServiceAccount"),
					}),
				},
			},
		},
	})
}

// testAccServiceAccountV1IgnoredMetadataSurvivesUpdate covers a key Terraform never manages:
// another controller writes it into both maps before the upgrade, and the first update
// afterwards must patch around it rather than replace the live map. ignoredMetadataKey is filtered like a key
// matching ignore_labels, without provider configuration. Plan and state never show the key,
// so the check reads the live object. It serves upgrades and moves; cross-type moves need
// Terraform 1.8.
func testAccServiceAccountV1IgnoredMetadataSurvivesUpdate(t *testing.T, name, sourceConfig, targetConfig, updatedConfig string) {
	t.Helper()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	ignoredKept := testAccCheckServiceAccountV1IgnoredMetadata("default", name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(serviceAccountSDKv2Version),
				Config:            sourceConfig,
			},
			{
				PreConfig:                func() { testAccInjectServiceAccountV1IgnoredMetadata(t, "default", name) },
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
				},
				Check: ignoredKept,
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
				},
				Check: ignoredKept,
			},
		},
	})
}

// testAccInjectServiceAccountV1IgnoredMetadata writes ignoredMetadataKey into the live
// account's labels and annotations, as another controller would.
func testAccInjectServiceAccountV1IgnoredMetadata(t *testing.T, namespace, name string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"labels":      map[string]string{ignoredMetadataKey: "controller-owned"},
		"annotations": map[string]string{ignoredMetadataKey: "controller-owned"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().ServiceAccounts(namespace).Patch(context.Background(), name,
		k8stypes.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
}

// testAccCheckServiceAccountV1IgnoredMetadata checks that ignoredMetadataKey is still in both
// of the live account's maps.
func testAccCheckServiceAccountV1IgnoredMetadata(namespace, name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		object, err := serviceAccountLiveGet(namespace, name)
		if err != nil {
			return err
		}
		if object.Labels[ignoredMetadataKey] != "controller-owned" || object.Annotations[ignoredMetadataKey] != "controller-owned" {
			return fmt.Errorf("ignored key %q was removed: labels %v, annotations %v", ignoredMetadataKey, object.Labels, object.Annotations)
		}
		return nil
	}
}

// serviceAccountLiveDestroyNamespace also requires the fixture namespace to be gone, so a
// failed run cannot leak it silently.
func serviceAccountLiveDestroyNamespace(namespace string) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		if err := serviceAccountLiveDestroy(state); err != nil {
			return err
		}
		client, err := mainClientset()
		if err != nil {
			return err
		}
		_, err = client.CoreV1().Namespaces().Get(context.Background(), namespace, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err == nil {
			return fmt.Errorf("test-owned namespace still exists: %s", namespace)
		}
		return err
	}
}

// testAccServiceAccountV1AddressMoveSource renames the resource, so that a moved block can
// move it back within the same resource type.
func testAccServiceAccountV1AddressMoveSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_service_account_v1" "test"`, `"kubernetes_service_account_v1" "old"`)
}

func testAccServiceAccountV1AddressMoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_service_account_v1.old
  to   = kubernetes_service_account_v1.test
}
`
}

// The baseline shape: no optional fields, so both metadata maps are stored null.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// SDKv2 stores the real generate_name here instead of the "" it writes when the field was
// never set, and the first update after the upgrade must keep the generated name.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_generateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	updatedConfig := testAccKubernetesServiceAccountV1Config_generatedNameUpdated(prefix)
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2Version, serviceAccountResourceName, config, config, updatedConfig)
}

// annotations populated, labels absent: one map stored null and one not.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_annotations(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_annotationsOnly(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// The mirror: labels populated, annotations absent.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_labels(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_labelsOnly(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// A key the filtering rules would strip, declared in config so it must survive the upgrade
// and the Read that follows it.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_declaredInternalLabel(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_declaredInternalLabel(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

// Every optional field populated, named by generate_name. The named equivalent runs from
// every release in TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_releases.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix)
	updatedConfig := testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix)
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2Version, serviceAccountResourceName, config, config, updatedConfig)
}

// Every attribute populated, from every supported release, as a same-type upgrade and as a
// same-type address move.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_releases(t *testing.T) {
	for _, version := range serviceAccountReleasedVersions {
		t.Run(version+"/same-type", func(t *testing.T) {
			name := testAccServiceAccountV1MigrationName()
			config := testAccKubernetesServiceAccountV1Config_completeName(name)
			testAccServiceAccountMigrationReleases(t, version, serviceAccountResourceName, serviceAccountResourceName, config, config, "default", name, serviceAccountLiveDestroy)
		})
		t.Run(version+"/address-move", func(t *testing.T) {
			name := testAccServiceAccountV1MigrationName()
			config := testAccKubernetesServiceAccountV1Config_completeName(name)
			sourceConfig := testAccServiceAccountV1AddressMoveSource(config)
			targetConfig := testAccServiceAccountV1AddressMoveTarget(config)
			testAccServiceAccountMigrationReleases(t, version, "kubernetes_service_account_v1.old", serviceAccountResourceName, sourceConfig, targetConfig, "default", name, serviceAccountLiveDestroy)
		})
	}
}

// The pre-identity tests are the only coverage of state written before resource identity
// existed, where UpgradeIdentity starts from no identity. The fully populated pre-identity
// shape runs in the release matrix.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2PreIdentity_basic(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2PreIdentityVersion, config, plancheck.ExpectEmptyPlan())
}

func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2PreIdentity_basicGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	updatedConfig := testAccKubernetesServiceAccountV1Config_generatedNameUpdated(prefix)
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2PreIdentityVersion, serviceAccountResourceName, config, config, updatedConfig)
}

// The ignored key is in both maps, so each case also covers an ignored key that shares a map
// with the managed one.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_ignoredMetadataSurvivesUpdate(t *testing.T) {
	t.Run("labels-managed", func(t *testing.T) {
		name := testAccServiceAccountV1MigrationName()
		config := testAccKubernetesServiceAccountV1Config_managedLabel(name, "before")
		updatedConfig := testAccKubernetesServiceAccountV1Config_managedLabel(name, "after")
		testAccServiceAccountV1IgnoredMetadataSurvivesUpdate(t, name, config, config, updatedConfig)
	})
	t.Run("annotations-managed", func(t *testing.T) {
		name := testAccServiceAccountV1MigrationName()
		config := testAccKubernetesServiceAccountV1Config_managedAnnotation(name, "before")
		updatedConfig := testAccKubernetesServiceAccountV1Config_managedAnnotation(name, "after")
		testAccServiceAccountV1IgnoredMetadataSurvivesUpdate(t, name, config, config, updatedConfig)
	})
}

// SDKv2 stores `labels = {}` and `annotations = {}` as null until a later refresh persists {}.
// The Framework keeps the distinction, so upgrading fresh SDKv2 state plans one in-place
// update. It must write nothing to the API and settle.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_emptyValues(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_emptyMetadataMaps(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	labelsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")
	annotationsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(serviceAccountSDKv2Version),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
					statecheck.ExpectKnownValue(serviceAccountResourceName, labelsPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					statecheck.ExpectKnownValue(serviceAccountResourceName, annotationsPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

// Every optional field populated, named by name, from the pinned release. The release matrix
// covers the same shape but needs Terraform 1.12 for its identity checks.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_completeName(name)
	testAccServiceAccountV1Migration(t, serviceAccountSDKv2Version, config, plancheck.ExpectEmptyPlan())
}

func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2PreIdentity_completeGenerateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix)
	updatedConfig := testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix)
	testAccServiceAccountV1MigrationGenerateNameUpdate(t, serviceAccountSDKv2PreIdentityVersion, serviceAccountResourceName, config, config, updatedConfig)
}

// testAccServiceAccountV1MigrationDisappears applies with a released SDKv2 provider, deletes
// the account outside Terraform, then plans with the local build. The first refresh finds the
// account missing, so the plan creates it again. From a release without identity, Read must
// also set the identity before removing the state.
func testAccServiceAccountV1MigrationDisappears(t *testing.T, sdkv2Version, name string) {
	t.Helper()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            config,
			},
			{
				PreConfig:                func() { testAccDeleteServiceAccountV1(t, "default", name) },
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(serviceAccountResourceName, plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2_disappears(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	testAccServiceAccountV1MigrationDisappears(t, serviceAccountSDKv2Version, name)
}

func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2PreIdentity_disappears(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	testAccServiceAccountV1MigrationDisappears(t, serviceAccountSDKv2PreIdentityVersion, name)
}

// testAccServiceAccountV1MigrationNoRefresh plans and applies with -refresh=false straight
// after the upgrade, so the Framework sees raw SDKv2 state instead of state Read has already
// normalised. SDKv2 stored an unset generate_name as "", which the Framework holds as null: an
// account configured with name plans a one-time in-place update, never a replacement. The UID
// and resource_version must not change, which proves the update rewrote nothing.
func testAccServiceAccountV1MigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType, generateName knownvalue.Check) {
	t.Helper()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{plancheck.ExpectResourceAction(serviceAccountResourceName, action)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: serviceAccountLiveDestroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(serviceAccountSDKv2Version),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(serviceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(serviceAccountResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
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

// -refresh=false straight after the upgrade, configured with name: the one-time
// generate_name "" to null update.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	name := testAccServiceAccountV1MigrationName()
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	testAccServiceAccountV1MigrationNoRefresh(t, config, plancheck.ResourceActionUpdate, knownvalue.Null())
}

// With generate_name set, SDKv2 stored the real prefix, so there is nothing to normalise.
func TestAccKubernetesServiceAccountV1_UpgradeFromSDKV2NoRefresh_generateName(t *testing.T) {
	prefix := testAccServiceAccountV1MigrationPrefix()
	config := testAccKubernetesServiceAccountV1Config_generatedName(prefix)
	testAccServiceAccountV1MigrationNoRefresh(t, config, plancheck.ResourceActionNoop, knownvalue.StringExact(prefix))
}

func testAccKubernetesServiceAccountV1Config_generatedNameUpdated(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "%s"
    labels = {
      tf-acc-updated = "true"
    }
  }
}
`, prefix)
}

func testAccKubernetesServiceAccountV1Config_annotationsOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_labelsOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
}
`, name)
}

// The label key matches the internal-key filter, so Read keeps it only because the
// configuration declares it.
func testAccKubernetesServiceAccountV1Config_declaredInternalLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      "example.kubernetes.io/declared" = "declared"
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_emptyMetadataMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name        = "%s"
    annotations = {}
    labels      = {}
  }
  automount_service_account_token = true
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_managedLabel(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      managed = "%s"
    }
  }
}
`, name, value)
}

func testAccKubernetesServiceAccountV1Config_managedAnnotation(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      managed = "%s"
    }
  }
}
`, name, value)
}

// Every optional field populated. Kubernetes does not check that referenced Secrets exist.
func testAccKubernetesServiceAccountV1Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
  secret {
    name = "sa-one"
  }
  secret {
    name = "sa-two"
  }
  image_pull_secret {
    name = "sa-three"
  }
  image_pull_secret {
    name = "sa-four"
  }
  automount_service_account_token = false
  timeouts {
    create = "45s"
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
  secret {
    name = "sa-one"
  }
  secret {
    name = "sa-two"
  }
  image_pull_secret {
    name = "sa-three"
  }
  image_pull_secret {
    name = "sa-four"
  }
  automount_service_account_token = false
  timeouts {
    create = "45s"
  }
}
`, prefix)
}

func testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
      tf-acc-updated = "true"
    }
  }
  secret {
    name = "sa-one"
  }
  secret {
    name = "sa-two"
  }
  image_pull_secret {
    name = "sa-three"
  }
  image_pull_secret {
    name = "sa-four"
  }
  automount_service_account_token = false
  timeouts {
    create = "45s"
  }
}
`, prefix)
}
