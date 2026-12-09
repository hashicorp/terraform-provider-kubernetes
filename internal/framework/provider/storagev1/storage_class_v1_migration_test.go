// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

func testAccPreCheck(t *testing.T) {
	ctx := context.TODO()
	hasFileCfg := (os.Getenv("KUBE_CTX_AUTH_INFO") != "" && os.Getenv("KUBE_CTX_CLUSTER") != "") ||
		os.Getenv("KUBE_CTX") != "" ||
		os.Getenv("KUBE_CONFIG_PATH") != ""
	hasUserCredentials := os.Getenv("KUBE_USER") != "" && os.Getenv("KUBE_PASSWORD") != ""
	hasClientCert := os.Getenv("KUBE_CLIENT_CERT_DATA") != "" && os.Getenv("KUBE_CLIENT_KEY_DATA") != ""
	hasStaticCfg := (os.Getenv("KUBE_HOST") != "" &&
		os.Getenv("KUBE_CLUSTER_CA_CERT_DATA") != "") &&
		(hasUserCredentials || hasClientCert || os.Getenv("KUBE_TOKEN") != "")

	if !hasFileCfg && !hasStaticCfg && !hasUserCredentials {
		t.Fatalf("File config (KUBE_CTX_AUTH_INFO and KUBE_CTX_CLUSTER) or static configuration"+
			"(%s) or (%s) must be set for acceptance tests",
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_USER",
				"KUBE_PASSWORD",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_CLIENT_CERT_DATA",
				"KUBE_CLIENT_KEY_DATA",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
		)
	}

	diags := kubernetes.Provider().Configure(ctx, sdkv2.NewResourceConfigRaw(nil))
	if diags.HasError() {
		t.Fatal(diags[0].Summary)
	}
}

// sdkv2ProviderVersion is the last release that served kubernetes_storage_class_v1 from
// the SDKv2 implementation. Step 1 of most migration tests runs against it.
const sdkv2ProviderVersion = "3.2.1"

// sdkv2PreIdentityProviderVersion predates resource identity, which shipped in 2.38.0.
// State it writes has identity_schema_version 0 and no identity, so upgrading from it goes
// through UpgradeIdentity rather than carrying an identity across.
const sdkv2PreIdentityProviderVersion = "2.37.1"

func testAccStorageClassV1Migration(t *testing.T, config string) {
	t.Helper()
	testAccStorageClassV1MigrationFrom(t, sdkv2ProviderVersion, config)
}

func testAccStorageClassV1MigrationFrom(t *testing.T, sdkv2Version, config string) {
	t.Helper()
	testAccStorageClassV1MigrationWithAction(t, sdkv2Version, config, plancheck.ResourceActionNoop)
}

// testAccStorageClassV1MigrationExpectingUpdate is testAccStorageClassV1Migration for the
// shapes that cannot migrate with an empty plan: SDKv2 stored null for `labels = {}`,
// `parameters = {}` and `mount_options = []`.
func testAccStorageClassV1MigrationExpectingUpdate(t *testing.T, config string) {
	t.Helper()
	testAccStorageClassV1MigrationWithAction(t, sdkv2ProviderVersion, config, plancheck.ResourceActionUpdate)
}

// testAccStorageClassV1MigrationWithAction applies config under an SDKv2 release, then under
// the framework provider, and asserts the planned action. Whether the action is a no-op or an
// update, the object keeps its uid (not replaced) and resource_version (not modified), and an
// import afterwards matches state.
func testAccStorageClassV1MigrationWithAction(t *testing.T, sdkv2Version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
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
					sameUID.AddStateValue(storageClassV1Address, uidPath),
					sameResourceVersion.AddStateValue(storageClassV1Address, resourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, action),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
					sameResourceVersion.AddStateValue(storageClassV1Address, resourceVersionPath),
				},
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

// testAccStorageClassV1MigrationNoRefresh is the upgrade as `terraform plan -refresh=false`
// sees it; a refreshing plan rewrites state through Read first and hides it.
//
// Step 2 is a PlanOnly step directly after the SDKv2 step. NoRefresh applies to every plan in
// the test case, so both of its plans compare config with the upgraded state itself. SDKv2
// stored an unset generate_name as "", which the framework holds as null, so shapes
// configured with name plan a one-time update. Step 3 applies it: the update must not replace
// or modify the object, so uid and resource_version stay the same.
func testAccStorageClassV1MigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(storageClassV1Address, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
					sameResourceVersion.AddStateValue(storageClassV1Address, resourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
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
					sameUID.AddStateValue(storageClassV1Address, uidPath),
					sameResourceVersion.AddStateValue(storageClassV1Address, resourceVersionPath),
				},
			},
		},
	})
}

// ─── Upgrade from SDKv2 (v3.2.1) ─────────────────────────────────────────────

func TestAccStorageClassV1_UpgradeFromSDKV2_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_basic(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_generateName(prefix))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_annotations(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_annotations(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_labels(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_labels(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_emptyValuesName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationExpectingUpdate(t, testAccKubernetesStorageClassV1Config_emptyValuesName(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_emptyValuesGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationExpectingUpdate(t, testAccKubernetesStorageClassV1Config_emptyValuesGenerateName(prefix))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_completeName(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_completeGenerateName(prefix))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_parameters(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_parameters(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2_allowedTopologies(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1Migration(t, testAccKubernetesStorageClassV1Config_allowedTopologies(name))
}

// `parameters = {}` and `mount_options = []` are stored as null by SDKv2. Upgrading plans an
// in-place update; it must never plan a replacement, which would delete the class.
func TestAccStorageClassV1_UpgradeFromSDKV2_emptyCollections(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationExpectingUpdate(t, testAccKubernetesStorageClassV1Config_emptyCollections(name))
}

// State upgraded from SDKv2 carries an all-null identity. If the object is then deleted
// outside Terraform, Read must still set an identity before removing it from state, or
// every plan fails with "Missing Resource Identity After Read".
func TestAccStorageClassV1_UpgradeFromSDKV2_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesStorageClassV1Config_basic(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckStorageClassV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: config,
			},
			// Delete in this step's PreConfig, not in the SDKv2 step's Check: there the SDKv2
			// provider could refresh the object out of state, and the create plan below would
			// pass without the framework Read seeing the 404.
			{
				PreConfig: func() {
					if err := testAccStorageClassV1DeleteOutOfBand(name)(nil); err != nil {
						t.Fatal(err)
					}
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// ─── Upgrade from SDKv2 (v3.2.1), planned with -refresh=false ────────────────

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_basic(name), plancheck.ResourceActionUpdate)
}

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_generateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_generateName(prefix), plancheck.ResourceActionNoop)
}

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_emptyValuesName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_emptyValuesName(name), plancheck.ResourceActionUpdate)
}

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_completeName(name), plancheck.ResourceActionUpdate)
}

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_completeGenerateName(prefix), plancheck.ResourceActionNoop)
}

func TestAccStorageClassV1_UpgradeFromSDKV2NoRefresh_parameters(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationNoRefresh(t, testAccKubernetesStorageClassV1Config_parameters(name), plancheck.ResourceActionUpdate)
}

// ─── Upgrade from SDKv2 Pre-Identity (v2.37.1) ───────────────────────────────

func TestAccStorageClassV1_UpgradeFromSDKV2PreIdentity_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationFrom(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_basic(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2PreIdentity_basicGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationFrom(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_generateName(prefix))
}

func TestAccStorageClassV1_UpgradeFromSDKV2PreIdentity_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationFrom(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_completeName(name))
}

func TestAccStorageClassV1_UpgradeFromSDKV2PreIdentity_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-migration-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	testAccStorageClassV1MigrationFrom(t, sdkv2PreIdentityProviderVersion,
		testAccKubernetesStorageClassV1Config_completeGenerateName(prefix))
}

// ─── HCL configs shared between migration and move tests ─────────────────────

func testAccKubernetesStorageClassV1Config_basic(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, name)
}

func testAccKubernetesStorageClassV1Config_generateName(prefix string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    generate_name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, prefix)
}

func testAccKubernetesStorageClassV1Config_annotations(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, name)
}

func testAccKubernetesStorageClassV1Config_labels(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, name)
}

func testAccKubernetesStorageClassV1Config_emptyValuesName(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name        = %[1]q
    annotations = {}
    labels      = {}
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, name)
}

func testAccKubernetesStorageClassV1Config_emptyValuesGenerateName(prefix string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    generate_name = %[1]q
    annotations   = {}
    labels        = {}
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
}
`, prefix)
}

func testAccKubernetesStorageClassV1Config_completeName(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "migration"
    }
  }

  storage_provisioner    = "kubernetes.io/no-provisioner"
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = true
  mount_options          = ["debug"]
}
`, name)
}

func testAccKubernetesStorageClassV1Config_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    generate_name = %[1]q
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "migration"
    }
  }

  storage_provisioner    = "kubernetes.io/no-provisioner"
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = true
  mount_options          = ["debug"]
}
`, prefix)
}

func testAccKubernetesStorageClassV1Config_parameters(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"

  parameters = {
    type  = "pd-standard"
    zones = "us-west1-a,us-west1-b"
  }
}
`, name)
}

func testAccKubernetesStorageClassV1Config_allowedTopologies(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"

  allowed_topologies {
    match_label_expressions {
      key    = "topology.kubernetes.io/zone"
      values = ["us-west1-a", "us-west1-b"]
    }
  }
}
`, name)
}

func testAccKubernetesStorageClassV1Config_emptyCollections(name string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "kubernetes.io/no-provisioner"
  parameters          = {}
  mount_options       = []
}
`, name)
}
