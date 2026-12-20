// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

// Migration tests for kubernetes_default_service_account_v1: state written by released SDKv2
// providers, upgraded in place by the local Framework build. Each test adopts the default
// ServiceAccount of its own namespace. The namespace fixture uses the deprecated
// kubernetes_namespace alias, so it stays on SDKv2 and only the ServiceAccount migrates.
// The account has a fixed name, so there are no generate_name shapes.

const defaultServiceAccountResourceName = "kubernetes_default_service_account_v1.test"

func testAccDefaultServiceAccountV1MigrationNamespace() string {
	return fmt.Sprintf("tf-acc-sa-migrate-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

// testAccDefaultServiceAccountV1Migration applies config with a released SDKv2 provider, then
// plans it with the local build after a refresh. The UID and resource_version must not
// change: any one-time update after an upgrade is state-only, never a write or a re-adoption.
func testAccDefaultServiceAccountV1Migration(t *testing.T, sdkv2Version, namespace, config string, preApply plancheck.PlanCheck) {
	t.Helper()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: serviceAccountLiveDestroyNamespace(namespace),
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(defaultServiceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(defaultServiceAccountResourceName, serviceAccountResourceVersionPath),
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
					sameUID.AddStateValue(defaultServiceAccountResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(defaultServiceAccountResourceName, serviceAccountResourceVersionPath),
				},
			},
		},
	})
}

// The baseline shape: no optional fields, so both metadata maps are stored null.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2Version, namespace, config, plancheck.ExpectEmptyPlan())
}

// annotations populated, labels absent: one map stored null and one not.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2_annotations(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_annotationsOnly(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2Version, namespace, config, plancheck.ExpectEmptyPlan())
}

// The mirror: labels populated, annotations absent.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2_labels(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_labelsOnly(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2Version, namespace, config, plancheck.ExpectEmptyPlan())
}

// A key the filtering rules would strip, declared in config so it must survive the upgrade
// and the Read that follows it.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2_declaredInternalLabel(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_declaredInternalLabel(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2Version, namespace, config, plancheck.ExpectEmptyPlan())
}

// SDKv2 stores `labels = {}` and `annotations = {}` as null until a later refresh persists {}.
// Upgrading fresh SDKv2 state plans one in-place update, which writes nothing and settles.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2_emptyValues(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_emptyMetadataMaps(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2Version, namespace, config,
		plancheck.ExpectResourceAction(defaultServiceAccountResourceName, plancheck.ResourceActionUpdate))
}

// Every attribute populated, from every supported release, including the identity the
// upgrade writes.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2_releases(t *testing.T) {
	for _, version := range serviceAccountReleasedVersions {
		t.Run(version, func(t *testing.T) {
			namespace := testAccDefaultServiceAccountV1MigrationNamespace()
			config := testAccKubernetesDefaultServiceAccountV1Config_complete(namespace)
			testAccServiceAccountMigrationReleases(t, version, defaultServiceAccountResourceName, defaultServiceAccountResourceName, config, config, namespace, "default", serviceAccountLiveDestroyNamespace(namespace))
		})
	}
}

// State written before resource identity existed, where UpgradeIdentity starts from no
// identity. The fully populated pre-identity shape runs in the release matrix.
func TestAccKubernetesDefaultServiceAccountV1_UpgradeFromSDKV2PreIdentity_basic(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace)
	testAccDefaultServiceAccountV1Migration(t, serviceAccountSDKv2PreIdentityVersion, namespace, config, plancheck.ExpectEmptyPlan())
}

// testAccDefaultServiceAccountV1Namespace is the namespace fixture. Waiting for the default
// ServiceAccount lets the adoption find it.
func testAccDefaultServiceAccountV1Namespace(namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace" "test" {
  metadata {
    name = "%s"
  }
  wait_for_default_service_account = true
}
`, namespace)
}

func testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
  }
}
`
}

func testAccKubernetesDefaultServiceAccountV1Config_annotationsOnly(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
  }
}
`
}

func testAccKubernetesDefaultServiceAccountV1Config_labelsOnly(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
}
`
}

// The label key matches the internal-key filter, so Read keeps it only because the
// configuration declares it.
func testAccKubernetesDefaultServiceAccountV1Config_declaredInternalLabel(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
    labels = {
      "example.kubernetes.io/declared" = "declared"
    }
  }
}
`
}

func testAccKubernetesDefaultServiceAccountV1Config_emptyMetadataMaps(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace   = kubernetes_namespace.test.metadata[0].name
    annotations = {}
    labels      = {}
  }
  automount_service_account_token = true
}
`
}

// Every optional field populated. Kubernetes does not check that referenced Secrets exist.
func testAccKubernetesDefaultServiceAccountV1Config_complete(namespace string) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + `
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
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
`
}
