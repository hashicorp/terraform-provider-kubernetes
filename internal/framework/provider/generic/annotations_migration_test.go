// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

// testAccAnnotationsMigrationRefreshed is the upgrade from state that SDKv2 has refreshed,
// which is what real state looks like after any plan or apply under v3.6.0. SDKv2 Read
// writes an unset annotations or template_annotations map back as {}, which the framework
// holds as null, so the first framework plan updates it in place. That update must not
// write to the annotated object, and the next plan must be empty.
//
// unsetMaps lists the maps the config leaves unset; step 2 asserts that the SDKv2 refresh
// stored each of them as {}, so the test fails if that precondition ever stops holding.
func testAccAnnotationsMigrationRefreshed(t *testing.T, config string, action plancheck.ResourceActionType, unsetMaps []string, target *objectVersion, preCheck func(), checkDestroy resource.TestCheckFunc) {
	t.Helper()

	refreshChecks := []resource.TestCheckFunc{target.record()}
	stateChecks := []statecheck.StateCheck{}
	for _, m := range unsetMaps {
		refreshChecks = append(refreshChecks, testAccCheckEmptyMapInState(annotationsAddress, m))
		stateChecks = append(stateChecks, statecheck.ExpectKnownValue(annotationsAddress, tfjsonpath.New(m), knownvalue.Null()))
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     preCheck,
		CheckDestroy: checkDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
			},
			// A second SDKv2 apply persists the refresh. A RefreshState step cannot carry
			// the config, so its follow-up plan would destroy the resource.
			{
				ExternalProviders: sdkv2ExternalProviders,
				Config:            config,
				Check:             resource.ComposeAggregateTestCheckFunc(refreshChecks...),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(annotationsAddress, action),
					},
				},
				ConfigStateChecks: stateChecks,
				Check:             target.unchanged(),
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

// testAccCheckEmptyMapInState checks that attr is stored as an empty map, not null. The
// flatmap state holds "attr.%" = "0" for {} and omits it for null.
func testAccCheckEmptyMapInState(address, attr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s not found in state", address)
		}
		if v, ok := rs.Primary.Attributes[attr+".%"]; !ok || v != "0" {
			return fmt.Errorf("%s: expected %s to be stored as {}, got %q (present: %t)", address, attr, v, ok)
		}
		return nil
	}
}

// objectVersion records a version of the annotated object in one step and asserts it is
// unchanged in a later one, proving no write from Terraform reached the API in between.
type objectVersion struct {
	kind, name, namespace string
	recorded              string
}

func (o *objectVersion) get() (string, error) {
	conn, err := testAccClientset()
	if err != nil {
		return "", err
	}
	ctx := context.Background()
	switch o.kind {
	case "ConfigMap":
		cm, err := conn.CoreV1().ConfigMaps(o.namespace).Get(ctx, o.name, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		return cm.ResourceVersion, nil
	case "Deployment":
		d, err := conn.AppsV1().Deployments(o.namespace).Get(ctx, o.name, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		// The Deployment controller writes status and the revision annotation on its own
		// schedule, so resourceVersion would not show whether Terraform wrote. Compare what
		// Terraform can change instead: the annotation maps and every other manager's entry.
		annotations := maps.Clone(d.Annotations)
		delete(annotations, "deployment.kubernetes.io/revision")
		var managedFields []metav1.ManagedFieldsEntry
		for _, m := range d.ManagedFields {
			if m.Manager != "kube-controller-manager" {
				managedFields = append(managedFields, m)
			}
		}
		fingerprint, err := json.Marshal([]any{annotations, d.Spec.Template.Annotations, managedFields})
		return string(fingerprint), err
	}
	return "", fmt.Errorf("objectVersion: unsupported kind %q", o.kind)
}

func (o *objectVersion) record() resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		v, err := o.get()
		o.recorded = v
		return err
	}
}

func (o *objectVersion) unchanged() resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		v, err := o.get()
		if err != nil {
			return err
		}
		if v != o.recorded {
			return fmt.Errorf("%s %s/%s was written to: %s -> %s", o.kind, o.namespace, o.name, o.recorded, v)
		}
		return nil
	}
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

// Upgrade from SDKv2 (v3.6.0) state that SDKv2 has refreshed

func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_resourceOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_basic(name)
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	target := &objectVersion{kind: "ConfigMap", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionUpdate, []string{"template_annotations"}, target, preCheck, checkDestroy)
}

func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_templateOnly(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_only(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test"})
	target := &objectVersion{kind: "Deployment", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionUpdate, []string{"annotations"}, target, preCheck, checkDestroy)
}

// With metadata.namespace set there is no "" -> null normalisation, so the update comes
// from the unset map alone.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "kube-public"
	config := testAccKubernetesAnnotationsConfig_namespace(name, namespace, "one")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	target := &objectVersion{kind: "ConfigMap", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionUpdate, []string{"template_annotations"}, target, preCheck, checkDestroy)
}

// With both maps configured, the refreshed state matches the framework's and the plan is empty.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_bothMaps(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotations_template_deployment_modified(name)
	preCheck := func() {
		testAccPreCheck(t)
		createDeployment(t, name, namespace)
	}
	checkDestroy := testAccCheckDeploymentAnnotationsDestroy(name, namespace, []string{"test1", "test2", "test3", "test4"})
	target := &objectVersion{kind: "Deployment", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionNoop, nil, target, preCheck, checkDestroy)
}

// SDKv2 dropped a null element without storing it. The framework stores it as null, so the
// first plan adds it to state; nothing is applied to the object.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_nullValue(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotationsConfig_nullValue(name, "null")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"keep", "test1"}, nil)
	target := &objectVersion{kind: "ConfigMap", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionUpdate, []string{"template_annotations"}, target, preCheck, checkDestroy)
}

// SDKv2 state from `namespace = ""` holds "" with no private-state marker, so Read treats it
// as unset and the first plan moves it back to "" in place. That must not replace the
// resource or write to the object, and the next plan must be empty.
func TestAccKubernetesAnnotations_UpgradeFromSDKV2Refreshed_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-migration-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesAnnotationsConfig_namespace(name, "", "one")
	preCheck := func() {
		testAccPreCheck(t)
		createConfigMap(t, name, namespace, nil)
	}
	checkDestroy := testAccCheckConfigMapAnnotationsDestroy(name, namespace, []string{"test1", "test2"}, nil)
	target := &objectVersion{kind: "ConfigMap", name: name, namespace: namespace}
	testAccAnnotationsMigrationRefreshed(t, config, plancheck.ResourceActionUpdate, []string{"template_annotations"}, target, preCheck, checkDestroy)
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
