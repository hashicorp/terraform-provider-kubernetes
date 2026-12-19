// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	v1 "k8s.io/api/core/v1"
)

// kubernetes_env never declared resource identity, so there is no pre-identity (2.37.1)
// state shape to cover. The framework steps use the muxed provider because the configs
// also use SDKv2 resources (kubernetes_secret_v1, kubernetes_config_map_v1).

// testAccEnvMigration applies config under the SDKv2 release, then plans the same config
// under the framework provider and asserts the action and any stateChecks. The resource has
// no importer, so the last step re-plans to show the migrated state is stable.
func testAccEnvMigration(t *testing.T, address, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc, stateChecks ...statecheck.StateCheck) {
	t.Helper()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: checkDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, action),
					},
				},
				ConfigStateChecks: stateChecks,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// testAccEnvMigrationNoRefresh is the upgrade as `terraform plan -refresh=false` sees it; a
// refreshing plan rewrites state through Read first and could hide a difference between the
// upgraded state and the framework plan. Step 2 is a PlanOnly step directly after the SDKv2
// step, and NoRefresh applies to every plan in the test case, so both of its plans compare
// config with the upgraded state itself. Step 3 applies the planned action.
func testAccEnvMigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc) {
	t.Helper()

	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(envAddress, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: checkDestroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0)

func TestAccKubernetesEnv_UpgradeFromSDKV2_deploymentBasic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-migration-test")
	configMapName := acctest.RandomWithPrefix("tf-migration-test")
	config := testAccKubernetesEnv_DeploymentBasic(secretName, configMapName, name, namespace)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"NGINX_HOST", "NGINX_PORT", "EXPORTED_VARIABLE_FROM_SECRET", "EXPORTED_VARIABLE_FROM_CONFIG_MAP"})
	testAccEnvMigration(t, envAddress, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesEnv_UpgradeFromSDKV2_cronJob(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-migration-test")
	configMapName := acctest.RandomWithPrefix("tf-migration-test")
	config := testAccKubernetesEnv_CronJobBasic(secretName, configMapName, name, namespace)
	preCheck := func() {
		testAccPreCheck(t)
		createCronJobEnv(t, name, namespace)
	}
	checkDestroy := func(_ *terraform.State) error {
		if err := confirmExistingCronJobEnvs(name, namespace); err != nil {
			return err
		}
		return destroyCronJobEnv(name, namespace)
	}
	testAccEnvMigration(t, "kubernetes_env.demo", config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesEnv_UpgradeFromSDKV2_initContainer(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-migration-test")
	configMapName := acctest.RandomWithPrefix("tf-migration-test")
	config := testAccKubernetesEnv_Deployment_initContainer(secretName, configMapName, name, namespace)
	preCheck := func() {
		testAccPreCheck(t)
		createInitContainerEnv(t, name, namespace)
	}
	checkDestroy := func(_ *terraform.State) error {
		if err := confirmExistingEnvs(name, namespace); err != nil {
			return err
		}
		return destroyEnv(name, namespace)
	}
	testAccEnvMigration(t, envAddress, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesEnv_UpgradeFromSDKV2_noNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_oneEnv(name)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"})
	// SDKv2 stored the unset namespace as ""; it must stay "" so references to it keep working.
	testAccEnvMigration(t, envAddress, config, plancheck.ResourceActionNoop, preCheck, checkDestroy,
		statecheck.ExpectKnownValue(envAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("")),
	)
}

// An explicit namespace = "" stored "" under SDKv2 as well; the upgrade must not replace.
func TestAccKubernetesEnv_UpgradeFromSDKV2_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_namespace(name, "")
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"})
	testAccEnvMigration(t, envAddress, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// SDKv2 stored "" for an unset value, key or name and false for an unset optional, and
// sent optional: false to the API. The framework defaults reproduce those values, so the
// upgrade plans no change.
func TestAccKubernetesEnv_UpgradeFromSDKV2_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_emptyValues(name)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"EMPTY", "NAME_ONLY", "FROM_SECRET"})
	testAccEnvMigration(t, envAddress, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// After the upgrade, setting and then removing values goes through Update and reaches the
// object; removing a value plans the SDKv2 zero values again.
func TestAccKubernetesEnv_UpgradeFromSDKV2_update(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_emptyValues(name)
	updatedConfig := testAccKubernetesEnvConfig_emptyValuesUpdated(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		CheckDestroy: testAccCheckDeploymentEnvDestroy(name, namespace, []string{"EMPTY", "NAME_ONLY", "FROM_SECRET"}),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(envAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.0.value", "now-set"),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.optional", "true"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "NAME_ONLY", Value: "also-set"}),
				),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(envAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.0.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.optional", "false"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "NAME_ONLY"}),
				),
			},
		},
	})
}

// SDKv2 Read warns and keeps state when the target object is gone. After the upgrade the
// framework Read must do the same, so the plan stays empty rather than planning a create.
func TestAccKubernetesEnv_UpgradeFromSDKV2_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_oneEnv(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		CheckDestroy: testAccCheckDeploymentEnvDestroy(name, namespace, nil),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			// Delete in this step's PreConfig, not in the SDKv2 step's Check, so the 404 is
			// seen by the framework Read rather than the SDKv2 one.
			{
				PreConfig: func() {
					if err := destroyEnv(name, namespace); err != nil {
						t.Fatal(err)
					}
				},
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(envAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0), planned with -refresh=false

func TestAccKubernetesEnv_UpgradeFromSDKV2NoRefresh_noNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_oneEnv(name)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"})
	testAccEnvMigrationNoRefresh(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// With metadata.namespace set, the defaults for value, key, name and optional match what
// SDKv2 stored, so even a non-refreshing plan is empty.
func TestAccKubernetesEnv_UpgradeFromSDKV2NoRefresh_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_namespace(name, "")
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"})
	testAccEnvMigrationNoRefresh(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesEnv_UpgradeFromSDKV2NoRefresh_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_emptyValuesNamespace(name, namespace)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"EMPTY", "NAME_ONLY", "FROM_SECRET"})
	testAccEnvMigrationNoRefresh(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesEnv_UpgradeFromSDKV2NoRefresh_deploymentBasic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-migration-test")
	configMapName := acctest.RandomWithPrefix("tf-migration-test")
	config := testAccKubernetesEnv_DeploymentBasic(secretName, configMapName, name, namespace)
	preCheck := func() {
		testAccPreCheck(t)
		if err := createEnv(t, name, namespace); err != nil {
			t.Fatal(err)
		}
	}
	checkDestroy := testAccCheckDeploymentEnvDestroy(name, namespace, []string{"NGINX_HOST", "NGINX_PORT", "EXPORTED_VARIABLE_FROM_SECRET", "EXPORTED_VARIABLE_FROM_CONFIG_MAP"})
	testAccEnvMigrationNoRefresh(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func testAccKubernetesEnvConfig_emptyValuesNamespace(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "EMPTY"
    value = ""
  }
  env {
    name = "NAME_ONLY"
  }
  env {
    name = "FROM_SECRET"
    value_from {
      secret_key_ref {
        name = "missing-secret"
        key  = "k"
      }
    }
  }
}
`, name, namespace)
}
