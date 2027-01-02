// Copyright IBM Corp. 2017, 2027
// SPDX-License-Identifier: MPL-2.0

package authenticationv1_test

import (
	"fmt"
	"regexp"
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

// testAccTokenRequestV1SDKv2Steps applies config twice under the SDKv2 release. The second
// apply refreshes first, as any later 3.x plan or apply does, and SDKv2 refresh records unset
// labels and annotations as {}: state a single apply never reaches, and which the framework
// plans back to null with a one-time in-place update. checks is called once per step, since a
// CompareValue check records one value per run.
func testAccTokenRequestV1SDKv2Steps(config string, checks func() []statecheck.StateCheck) []resource.TestStep {
	step := func() resource.TestStep {
		return resource.TestStep{
			ExternalProviders: map[string]resource.ExternalProvider{
				"kubernetes": {
					VersionConstraint: sdkv2ProviderVersion,
					Source:            "hashicorp/kubernetes",
				},
			},
			Config:            config,
			ConfigStateChecks: checks(),
		}
	}
	return []resource.TestStep{step(), step()}
}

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
		Steps: append(
			testAccTokenRequestV1SDKv2Steps(sdkv2Config, func() []statecheck.StateCheck {
				return []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
				}
			}),
			[]resource.TestStep{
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
			}...,
		),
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
		Steps: append(
			testAccTokenRequestV1SDKv2Steps(sdkv2Config, func() []statecheck.StateCheck {
				return []statecheck.StateCheck{sameToken.AddStateValue(tokenRequestV1Address, tokenPath)}
			}),
			[]resource.TestStep{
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
			}...,
		),
	})
}

// Upgrade from SDKv2 (v3.6.0)

// SDKv2 refresh stored unset labels and annotations as {}, the framework null: without them
// in the configuration, the first plan is an in-place update that changes only state.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_basicName(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sdkv2Config := testAccKubernetesTokenRequestV1SDKv2Config_basicName(name)
	config := testAccKubernetesTokenRequestV1Config_basicName(name)
	testAccTokenRequestV1Migration(t, sdkv2Config, config, plancheck.ResourceActionUpdate)
}

func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_specOmitted(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)
	testAccTokenRequestV1Migration(t, config, config, plancheck.ResourceActionUpdate)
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

// `labels = {}` and `annotations = {}` match the {} SDKv2 refresh stored: no update.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_emptyMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_emptyMaps(name)
	testAccTokenRequestV1Migration(t, config, config, plancheck.ResourceActionNoop)
}

// After the upgrade, the one-time update and then a metadata change are in-place updates
// that keep the token.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_thenUpdateMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)
	updatedConfig := testAccKubernetesTokenRequestV1Config_metadata(name)
	sameToken := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckTokenRequestV1Destroy,
		Steps: append(
			testAccTokenRequestV1SDKv2Steps(config, func() []statecheck.StateCheck {
				return []statecheck.StateCheck{sameToken.AddStateValue(tokenRequestV1Address, tokenPath)}
			}),
			[]resource.TestStep{
				{
					ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
					Config:                   config,
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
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
			}...,
		),
	})
}

// A dynamic spec block with nothing to generate was an omitted spec in SDKv2. Converted to an
// empty list it is rejected, rather than issuing a new token; the documented null form keeps
// the token, with the one-time update for the {} labels and annotations.
func TestAccKubernetesTokenRequestV1_UpgradeFromSDKV2_emptyDynamicSpec(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameToken := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckTokenRequestV1Destroy,
		Steps: append(
			testAccTokenRequestV1SDKv2Steps(testAccKubernetesTokenRequestV1SDKv2Config_emptyDynamicSpec(name), func() []statecheck.StateCheck {
				return []statecheck.StateCheck{sameToken.AddStateValue(tokenRequestV1Address, tokenPath)}
			}),
			[]resource.TestStep{
				{
					ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
					Config:                   testAccKubernetesTokenRequestV1Config_emptyListSpec(name),
					ExpectError:              regexp.MustCompile(`must\s+contain\s+at\s+least\s+1\s+elements`),
				},
				{
					ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
					Config:                   testAccKubernetesTokenRequestV1Config_nullSpec(name),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
						},
					},
					ConfigStateChecks: []statecheck.StateCheck{
						sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					},
				},
			}...,
		),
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

func testAccKubernetesTokenRequestV1SDKv2Config_emptyDynamicSpec(name string) string {
	return fmt.Sprintf(`variable "audiences" {
  type    = list(string)
  default = []
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  dynamic "spec" {
    for_each = length(var.audiences) == 0 ? [] : [1]
    content {
      audiences = var.audiences
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_emptyListSpec(name string) string {
	return fmt.Sprintf(`variable "audiences" {
  type    = list(string)
  default = []
}

locals {
  specs = length(var.audiences) == 0 ? [] : [1]
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [for x in local.specs : {
    audiences = var.audiences
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_nullSpec(name string) string {
	return fmt.Sprintf(`variable "audiences" {
  type    = list(string)
  default = []
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = length(var.audiences) == 0 ? null : [{
    audiences = var.audiences
  }]
}
`, name)
}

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
