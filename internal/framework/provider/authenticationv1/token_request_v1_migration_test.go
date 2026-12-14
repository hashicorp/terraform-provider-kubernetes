// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package authenticationv1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

// sdkv2ProviderVersion is the last release that served kubernetes_token_request_v1 from the
// SDKv2 implementation. No SDKv2 release declared resource identity for this type, and the
// framework resource declares none, so there is no pre-identity (2.37.1) variant.
const sdkv2ProviderVersion = "3.6.0"

// The upgrade to 4.0 changes the HCL: spec and bound_object_ref were blocks and are now
// list attributes. So unlike other migration tests, the two steps do not share a
// configuration: the SDKv2 step uses block syntax, the framework step the equivalent
// attribute syntax. The state wire shape is unchanged, so no state upgrade is involved.

// testAccTokenRequestV1Migration applies sdkv2Config under the SDKv2 release, then config
// under the local provider, and asserts the planned action. Whatever the action, the token
// and id stay the same: the token was not reissued.
func testAccTokenRequestV1Migration(t *testing.T, sdkv2Config, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameToken := statecheck.CompareValue(compare.ValuesSame())
	sameID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: sdkv2ProviderVersion,
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: sdkv2Config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, action),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
				},
			},
		},
	})
}

// testAccTokenRequestV1MigrationNoRefresh is the upgrade as `terraform plan -refresh=false`
// sees it. SDKv2 stored an unset generate_name, and unset bound_object_ref fields, as "",
// where the framework holds null. Without refresh, Read cannot normalise them first, so the
// plan is a one-time in-place update. It must not replace: that would issue a new token.
func testAccTokenRequestV1MigrationNoRefresh(t *testing.T, sdkv2Config, config string) {
	t.Helper()

	sameToken := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckTokenRequestV1Destroy,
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
				Config: sdkv2Config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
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
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0)

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_basicName(name)
	config := testAccKubernetesTokenRequestV1Config_basicName(name)
	testAccTokenRequestV1Migration(t, sdkv2Config, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_specOmitted(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)
	testAccTokenRequestV1Migration(t, config, config, plancheck.ResourceActionNoop)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_completeName(name)
	config := testAccKubernetesTokenRequestV1Config_completeName(name)
	testAccTokenRequestV1Migration(t, sdkv2Config, config, plancheck.ResourceActionNoop)
}

// SDKv2 stored "" for the unset api_version and uid, the framework null. Read cannot
// normalise them, because "" is a value a user may configure, so the first plan is an
// in-place update.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_partialBoundObjectRef(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_partialBoundObjectRef(name)
	config := testAccKubernetesTokenRequestV1Config_partialBoundObjectRef(name)
	testAccTokenRequestV1Migration(t, sdkv2Config, config, plancheck.ResourceActionUpdate)
}

// SDKv2 stored null for `labels = {}` and `annotations = {}`: one in-place update.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_emptyMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_emptyMaps(name)
	testAccTokenRequestV1Migration(t, config, config, plancheck.ResourceActionUpdate)
}

// After the upgrade, a metadata change is an in-place update that keeps the token.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_thenUpdateMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)
	updatedConfig := testAccKubernetesTokenRequestV1Config_metadata(name)
	sameToken := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckTokenRequestV1Destroy,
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
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionNoop),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0), planned with -refresh=false

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2NoRefresh_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_basicName(name)
	config := testAccKubernetesTokenRequestV1Config_basicName(name)
	testAccTokenRequestV1MigrationNoRefresh(t, sdkv2Config, config)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2NoRefresh_specOmitted(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)
	testAccTokenRequestV1MigrationNoRefresh(t, config, config)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2NoRefresh_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_completeName(name)
	config := testAccKubernetesTokenRequestV1Config_completeName(name)
	testAccTokenRequestV1MigrationNoRefresh(t, sdkv2Config, config)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2NoRefresh_partialBoundObjectRef(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_partialBoundObjectRef(name)
	config := testAccKubernetesTokenRequestV1Config_partialBoundObjectRef(name)
	testAccTokenRequestV1MigrationNoRefresh(t, sdkv2Config, config)
}

// HCL for the migration tests. The SDKv2 configs use block syntax for spec and
// bound_object_ref, which the framework resource rejects.

func testAccKubernetesTokenRequestV1SDKv2Config_basicName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec {
    audiences = ["api"]
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_basicName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [{
    audiences = ["api"]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1SDKv2Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec {
    audiences          = ["api", "vault"]
    expiration_seconds = 700
    bound_object_ref {
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.test.metadata.0.name
      uid         = kubernetes_secret_v1.test.metadata.0.uid
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1SDKv2Config_partialBoundObjectRef(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec {
    bound_object_ref {
      kind = "Secret"
      name = kubernetes_secret_v1.test.metadata.0.name
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_emptyMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name        = kubernetes_service_account_v1.test.metadata.0.name
    labels      = {}
    annotations = {}
  }
}
`, name)
}
