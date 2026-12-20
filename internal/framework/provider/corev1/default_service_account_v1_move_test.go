// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// MoveState tests: moving state from the deprecated kubernetes_default_service_account alias,
// which stays on SDKv2, to kubernetes_default_service_account_v1. The move must neither
// recreate nor re-adopt the account. Cross-type moves need Terraform 1.8.

const defaultServiceAccountAliasResourceName = "kubernetes_default_service_account.test"

func testAccDefaultServiceAccountV1MoveStateSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_default_service_account_v1"`, `"kubernetes_default_service_account"`)
}

func testAccDefaultServiceAccountV1MoveStateTarget(config string) string {
	return config + `
moved {
  from = kubernetes_default_service_account.test
  to   = kubernetes_default_service_account_v1.test
}
`
}

// testAccDefaultServiceAccountV1MoveState applies config as the alias with a released SDKv2
// provider, then moves it with the local build. The move must keep the UID and
// resource_version: a one-time update after a move is state-only.
func testAccDefaultServiceAccountV1MoveState(t *testing.T, sdkv2Version, namespace, config string, preApply plancheck.PlanCheck) {
	t.Helper()
	sourceConfig := testAccDefaultServiceAccountV1MoveStateSource(config)
	targetConfig := testAccDefaultServiceAccountV1MoveStateTarget(config)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: serviceAccountLiveDestroyNamespace(namespace),
		Steps: []resource.TestStep{
			{
				ExternalProviders: serviceAccountReleased(sdkv2Version),
				Config:            sourceConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(defaultServiceAccountAliasResourceName, serviceAccountUIDPath),
					sameResourceVersion.AddStateValue(defaultServiceAccountAliasResourceName, serviceAccountResourceVersionPath),
				},
			},
			{
				ProtoV6ProviderFactories: serviceAccountMuxFactories,
				Config:                   targetConfig,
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
func TestAccKubernetesDefaultServiceAccountV1_MoveStateFromUnversioned(t *testing.T) {
	namespace := testAccDefaultServiceAccountV1MigrationNamespace()
	config := testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace)
	testAccDefaultServiceAccountV1MoveState(t, serviceAccountSDKv2Version, namespace, config, plancheck.ExpectEmptyPlan())
}

// Every attribute populated, moved from the alias of every supported release, including the
// identity MoveState writes.
func TestAccKubernetesDefaultServiceAccountV1_MoveStateFromUnversioned_releases(t *testing.T) {
	for _, version := range serviceAccountReleasedVersions {
		t.Run(version, func(t *testing.T) {
			namespace := testAccDefaultServiceAccountV1MigrationNamespace()
			config := testAccKubernetesDefaultServiceAccountV1Config_complete(namespace)
			sourceConfig := testAccDefaultServiceAccountV1MoveStateSource(config)
			targetConfig := testAccDefaultServiceAccountV1MoveStateTarget(config)
			testAccServiceAccountMigrationReleases(t, version, defaultServiceAccountAliasResourceName, defaultServiceAccountResourceName, sourceConfig, targetConfig, namespace, "default", serviceAccountLiveDestroyNamespace(namespace))
		})
	}
}
