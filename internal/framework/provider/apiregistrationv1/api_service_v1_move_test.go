// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// Move tests: state moves from the deprecated kubernetes_api_service alias, which stays on
// SDKv2, to this framework resource with a moved block. Distinct from the migration
// tests, which upgrade state in place under the same type name: here MoveState translates
// the SDKv2 state field by field. Cross-type moves need Terraform 1.8 or later.

func testAccAPIServiceMoveSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_api_service_v1"`, `"kubernetes_api_service"`)
}

// testAccAPIServiceMoveTarget appends the moved block. Apart from that and the type name the
// two steps' configs are identical, so a non-empty plan can only come from the move.
func testAccAPIServiceMoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_api_service.test
  to   = kubernetes_api_service_v1.test
}
`
}

func testAccAPIServiceMoveState(t *testing.T, version, config string) {
	t.Helper()
	testAccAPIServiceMoveStateWithAction(t, version, config, plancheck.ResourceActionNoop)
}

// testAccAPIServiceMoveStateWithAction applies config as kubernetes_api_service under an
// SDKv2 release, plans the move without applying it (PlanOnly, with and without refresh),
// then applies it. The object keeps its uid (not replaced) and is not modified (see
// apiServiceSnapshot).
func testAccAPIServiceMoveStateWithAction(t *testing.T, version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	unchanged := &apiServiceSnapshot{}
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(apiServiceV1Address, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(version),
				Config:            testAccAPIServiceMoveSource(config),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceAlias, uidPath),
				},
				Check: unchanged.check(apiServiceAlias),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
		},
	})
}

// Moved from SDKv2 (v3.6.0)

func TestAccAPIServiceV1_MoveStateFromUnversioned_basic(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversioned_modified(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_modified(randomAPIService()))
}

// No service block: the mover must write service = [], not null, or the move would plan a
// replacement.
func TestAccAPIServiceV1_MoveStateFromUnversioned_localService(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_localService(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversioned_minimal(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_minimal(randomAPIService()))
}

// labels = {} and annotations = {}: SDKv2 stored them as null, so the first plan after the
// move updates state to {}, the same one-off update the in-place upgrade makes.
func TestAccAPIServiceV1_MoveStateFromUnversioned_emptyMetadata(t *testing.T) {
	testAccAPIServiceMoveStateWithAction(t, sdkv2ProviderVersion,
		testAccAPIServiceV1Config_emptyMetadata(randomAPIService()), plancheck.ResourceActionUpdate)
}

// The SDKv2 alias never had an identity, so MoveState builds one. Identity is visible in
// state only from Terraform 1.12.
func TestAccAPIServiceV1_MoveStateFromUnversioned_identity(t *testing.T) {
	name, group, version := randomAPIService()
	config := testAccAPIServiceV1Config_basic(name, group, version)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(sdkv2ProviderVersion),
				Config:            testAccAPIServiceMoveSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(apiServiceV1Address, map[string]knownvalue.Check{
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("apiregistration.k8s.io/v1"),
						"kind":        knownvalue.StringExact("APIService"),
					}),
				},
			},
		},
	})
}

// MoveState must accept only kubernetes_api_service. A move from any other type is skipped,
// and Terraform then fails the move rather than accepting state decoded with the wrong
// shape. The provider-address and schema-version guards cannot be reached from a
// configuration; TestAPIServiceMoveState covers them.
func TestAccAPIServiceV1_MoveStateFromOtherTypeIsRejected(t *testing.T) {
	name, group, version := randomAPIService()
	configMapName := strings.ReplaceAll(group, ".", "-")
	sourceConfig := testAccAPIServiceV1Config_configMap(configMapName)
	targetConfig := testAccAPIServiceV1Config_minimal(name, group, version) + `
moved {
  from = kubernetes_config_map_v1.test
  to   = kubernetes_api_service_v1.test
}
`

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{Config: sourceConfig},
			{
				Config:      targetConfig,
				ExpectError: regexp.MustCompile(`Unable to Move Resource State`),
			},
			// Leave the config map under its own address so the test can destroy it.
			{Config: sourceConfig},
		},
	})
}

func testAccAPIServiceV1Config_configMap(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name)
}

// Moved from SDKv2 (v2.37.1)

func TestAccAPIServiceV1_MoveStateFromUnversionedPreIdentity_basic(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversionedPreIdentity_localService(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_localService(randomAPIService()))
}
