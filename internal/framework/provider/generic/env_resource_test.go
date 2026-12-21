// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

const envAddress = "kubernetes_env.test"

// The first four tests are the SDKv2 suite, ported with their steps and assertions.

func TestAccKubernetesEnv_DeploymentBasic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-acc-test")
	configMapName := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_env.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			err := confirmExistingEnvs(name, namespace)
			if err != nil {
				return err
			}
			return destroyEnv(name, namespace)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnv_DeploymentBasic(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "NGINX_HOST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "foobar.com"),
					resource.TestCheckResourceAttr(resourceName, "env.1.name", "NGINX_PORT"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value", "90"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "4"),
				),
			},
			{
				Config: testAccKubernetesEnv_DeploymentBasic_modified(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "NGINX_HOST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "hashicorp.com"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.key", "two"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.key", "three"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "3"),
				),
			},
		},
	})
}

func TestAccKubernetesEnv_CronJobBasic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-acc-test")
	configMapName := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_env.demo"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createCronJobEnv(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			err := confirmExistingCronJobEnvs(name, namespace)
			if err != nil {
				return err
			}
			return destroyCronJobEnv(name, namespace)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnv_CronJobBasic(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "TEST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "123"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "3"),
				),
			},
			{
				Config: testAccKubernetesEnv_CronJobModified(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "TEST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "123"),
					resource.TestCheckResourceAttr(resourceName, "env.1.name", "website"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value", "hashicorp.com"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.key", "two"),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.key", "three"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "4"),
				),
			},
		},
	})
}

func TestAccKubernetesEnv_Deployment_initContainer(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-acc-test")
	configMapName := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_env.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createInitContainerEnv(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			err := confirmExistingEnvs(name, namespace)
			if err != nil {
				return err
			}
			return destroyEnv(name, namespace)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnv_Deployment_initContainer(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "NGINX_HOST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "foobar.com"),
					resource.TestCheckResourceAttr(resourceName, "env.1.name", "NGINX_PORT"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value", "90"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "4"),
				),
			},
			{
				Config: testAccKubernetesEnv_modified_initContainer(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "apps/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "NGINX_HOST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "hashicorp.com"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.key", "two"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.key", "three"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "3"),
				),
			},
		},
	})
}

func TestAccKubernetesEnv_CronJob_initContainer(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	secretName := acctest.RandomWithPrefix("tf-acc-test")
	configMapName := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_env.demo"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createCronJobInitContainerEnv(t, name, namespace)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			err := confirmExistingCronJobEnvs(name, namespace)
			if err != nil {
				return err
			}
			return destroyCronJobEnv(name, namespace)
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnv_CronJob_initContainer(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "TEST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "123"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.1.value_from.0.secret_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.config_map_key_ref.0.key", "one"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "3"),
				),
			},
			{
				Config: testAccKubernetesEnv_CronJobModified_initContainer(secretName, configMapName, name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "api_version", "batch/v1"),
					resource.TestCheckResourceAttr(resourceName, "kind", "CronJob"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "env.0.name", "TEST"),
					resource.TestCheckResourceAttr(resourceName, "env.0.value", "123"),
					resource.TestCheckResourceAttr(resourceName, "env.1.name", "website"),
					resource.TestCheckResourceAttr(resourceName, "env.1.value", "hashicorp.com"),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.name", secretName),
					resource.TestCheckResourceAttr(resourceName, "env.2.value_from.0.secret_key_ref.0.key", "two"),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.name", configMapName),
					resource.TestCheckResourceAttr(resourceName, "env.3.value_from.0.config_map_key_ref.0.key", "three"),
					resource.TestCheckResourceAttr(resourceName, "env.#", "4"),
				),
			},
		},
	})
}

// Tests added with the migration.

// Unset value, key, name and optional default to "" and false, as SDKv2 stored them. An
// explicit value = "" and an env with only a name must both plan empty after apply, which
// every step checks.
func TestAccKubernetesEnv_emptyValues(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, []string{"EMPTY", "NAME_ONLY", "FROM_SECRET"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_emptyValues(name),
				ConfigStateChecks: []statecheck.StateCheck{
					// As in SDKv2, an unset namespace is stored as "".
					statecheck.ExpectKnownValue(envAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.#", "3"),
					resource.TestCheckResourceAttr(envAddress, "env.0.name", "EMPTY"),
					resource.TestCheckResourceAttr(envAddress, "env.0.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.0.value_from.#", "0"),
					resource.TestCheckResourceAttr(envAddress, "env.1.name", "NAME_ONLY"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.2.name", "FROM_SECRET"),
					resource.TestCheckResourceAttr(envAddress, "env.2.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.key", "k"),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.name", "missing-secret"),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.optional", "false"),
					resource.TestCheckNoResourceAttr(envAddress, "force"),
					resource.TestCheckResourceAttr(envAddress, "field_manager", "Terraform"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "NAME_ONLY"}),
				),
			},
			{
				Config: testAccKubernetesEnvConfig_emptyValuesUpdated(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.#", "3"),
					resource.TestCheckResourceAttr(envAddress, "env.0.value", "now-set"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value", "also-set"),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.optional", "true"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "EMPTY", Value: "now-set"}),
				),
			},
			{
				Config: testAccKubernetesEnvConfig_emptyValues(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.0.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.1.value", ""),
					resource.TestCheckResourceAttr(envAddress, "env.2.value_from.0.secret_key_ref.0.optional", "false"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "EMPTY"}),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{
						Name: "FROM_SECRET",
						ValueFrom: &v1.EnvVarSource{SecretKeyRef: &v1.SecretKeySelector{
							LocalObjectReference: v1.LocalObjectReference{Name: "missing-secret"},
							Key:                  "k",
							Optional:             ptr.To(false),
						}},
					}),
				),
			},
		},
	})
}

// field_ref and resource_field_ref never reached the API in SDKv2: field_path, resource and
// divisor were dropped from the request, so every apply failed. The live object shows they
// are sent now. divisor keeps the configured spelling when the API returns an equal
// quantity in canonical form ("1000m" is returned as "1").
func TestAccKubernetesEnv_fieldRefs(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, []string{"POD_NAME", "CPU_LIMIT"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_fieldRefs(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.0.value_from.0.field_ref.0.api_version", "v1"),
					resource.TestCheckResourceAttr(envAddress, "env.0.value_from.0.field_ref.0.field_path", "metadata.name"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.container_name", "nginx"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.resource", "limits.cpu"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.divisor", "1000m"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{
						Name: "POD_NAME",
						ValueFrom: &v1.EnvVarSource{FieldRef: &v1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.name",
						}},
					}),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{
						Name: "CPU_LIMIT",
						ValueFrom: &v1.EnvVarSource{ResourceFieldRef: &v1.ResourceFieldSelector{
							ContainerName: "nginx",
							Resource:      "limits.cpu",
							Divisor:       k8sresource.MustParse("1"),
						}},
					}),
				),
			},
			{
				Config: testAccKubernetesEnvConfig_fieldRefsUpdated(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.0.value_from.0.field_ref.0.field_path", "metadata.namespace"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.resource", "requests.memory"),
					resource.TestCheckResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.divisor", "1Mi"),
					resource.TestCheckNoResourceAttr(envAddress, "env.1.value_from.0.resource_field_ref.0.container_name"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{
						Name: "POD_NAME",
						ValueFrom: &v1.EnvVarSource{FieldRef: &v1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.namespace",
						}},
					}),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{
						Name: "CPU_LIMIT",
						ValueFrom: &v1.EnvVarSource{ResourceFieldRef: &v1.ResourceFieldSelector{
							Resource: "requests.memory",
							Divisor:  k8sresource.MustParse("1Mi"),
						}},
					}),
				),
			},
		},
	})
}

// Removing an env from config removes it from the object, because the field manager no
// longer applies it, and leaves the env created outside Terraform.
func TestAccKubernetesEnv_removeEnv(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE", "TWO"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_twoEnvs(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.#", "2"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "TWO", Value: "2"}),
				),
			},
			{
				Config: testAccKubernetesEnvConfig_oneEnv(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "env.#", "1"),
					resource.TestCheckResourceAttr(envAddress, "env.0.name", "ONE"),
					testAccCheckDeploymentEnvAbsent(name, namespace, "TWO"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "TEST", Value: "123"}),
				),
			},
		},
	})
}

func TestAccKubernetesEnv_namespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			createNamespace(t, namespace)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckEnvNamespaceDestroy(name, namespace, []string{"ONE"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_namespace(name, namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "metadata.0.namespace", namespace),
					resource.TestCheckResourceAttr(envAddress, "id", fmt.Sprintf("apiVersion=apps/v1,kind=Deployment,name=%s,namespace=%s", name, namespace)),
					resource.TestCheckResourceAttr(envAddress, "env.0.value", "1"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "ONE", Value: "1"}),
				),
			},
		},
	})
}

// An explicit namespace = "" targets the default namespace. Read must keep the configured ""
// in state, or every later plan replaces the resource.
func TestAccKubernetesEnv_emptyNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_namespace(name, "")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"}),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(envAddress, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("")),
				},
				Check: testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "ONE", Value: "1"}),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// As in SDKv2, Read warns and keeps state when the target object is gone, instead of
// removing the resource and planning to create it against an object that does not exist.
func TestAccKubernetesEnv_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"
	config := testAccKubernetesEnvConfig_oneEnv(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, nil),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					if err := destroyEnv(name, namespace); err != nil {
						t.Fatal(err)
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(envAddress, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// A field owned by another manager conflicts unless force is set, as in SDKv2.
func TestAccKubernetesEnv_conflict(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, nil),
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_overrideTest(name, false),
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config: testAccKubernetesEnvConfig_overrideTest(name, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "force", "true"),
					resource.TestCheckResourceAttr(envAddress, "env.0.value", "456"),
					testAccCheckDeploymentEnvVar(name, namespace, v1.EnvVar{Name: "TEST", Value: "456"}),
				),
			},
		},
	})
}

// Changing only field_manager or force is an in-place update, as in SDKv2.
func TestAccKubernetesEnv_fieldManager(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_oneEnv(name),
			},
			{
				Config: testAccKubernetesEnvConfig_fieldManager(name, "tf-acc-env-manager"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(envAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(envAddress, "field_manager", "tf-acc-env-manager"),
					testAccCheckDeploymentFieldManager(name, namespace, "tf-acc-env-manager"),
				),
			},
		},
	})
}

func TestAccKubernetesEnv_missingTarget(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_oneEnv(name),
				ExpectError: regexp.MustCompile(`The\s+resource\s+"` + name + `"\s+does\s+not\s+exist`),
			},
		},
	})
}

// Plan-time validation carried over from SDKv2.

func TestAccKubernetesEnv_containerAndInitContainer(t *testing.T) {
	containers := `container = "a"
  init_container = "b"`
	config := testAccKubernetesEnvConfig_containers(containers, "Deployment")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)Exactly\s+one\s+of\s+these\s+attributes\s+must\s+be\s+configured.*\[container,init_container\]`),
			},
		},
	})
}

func TestAccKubernetesEnv_noContainer(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_containers("", "Deployment"),
				ExpectError: regexp.MustCompile(`(?s)Exactly\s+one\s+of\s+these\s+attributes\s+must\s+be\s+configured.*\[container,init_container\]`),
			},
		},
	})
}

func TestAccKubernetesEnv_whitespaceContainer(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_containers(`init_container = " "`, "Deployment"),
				ExpectError: regexp.MustCompile(`(?s)init_container.*must\s+not\s+be\s+empty\s+or\s+whitespace`),
			},
		},
	})
}

func TestAccKubernetesEnv_invalidKind(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_containers(`container = "a"`, "ConfigMap"),
				ExpectError: regexp.MustCompile(`(?s)kind.*value\s+must\s+be\s+one\s+of`),
			},
		},
	})
}

// SDKv2 matched kind case-insensitively.
func TestAccKubernetesEnv_kindCaseInsensitive(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:             testAccKubernetesEnvConfig_containers(`container = "a"`, "deployment"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccKubernetesEnv_missingEnv(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_missingEnv(),
				ExpectError: regexp.MustCompile(`Block\s+env\s+must\s+have\s+a\s+configuration\s+value`),
			},
		},
	})
}

func TestAccKubernetesEnv_missingMetadata(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_missingMetadata(),
				ExpectError: regexp.MustCompile(`Block\s+metadata\s+must\s+have\s+a\s+configuration\s+value`),
			},
		},
	})
}

func TestAccKubernetesEnv_invalidDivisor(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesEnvConfig_divisor("not-a-quantity"),
				ExpectError: regexp.MustCompile(`(?s)divisor.*quantities\s+must\s+match`),
			},
		},
	})
}

// The resource has no importer, as documented: it adopts environment variables on an object
// that already exists, which is the equivalent of an import. (The SDKv2 importer always
// failed with `could not find container with name ""`.)
func TestAccKubernetesEnv_importNotSupported(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := "default"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := createEnv(t, name, namespace); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDeploymentEnvDestroy(name, namespace, []string{"ONE"}),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesEnvConfig_oneEnv(name),
			},
			{
				ResourceName:  envAddress,
				ImportState:   true,
				ImportStateId: fmt.Sprintf("apiVersion=apps/v1,kind=Deployment,name=%s", name),
				ExpectError:   regexp.MustCompile(`(?s)Resource\s+Import\s+Not\s+Implemented`),
			},
		},
	})
}

func createInitContainerEnv(t *testing.T, name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()

	var deploy appsv1.Deployment = appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": "terraform",
				},
			},
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "terraform",
					},
				},
				Spec: v1.PodSpec{
					Containers: []v1.Container{
						{
							Name:  "nginx",
							Image: "nginx",
							Env: []v1.EnvVar{
								{
									Name:  "TEST",
									Value: "123",
								},
							},
						},
					},
					InitContainers: []v1.Container{
						{
							Name:  "hello",
							Image: "busybox",
							Env: []v1.EnvVar{
								{
									Name:  "one",
									Value: "123",
								},
							},
						},
					},
				},
			},
		},
	}
	_, err = conn.AppsV1().Deployments(namespace).Create(ctx, &deploy, metav1.CreateOptions{})
	if err != nil {
		t.Error("could not create test deployment")
		t.Fatal(err)
	}

	return err
}

func createEnv(t *testing.T, name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()

	var deploy appsv1.Deployment = appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": "terraform",
				},
			},
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "terraform",
					},
				},
				Spec: v1.PodSpec{
					Containers: []v1.Container{
						{
							Name:  "nginx",
							Image: "nginx",
							Env: []v1.EnvVar{
								{
									Name:  "TEST",
									Value: "123",
								},
							},
						},
					},
				},
			},
		},
	}
	_, err = conn.AppsV1().Deployments(namespace).Create(ctx, &deploy, metav1.CreateOptions{})
	if err != nil {
		t.Error("could not create test deployment")
		t.Fatal(err)
	}

	return err
}

func createCronJobEnv(t *testing.T, name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()

	var failJobLimit int32 = 5
	var startingDeadlineSeconds int64 = 2
	var successfulJobsLimit int32 = 2
	var boLimit int32 = 2
	var ttl int32 = 2
	var cronjob batchv1.CronJob = batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: batchv1.CronJobSpec{
			StartingDeadlineSeconds:    &startingDeadlineSeconds,
			FailedJobsHistoryLimit:     &failJobLimit,
			SuccessfulJobsHistoryLimit: &successfulJobsLimit,
			ConcurrencyPolicy:          "Replace",
			Schedule:                   "1 0 * * *",
			JobTemplate: batchv1.JobTemplateSpec{
				Spec: batchv1.JobSpec{
					BackoffLimit:            &boLimit,
					TTLSecondsAfterFinished: &ttl,
					Template: v1.PodTemplateSpec{
						Spec: v1.PodSpec{
							RestartPolicy: "Never",
							Containers: []v1.Container{
								{
									Name:    "hello",
									Image:   "busybox",
									Command: []string{"/bin/sh", "-c", "date; echo Goodbye from the Kubernetes cluster"},
									Env: []v1.EnvVar{
										{
											Name:  "kubernetes",
											Value: "80",
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	_, err = conn.BatchV1().CronJobs(namespace).Create(ctx, &cronjob, metav1.CreateOptions{})
	if err != nil {
		t.Error("could not create test cronjob")
		t.Fatal(err)
	}

	return err
}

func createCronJobInitContainerEnv(t *testing.T, name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()

	failJobLimit := ptr.To(int32(2))
	startingDeadlineSeconds := ptr.To(int64(2))
	successfulJobsLimit := ptr.To(int32(2))
	boLimit := ptr.To(int32(2))
	ttl := ptr.To(int32(2))
	cronjob := batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: batchv1.CronJobSpec{
			StartingDeadlineSeconds:    startingDeadlineSeconds,
			FailedJobsHistoryLimit:     failJobLimit,
			SuccessfulJobsHistoryLimit: successfulJobsLimit,
			ConcurrencyPolicy:          "Replace",
			Schedule:                   "1 0 * * *",
			JobTemplate: batchv1.JobTemplateSpec{
				Spec: batchv1.JobSpec{
					BackoffLimit:            boLimit,
					TTLSecondsAfterFinished: ttl,
					Template: v1.PodTemplateSpec{
						Spec: v1.PodSpec{
							RestartPolicy: "Never",
							Containers: []v1.Container{
								{
									Name:    "hello",
									Image:   "busybox",
									Command: []string{"/bin/sh", "-c", "date; echo Goodbye from the Kubernetes cluster"},
									Env: []v1.EnvVar{
										{
											Name:  "kubernetes",
											Value: "80",
										},
									},
								},
							},
							InitContainers: []v1.Container{
								{
									Name:  "nginx",
									Image: "nginx",
									Env: []v1.EnvVar{
										{
											Name:  "TEST",
											Value: "123",
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	_, err = conn.BatchV1().CronJobs(namespace).Create(ctx, &cronjob, metav1.CreateOptions{})
	if err != nil {
		t.Error("could not create test cronjob")
		t.Fatal(err)
	}

	return err
}

func destroyEnv(name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	err = conn.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	return err
}

func destroyCronJobEnv(name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	err = conn.BatchV1().CronJobs(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	return err
}

func confirmExistingEnvs(name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	deploy, err := conn.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	deployEnv := deploy.Spec.Template.Spec.Containers[0].Env
	if len(deployEnv) == 0 {
		return fmt.Errorf("environment variables not managed by terraform were removed")
	}
	return err
}

func confirmExistingCronJobEnvs(name, namespace string) error {
	conn, err := testAccClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	cronjob, err := conn.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	cronjobEnv := cronjob.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env
	if len(cronjobEnv) == 0 {
		return fmt.Errorf("environment variables not managed by terraform were removed")
	}
	return err
}

// testAccCheckDeploymentEnvDestroy asserts that destroying kubernetes_env removed the
// environment variables it applied, then deletes the Deployment. TEST, which the Deployment
// was created with, must survive unless a test forced ownership of it.
func testAccCheckDeploymentEnvDestroy(name, namespace string, managedNames []string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		d, err := conn.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, c := range d.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				for _, managed := range managedNames {
					if e.Name == managed {
						return fmt.Errorf("Deployment %s/%s: env %q still present after destroy", namespace, name, e.Name)
					}
				}
			}
		}
		return conn.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

func testAccCheckEnvNamespaceDestroy(name, namespace string, managedNames []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if err := testAccCheckDeploymentEnvDestroy(name, namespace, managedNames)(s); err != nil {
			return err
		}
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		return conn.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{})
	}
}

// The live-object checks show what state cannot: the request that reached the API, and env
// vars that Read filters out of state.

func testAccDeploymentContainerEnv(name, namespace string) ([]v1.EnvVar, error) {
	conn, err := testAccClientset()
	if err != nil {
		return nil, err
	}
	d, err := conn.AppsV1().Deployments(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return d.Spec.Template.Spec.Containers[0].Env, nil
}

func testAccCheckDeploymentEnvVar(name, namespace string, want v1.EnvVar) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		env, err := testAccDeploymentContainerEnv(name, namespace)
		if err != nil {
			return err
		}
		for _, e := range env {
			if e.Name != want.Name {
				continue
			}
			if !equality.Semantic.DeepEqual(e, want) {
				return fmt.Errorf("Deployment %s/%s env %q: want %+v, got %+v", namespace, name, want.Name, want, e)
			}
			return nil
		}
		return fmt.Errorf("Deployment %s/%s: env %q not found in %+v", namespace, name, want.Name, env)
	}
}

func testAccCheckDeploymentEnvAbsent(name, namespace, envName string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		env, err := testAccDeploymentContainerEnv(name, namespace)
		if err != nil {
			return err
		}
		for _, e := range env {
			if e.Name == envName {
				return fmt.Errorf("Deployment %s/%s: env %q should be absent, got %+v", namespace, name, envName, e)
			}
		}
		return nil
	}
}

func testAccCheckDeploymentFieldManager(name, namespace, manager string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		d, err := conn.AppsV1().Deployments(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for _, mf := range d.ManagedFields {
			if mf.Manager == manager && mf.Operation == metav1.ManagedFieldsOperationApply {
				return nil
			}
		}
		return fmt.Errorf("Deployment %s/%s: no Apply entry for field manager %q", namespace, name, manager)
	}
}

func testAccKubernetesEnv_DeploymentBasic(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "NGINX_HOST"
    value = "foobar.com"
  }

  env {
    name  = "NGINX_PORT"
    value = "90"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"
    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }

}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_DeploymentBasic_modified(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "NGINX_HOST"
    value = "hashicorp.com"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "two"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "three"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_modified_initContainer(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "test" {
  init_container = "hello"
  api_version    = "apps/v1"
  kind           = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "NGINX_HOST"
    value = "hashicorp.com"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "two"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "three"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_CronJobBasic(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "demo" {
  container   = "hello"
  api_version = "batch/v1"
  kind        = "CronJob"
  metadata {
    name      = "%s"
    namespace = "%s"
  }
  env {
    name  = "TEST"
    value = "123"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_CronJobModified(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "demo" {
  container   = "hello"
  api_version = "batch/v1"
  kind        = "CronJob"
  metadata {
    name      = "%s"
    namespace = "%s"
  }
  env {
    name  = "TEST"
    value = "123"
  }

  env {
    name  = "website"
    value = "hashicorp.com"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "two"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "three"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_CronJobModified_initContainer(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "demo" {
  init_container = "nginx"
  api_version    = "batch/v1"
  kind           = "CronJob"
  metadata {
    name      = "%s"
    namespace = "%s"
  }
  env {
    name  = "TEST"
    value = "123"
  }

  env {
    name  = "website"
    value = "hashicorp.com"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "two"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "three"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_Deployment_initContainer(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "test" {
  init_container = "hello"
  api_version    = "apps/v1"
  kind           = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "NGINX_HOST"
    value = "foobar.com"
  }

  env {
    name  = "NGINX_PORT"
    value = "90"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"
    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }

}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnv_CronJob_initContainer(secretName, configMapName, name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "ONE"
  }
}

resource "kubernetes_env" "demo" {
  init_container = "nginx"
  api_version    = "batch/v1"
  kind           = "CronJob"
  metadata {
    name      = "%s"
    namespace = "%s"
  }
  env {
    name  = "TEST"
    value = "123"
  }

  env {
    name = "EXPORTED_VARIABLE_FROM_SECRET"

    value_from {
      secret_key_ref {
        name     = "${kubernetes_secret_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }


  env {
    name = "EXPORTED_VARIABLE_FROM_CONFIG_MAP"
    value_from {
      config_map_key_ref {
        name     = "${kubernetes_config_map_v1.test.metadata.0.name}"
        key      = "one"
        optional = true
      }
    }
  }
}
	`, secretName, configMapName, name, namespace)
}

func testAccKubernetesEnvConfig_emptyValues(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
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
`, name)
}

func testAccKubernetesEnvConfig_emptyValuesUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  env {
    name  = "EMPTY"
    value = "now-set"
  }
  env {
    name  = "NAME_ONLY"
    value = "also-set"
  }
  env {
    name = "FROM_SECRET"
    value_from {
      secret_key_ref {
        name     = "missing-secret"
        key      = "k"
        optional = true
      }
    }
  }
}
`, name)
}

func testAccKubernetesEnvConfig_fieldRefs(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  env {
    name = "POD_NAME"
    value_from {
      field_ref {
        field_path = "metadata.name"
      }
    }
  }
  env {
    name = "CPU_LIMIT"
    value_from {
      resource_field_ref {
        container_name = "nginx"
        resource       = "limits.cpu"
        divisor        = "1000m"
      }
    }
  }
}
`, name)
}

func testAccKubernetesEnvConfig_fieldRefsUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  env {
    name = "POD_NAME"
    value_from {
      field_ref {
        api_version = "v1"
        field_path  = "metadata.namespace"
      }
    }
  }
  env {
    name = "CPU_LIMIT"
    value_from {
      resource_field_ref {
        resource = "requests.memory"
        divisor  = "1Mi"
      }
    }
  }
}
`, name)
}

func testAccKubernetesEnvConfig_twoEnvs(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  env {
    name  = "ONE"
    value = "1"
  }
  env {
    name  = "TWO"
    value = "2"
  }
}
`, name)
}

func testAccKubernetesEnvConfig_oneEnv(name string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = %q
  }
  env {
    name  = "ONE"
    value = "1"
  }
}
`, name)
}

func testAccKubernetesEnvConfig_namespace(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name      = %q
    namespace = %q
  }
  env {
    name  = "ONE"
    value = "1"
  }
}
`, name, namespace)
}

func testAccKubernetesEnvConfig_overrideTest(name string, force bool) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  force       = %t
  metadata {
    name = %q
  }
  env {
    name  = "TEST"
    value = "456"
  }
}
`, force, name)
}

func testAccKubernetesEnvConfig_fieldManager(name, fieldManager string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container     = "nginx"
  api_version   = "apps/v1"
  kind          = "Deployment"
  field_manager = %q
  metadata {
    name = %q
  }
  env {
    name  = "ONE"
    value = "1"
  }
}
`, fieldManager, name)
}

func testAccKubernetesEnvConfig_containers(containers, kind string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  %s
  api_version = "apps/v1"
  kind        = %q
  metadata {
    name = "validation-only"
  }
  env {
    name  = "ONE"
    value = "1"
  }
}
`, containers, kind)
}

func testAccKubernetesEnvConfig_missingEnv() string {
	return `resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = "validation-only"
  }
}
`
}

func testAccKubernetesEnvConfig_missingMetadata() string {
	return `resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  env {
    name  = "ONE"
    value = "1"
  }
}
`
}

func testAccKubernetesEnvConfig_divisor(divisor string) string {
	return fmt.Sprintf(`resource "kubernetes_env" "test" {
  container   = "nginx"
  api_version = "apps/v1"
  kind        = "Deployment"
  metadata {
    name = "validation-only"
  }
  env {
    name = "CPU"
    value_from {
      resource_field_ref {
        resource = "limits.cpu"
        divisor  = %q
      }
    }
  }
}
`, divisor)
}
