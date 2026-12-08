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
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// sdkv2ProviderVersion is the last release that served kubernetes_annotations from the
// SDKv2 implementation. kubernetes_annotations never declared resource identity, so there is
// no pre-identity (2.37.1) state shape to cover separately.
const sdkv2ProviderVersion = "3.6.0"

var sdkv2ExternalProviders = map[string]resource.ExternalProvider{
	"kubernetes": {
		VersionConstraint: sdkv2ProviderVersion,
		Source:            "hashicorp/kubernetes",
	},
}

// testAccAnnotationsMigration applies config under the SDKv2 release, then plans the same
// config under the framework provider and asserts the action. The resource has no importer,
// so the last step re-plans to show the migrated state is stable.
func testAccAnnotationsMigration(t *testing.T, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc) {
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
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, action),
					},
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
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

// testAccAnnotationsMigrationNoRefresh is the upgrade as `terraform plan -refresh=false`
// sees it; a refreshing plan rewrites state through Read first and hides it.
//
// SDKv2 stored an unset metadata.namespace as "", which the framework holds as null. Step 2
// is a PlanOnly step directly after the SDKv2 step, and NoRefresh applies to every plan in
// the test case, so both of its plans compare config with the upgraded state itself. Without
// the RequiresReplaceIf exemption on namespace, this plans a replacement, which removes and
// re-applies the annotations. Step 3 applies the planned action.
func testAccAnnotationsMigrationNoRefresh(t *testing.T, config string, action plancheck.ResourceActionType, preCheck func(), checkDestroy resource.TestCheckFunc) {
	t.Helper()

	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(annotationsAddress, action),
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
					statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.Null()),
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0)

func TestAccKubernetesAnnotations_UpgradeFromSDKV2_basic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_basic(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "kube-public"
	config := testAccKubernetesAnnotationsConfig_namespace(name, namespace, "one")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// SDKv2 stored `annotations = {}` as null; the framework keeps the configured {}, so the
// first framework plan is a one-time in-place update.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_deployment_empty(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, nil)
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2_templateDeployment(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_deployment_modified(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"})
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2_templateCronJob(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_modified(name)
	preCheck := func() {
		testAccPreCheck(t)
		createCronJob(t, name, namespace)
	}
	checkDestroy := testAccCheckCronJobAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"})
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2_complete(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotationsConfig_complete(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3"})
	testAccAnnotationsMigration(t, config, plancheck.ResourceActionNoop, preCheck, checkDestroy)
}

// SDKv2 Read warns and keeps state when the annotated object is gone. After the upgrade the
// framework Read must do the same, so the plan stays empty rather than planning a create.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_basic(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		CheckDestroy: testAccCheckConfigMapAnnotationsDestroy(name, namespace, nil, nil),
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			// Delete in this step's PreConfig, not in the SDKv2 step's Check, so the 404 is
			// seen by the framework Read rather than the SDKv2 one.
			{
				PreConfig: func() {
					deleteConfigMapOutOfBand(t, name, namespace)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// Upgrade from SDKv2 (v3.6.0), planned with -refresh=false

func TestAccKubernetesAnnotations_UpgradeFromSDKV2NoRefresh_basic(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_basic(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	testAccAnnotationsMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2NoRefresh_templateDeployment(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_deployment_modified(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"})
	testAccAnnotationsMigrationNoRefresh(t, config, plancheck.ResourceActionUpdate, preCheck, checkDestroy)
}

// With metadata.namespace set, SDKv2 and the framework store the same value, so even a
// non-refreshing plan is empty.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2NoRefresh_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "kube-public"
	config := testAccKubernetesAnnotationsConfig_namespace(name, namespace, "one")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createConfigMap(t, name, namespace, nil)
		},
		CheckDestroy: testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil),
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}
