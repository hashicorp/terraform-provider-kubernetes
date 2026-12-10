// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

// These tests create an APIService with a released SDKv2 provider and then plan the same
// configuration with the local muxed provider. The planned action is asserted, and the
// APIService must keep its uid (not replaced) and its spec, labels and annotations (not
// modified; see apiServiceSnapshot).

// sdkv2ProviderVersion is the last release that served kubernetes_api_service_v1 from the
// SDKv2 implementation.
const sdkv2ProviderVersion = "3.6.0"

// sdkv2PreIdentityProviderVersion is a release from before the provider declared resource
// identity for any type (2.38.0). The kubernetes_api_service_v1 schema is unchanged since,
// so it is kept as the oldest supported source.
const sdkv2PreIdentityProviderVersion = "2.37.1"

func releasedProvider(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {
			VersionConstraint: version,
			Source:            "hashicorp/kubernetes",
		},
	}
}

func testAccAPIServiceV1Migration(t *testing.T, config string) {
	t.Helper()
	testAccAPIServiceV1MigrationWithAction(t, sdkv2ProviderVersion, config, plancheck.ResourceActionNoop)
}

func testAccAPIServiceV1MigrationFrom(t *testing.T, version, config string) {
	t.Helper()
	testAccAPIServiceV1MigrationWithAction(t, version, config, plancheck.ResourceActionNoop)
}

// testAccAPIServiceV1MigrationWithAction applies config under an SDKv2 release, then under
// the muxed framework provider, and asserts the planned action. A no-op must also be an
// empty plan. Either way the object keeps its uid and is not modified, and an import
// afterwards matches state.
func testAccAPIServiceV1MigrationWithAction(t *testing.T, version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	unchanged := &apiServiceSnapshot{}
	preApply := []plancheck.PlanCheck{plancheck.ExpectResourceAction(apiServiceV1Address, action)}
	if action == plancheck.ResourceActionNoop {
		preApply = append(preApply, plancheck.ExpectEmptyPlan())
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(version),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             preApply,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				ResourceName:             apiServiceV1Address,
				ImportState:              true,
				ImportStateVerify:        true,
				ImportStateVerifyIgnore:  importVerifyIgnore,
			},
		},
	})
}

// testAccAPIServiceV1MigrationNoRefresh is the upgrade as `terraform plan -refresh=false`
// sees it; a refreshing plan rewrites state through Read first and hides it. SDKv2 stored
// an unset generate_name as "", which the framework holds as null, so a configuration with
// name plans a one-time update. It must not replace or modify the APIService.
func testAccAPIServiceV1MigrationNoRefresh(t *testing.T, config string) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	unchanged := &apiServiceSnapshot{}
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(sdkv2ProviderVersion),
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectUpdate,
					PostApplyPostRefresh: expectUpdate,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectUpdate,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
		},
	})
}

func randomAPIService() (name, group, version string) {
	group = fmt.Sprintf("tf-acc-test-%s.k8s.io", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	version = "v1"
	return version + "." + group, group, version
}

// Upgrade from SDKv2 (v3.6.0)

// The SDKv2 test's first configuration: a service without port and insecure_skip_tls_verify.
func TestAccAPIServiceV1_UpgradeFromSDKV2_basic(t *testing.T) {
	testAccAPIServiceV1Migration(t, testAccAPIServiceV1Config_basic(randomAPIService()))
}

// Every spec field set, including ca_bundle and a non-default port.
func TestAccAPIServiceV1_UpgradeFromSDKV2_modified(t *testing.T) {
	testAccAPIServiceV1Migration(t, testAccAPIServiceV1Config_modified(randomAPIService()))
}

// No service block: SDKv2 stored service = [], which must not be read as a change.
func TestAccAPIServiceV1_UpgradeFromSDKV2_localService(t *testing.T) {
	testAccAPIServiceV1Migration(t, testAccAPIServiceV1Config_localService(randomAPIService()))
}

// Only required arguments: ca_bundle and insecure_skip_tls_verify come from their defaults.
func TestAccAPIServiceV1_UpgradeFromSDKV2_minimal(t *testing.T) {
	testAccAPIServiceV1Migration(t, testAccAPIServiceV1Config_minimal(randomAPIService()))
}

// labels = {} and annotations = {}: SDKv2 stored null, so the first plan updates state to
// {} without sending a request.
func TestAccAPIServiceV1_UpgradeFromSDKV2_emptyMetadata(t *testing.T) {
	name, group, version := randomAPIService()
	testAccAPIServiceV1MigrationWithAction(t, sdkv2ProviderVersion,
		testAccAPIServiceV1Config_emptyMetadata(name, group, version), plancheck.ResourceActionUpdate)
}

func TestAccAPIServiceV1_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	testAccAPIServiceV1MigrationNoRefresh(t, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_UpgradeFromSDKV2NoRefresh_localService(t *testing.T) {
	testAccAPIServiceV1MigrationNoRefresh(t, testAccAPIServiceV1Config_localService(randomAPIService()))
}

// State upgraded from SDKv2 carries an all-null identity. If the object is then deleted
// outside Terraform, Read must still set an identity before removing it from state, or
// every plan fails with "Missing Resource Identity After Read".
func TestAccAPIServiceV1_UpgradeFromSDKV2_disappears(t *testing.T) {
	name, group, version := randomAPIService()
	config := testAccAPIServiceV1Config_basic(name, group, version)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(sdkv2ProviderVersion),
				Config:            config,
			},
			{
				PreConfig: func() {
					if err := testAccAPIServiceV1DeleteOutOfBand(name); err != nil {
						t.Fatal(err)
					}
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// After upgrading, changing the service port updates the APIService in place, as SDKv2
// did, and removing the service block replaces it, as SDKv2 ForceNew did.
func TestAccAPIServiceV1_UpgradeFromSDKV2_thenUpdate(t *testing.T) {
	name, group, version := randomAPIService()
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(sdkv2ProviderVersion),
				Config:            testAccAPIServiceV1Config_basic(name, group, version),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceV1Config_modified(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.port", "8443"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", "data"),
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceV1Config_localService(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.#", "0"),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				ResourceName:             apiServiceV1Address,
				ImportState:              true,
				ImportStateVerify:        true,
				ImportStateVerifyIgnore:  importVerifyIgnore,
			},
		},
	})
}

// Upgrade from SDKv2 (v2.37.1)

func TestAccAPIServiceV1_UpgradeFromSDKV2PreIdentity_basic(t *testing.T) {
	testAccAPIServiceV1MigrationFrom(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_UpgradeFromSDKV2PreIdentity_modified(t *testing.T) {
	testAccAPIServiceV1MigrationFrom(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_modified(randomAPIService()))
}

func TestAccAPIServiceV1_UpgradeFromSDKV2PreIdentity_localService(t *testing.T) {
	testAccAPIServiceV1MigrationFrom(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_localService(randomAPIService()))
}

// HCL configurations shared by the resource, migration and move tests. The first three are
// the SDKv2 test's configurations unchanged.

func testAccAPIServiceV1Config_basic(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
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

    name = "%s"
  }

  spec {
    service {
      name      = "metrics-server"
      namespace = "kube-system"
    }

    group                  = "%s"
    group_priority_minimum = 1

    version          = "%s"
    version_priority = 1

    insecure_skip_tls_verify = true
  }
}
`, name, group, version)
}

func testAccAPIServiceV1Config_modified(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne = "one"
      TestLabelTwo = "two"
    }

    name = "%s"
  }

  spec {
    service {
      name      = "metrics-server"
      namespace = "kube-system"
      port      = 8443
    }

    group                  = "%s"
    group_priority_minimum = 100

    version          = "%s"
    version_priority = 100

    ca_bundle                = "data"
    insecure_skip_tls_verify = false
  }
}
`, name, group, version)
}

func testAccAPIServiceV1Config_localService(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne = "one"
      TestLabelTwo = "two"
    }

    name = "%s"
  }

  spec {
    group                  = "%s"
    group_priority_minimum = 100

    version          = "%s"
    version_priority = 100

    insecure_skip_tls_verify = false
  }
}
`, name, group, version)
}

// testAccAPIServiceV1Config_serviceRef sets only the required arguments and the service
// name and namespace, so port, ca_bundle and insecure_skip_tls_verify take their defaults.
func testAccAPIServiceV1Config_serviceRef(name, group, version, serviceName, serviceNamespace string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = "%s"
  }

  spec {
    service {
      name      = "%s"
      namespace = "%s"
    }

    group                  = "%s"
    group_priority_minimum = 100

    version          = "%s"
    version_priority = 100
  }
}
`, name, serviceName, serviceNamespace, group, version)
}

func testAccAPIServiceV1Config_minimal(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = "%s"
  }

  spec {
    group                  = "%s"
    group_priority_minimum = 100

    version          = "%s"
    version_priority = 100
  }
}
`, name, group, version)
}

func testAccAPIServiceV1Config_emptyMetadata(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    name        = "%s"
    annotations = {}
    labels      = {}
  }

  spec {
    group                  = "%s"
    group_priority_minimum = 100

    version          = "%s"
    version_priority = 100
  }
}
`, name, group, version)
}
