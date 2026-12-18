// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccKubernetesCronJobV1_basic(t *testing.T) {
	var conf1, conf2 batchv1.CronJob
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	imageName := kubetest.BusyboxImage
	resourceName := "kubernetes_cron_job_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
		},

		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1Config_basic(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf1),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.hashicorp", "terraform"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "spec.0.schedule"),
					resource.TestCheckResourceAttrSet(resourceName, "spec.0.timezone"),
					resource.TestCheckResourceAttr(resourceName, "spec.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.concurrency_policy", "Replace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.failed_jobs_history_limit", "5"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.schedule", "1 0 * * *"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.timezone", "Etc/UTC"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.starting_deadline_seconds", "10"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.successful_jobs_history_limit", "10"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.suspend", "true"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.metadata.0.annotations.cluster-autoscaler.kubernetes.io/safe-to-evict", "false"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.parallelism", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.backoff_limit", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.template.0.metadata.0.annotations.controller.kubernetes.io/pod-deletion-cost", "10000"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.template.0.spec.0.container.0.name", "hello"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.template.0.spec.0.container.0.image", imageName),
				),
			},
			{
				Config: testAccKubernetesCronJobV1Config_modified(name, "test"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf2),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "spec.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.concurrency_policy", "Allow"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.failed_jobs_history_limit", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.schedule", "1 0 * * *"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.timezone", ""),
					resource.TestCheckResourceAttr(resourceName, "spec.0.starting_deadline_seconds", "0"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.successful_jobs_history_limit", "3"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.suspend", "false"),
					testAccCheckKubernetesCronJobV1ForceNew(&conf1, &conf2, false),
				),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_extra(t *testing.T) {
	var conf batchv1.CronJob
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	imageName := kubetest.BusyboxImage
	resourceName := "kubernetes_cron_job_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
		},

		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1Config_extra(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "spec.0.schedule"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.concurrency_policy", "Forbid"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.successful_jobs_history_limit", "10"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.failed_jobs_history_limit", "10"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.starting_deadline_seconds", "60"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.backoff_limit", "2"),
				),
			},
			{
				Config: testAccKubernetesCronJobV1Config_extraModified(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "spec.0.schedule"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.concurrency_policy", "Forbid"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.successful_jobs_history_limit", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.failed_jobs_history_limit", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.starting_deadline_seconds", "120"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.backoff_limit", "3"),
				),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_identity(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	imageName := kubetest.BusyboxImage
	resourceName := "kubernetes_cron_job_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
		},
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1Config_basic(name, imageName),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(
						resourceName, map[string]knownvalue.Check{
							"namespace":   knownvalue.StringExact("default"),
							"name":        knownvalue.StringExact(name),
							"api_version": knownvalue.StringExact("batch/v1"),
							"kind":        knownvalue.StringExact("CronJob"),
						},
					),
				},
			},
			{
				ResourceName:    resourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestAccKubernetesCronJobV1_minimalWithTemplateNamespace(t *testing.T) {
	var conf1, conf2 batchv1.CronJob

	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_cron_job_v1.test"
	imageName := kubetest.BusyboxImage

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1ConfigMinimal(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf1),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.metadata.0.namespace", ""),
				),
			},
			{
				Config: testAccKubernetesCronJobV1ConfigMinimalWithJobTemplateNamespace(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf2),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttrSet(resourceName, "spec.0.job_template.0.metadata.0.namespace"),
					testAccCheckKubernetesCronJobV1ForceNew(&conf1, &conf2, true),
				),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_minimalWithPodFailurePolicy(t *testing.T) {
	var conf1, conf2 batchv1.CronJob

	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_cron_job_v1.test"
	imageName := kubetest.BusyboxImage

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
		},

		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1ConfigMinimal(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf1),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.metadata.0.namespace", ""),
				),
			},
			{
				Config: testAccKubernetesCronJobV1ConfigMinimalWithPodFailurePolicy(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf2),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.action", "FailJob"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.container_name", "test"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.#", "3"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.0", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.1", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.2", "42"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.action", "Ignore"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.on_pod_condition.0.type", "DisruptionTarget"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.on_pod_condition.0.status", "False"),
					testAccCheckKubernetesCronJobV1ForceNew(&conf1, &conf2, true),
				),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_minimalWithBackoffLimitPerIndex(t *testing.T) {
	var conf1, conf2 batchv1.CronJob

	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_cron_job_v1.test"
	imageName := kubetest.BusyboxImage

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.29.0")
		},

		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesCronJobV1ConfigMinimal(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf1),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.metadata.0.namespace", ""),
				),
			},
			{
				Config: testAccKubernetesCronJobV1ConfigMinimalWithBackoffLimitPerIndex(name, imageName),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf2),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.namespace"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.backoff_limit_per_index", "3"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.backoff_limit", "2147483647"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.max_failed_indexes", "4"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.action", "FailJob"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.container_name", "test"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.#", "3"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.0", "1"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.1", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.0.on_exit_codes.0.values.2", "42"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.action", "Ignore"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.on_pod_condition.0.type", "DisruptionTarget"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.job_template.0.spec.0.pod_failure_policy.0.rule.1.on_pod_condition.0.status", "False"),
					testAccCheckKubernetesCronJobV1ForceNew(&conf1, &conf2, true),
				),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_upgrade(t *testing.T) {
	for _, test := range []struct {
		name   string
		config func(string, string) string
	}{
		{"minimal", testAccKubernetesCronJobV1ConfigMinimal},
		{"configured", testAccKubernetesCronJobV1Config_basic},
	} {
		t.Run(test.name, func(t *testing.T) {
			name := "tf-acc-cron-upgrade-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
			config := test.config(name, kubetest.BusyboxImage)
			var before, after batchv1.CronJob
			resource.ParallelTest(t, resource.TestCase{
				PreCheck: func() {
					kubetest.PreCheck(t)
					kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
				},
				CheckDestroy: testAccCheckKubernetesCronJobV1Destroy,
				Steps: []resource.TestStep{
					{
						ExternalProviders: kubetest.ReleasedProvider("3.2.1"),
						Config:            config,
						Check:             testAccCheckKubernetesCronJobV1Exists("kubernetes_cron_job_v1.test", &before),
					},
					{
						ProtoV6ProviderFactories: kubetest.ProviderFactories,
						Config:                   config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							testAccCheckKubernetesCronJobV1Exists("kubernetes_cron_job_v1.test", &after),
							testAccCheckKubernetesCronJobV1ForceNew(&before, &after, false),
							func(_ *terraform.State) error {
								if !reflect.DeepEqual(before.Spec, after.Spec) {
									return fmt.Errorf("migration changed the CronJob API spec:\nbefore: %#v\nafter: %#v", before.Spec, after.Spec)
								}
								return nil
							},
						),
					},
					{
						ProtoV6ProviderFactories: kubetest.ProviderFactories,
						Config:                   config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
					},
					{
						ProtoV6ProviderFactories: kubetest.ProviderFactories,
						ResourceName:             "kubernetes_cron_job_v1.test",
						ImportState:              true,
						ImportStateVerify:        true,
						// The minimal CronJob runs every minute, and its status updates change the resource version.
						ImportStateVerifyIgnore: []string{"metadata.0.resource_version"},
					},
				},
			})
		})
	}
}

func TestAccKubernetesCronJobV1_disappears(t *testing.T) {
	var object batchv1.CronJob
	name := "tf-acc-cron-gone-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{{
			Config: testAccKubernetesCronJobV1ConfigMinimal(name, kubetest.BusyboxImage),
			Check: resource.ComposeAggregateTestCheckFunc(
				testAccCheckKubernetesCronJobV1Exists("kubernetes_cron_job_v1.test", &object),
				func(_ *terraform.State) error {
					client, err := kubetest.Clientset()
					if err != nil {
						return err
					}
					return client.BatchV1().CronJobs(object.Namespace).Delete(context.Background(), object.Name, metav1.DeleteOptions{})
				},
			),
			ExpectNonEmptyPlan: true,
		}},
	})
}

func TestAccKubernetesCronJobV1_defaultsAfterRemoval(t *testing.T) {
	name := "tf-acc-cron-default-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	minimal := testAccKubernetesCronJobV1ConfigMinimal(name, kubetest.BusyboxImage)
	configured := strings.Replace(minimal, `schedule = "*/1 * * * *"`, `schedule = "*/1 * * * *"
    failed_jobs_history_limit = 0
    successful_jobs_history_limit = 0
    suspend = true
    timezone = "Etc/UTC"
    starting_deadline_seconds = 20`, 1)
	if configured == minimal {
		t.Fatal("default-removal test did not configure overrides")
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configured,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.failed_jobs_history_limit", "0"),
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.successful_jobs_history_limit", "0"),
				),
			},
			{
				Config: minimal,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.failed_jobs_history_limit", "1"),
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.successful_jobs_history_limit", "3"),
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.timezone", ""),
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.suspend", "false"),
					resource.TestCheckResourceAttr("kubernetes_cron_job_v1.test", "spec.0.starting_deadline_seconds", "0"),
				),
			},
			{
				Config: minimal,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// False and "" are values a CronJob update must send, not omissions.
func TestAccKubernetesCronJobV1_falseAndEmptyValues(t *testing.T) {
	var before, after batchv1.CronJob
	name := "tf-acc-cron-false-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	const address = "kubernetes_cron_job_v1.test"
	minimal := testAccKubernetesCronJobV1ConfigMinimal(name, kubetest.BusyboxImage)
	utc := strings.Replace(minimal, `schedule = "*/1 * * * *"`, `schedule = "*/1 * * * *"
    timezone = "UTC"`, 1)
	noEscalation := strings.Replace(utc, `command = ["sleep", "5"]`, `command = ["sleep", "5"]
              security_context {
                allow_privilege_escalation = false
              }`, 1)
	noTimezone := strings.Replace(noEscalation, `timezone = "UTC"`, `timezone = ""`, 1)
	update := resource.ConfigPlanChecks{
		PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)},
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}
	live := func(check func(batchv1.CronJobSpec) error) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			testAccCheckKubernetesCronJobV1Exists(address, &after),
			testAccCheckKubernetesCronJobV1ForceNew(&before, &after, false),
			func(*terraform.State) error { return check(after.Spec) },
		)
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.25.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: utc,
				Check:  testAccCheckKubernetesCronJobV1Exists(address, &before),
			},
			{
				Config:           noEscalation,
				ConfigPlanChecks: update,
				Check: live(func(spec batchv1.CronJobSpec) error {
					sc := spec.JobTemplate.Spec.Template.Spec.Containers[0].SecurityContext
					if sc == nil || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
						return fmt.Errorf("live securityContext = %+v, want allowPrivilegeEscalation false", sc)
					}
					return nil
				}),
			},
			{
				Config:           noTimezone,
				ConfigPlanChecks: update,
				Check: live(func(spec batchv1.CronJobSpec) error {
					if spec.TimeZone != nil {
						return fmt.Errorf("live timeZone = %q, want unset", *spec.TimeZone)
					}
					return nil
				}),
			},
		},
	})
}

func TestAccKubernetesCronJobV1_keepsUnmanagedFields(t *testing.T) {
	var before, after batchv1.CronJob
	name := "tf-acc-cron-unmanaged-" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	const address = "kubernetes_cron_job_v1.test"
	minimal := testAccKubernetesCronJobV1ConfigMinimal(name, kubetest.BusyboxImage)
	rescheduled := strings.Replace(minimal, `schedule = "*/1 * * * *"`, `schedule = "*/2 * * * *"`, 1)
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.29.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: minimal,
				Check:  testAccCheckKubernetesCronJobV1Exists(address, &before),
			},
			{
				// Another tool sets a field the provider does not manage.
				PreConfig: func() {
					client, err := kubetest.Clientset()
					if err != nil {
						t.Fatal(err)
					}
					patch := []byte(`{"spec":{"jobTemplate":{"spec":{"podReplacementPolicy":"Failed"}}}}`)
					if _, err := client.BatchV1().CronJobs(before.Namespace).Patch(context.Background(), name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
						t.Fatal(err)
					}
				},
				Config: rescheduled,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(address, &after),
					testAccCheckKubernetesCronJobV1ForceNew(&before, &after, false),
					func(*terraform.State) error {
						if after.Spec.Schedule != "*/2 * * * *" {
							return fmt.Errorf("live schedule = %q", after.Spec.Schedule)
						}
						if policy := after.Spec.JobTemplate.Spec.PodReplacementPolicy; policy == nil || *policy != batchv1.Failed {
							return fmt.Errorf("live podReplacementPolicy = %v, want Failed", policy)
						}
						return nil
					},
				),
			},
		},
	})
}

func testAccCheckKubernetesCronJobV1Destroy(s *terraform.State) error {
	conn, err := kubetest.Clientset()
	if err != nil {
		return err
	}
	ctx := context.TODO()

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_cron_job_v1" {
			continue
		}

		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}

		_, err = conn.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("CronJob still exists: %s", rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}

	return nil
}

func testAccCheckKubernetesCronJobV1Exists(n string, obj *batchv1.CronJob) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx := context.TODO()

		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}

		out, err := conn.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}

		*obj = *out
		return nil
	}
}

func testAccKubernetesCronJobV1Config_basic(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      "hashicorp" = "terraform"
    }
  }
  spec {
    concurrency_policy            = "Replace"
    failed_jobs_history_limit     = 5
    schedule                      = "1 0 * * *"
    timezone                      = "Etc/UTC"
    starting_deadline_seconds     = 10
    successful_jobs_history_limit = 10
    suspend                       = true
    job_template {
      metadata {
        annotations = {
          "cluster-autoscaler.kubernetes.io/safe-to-evict" = "false"
        }
      }
      spec {
        backoff_limit = 2
        template {
          metadata {
            annotations = {
              "controller.kubernetes.io/pod-deletion-cost" = 10000
            }
          }
          spec {
            container {
              name    = "hello"
              image   = "%s"
              command = ["echo", "'hello'"]
            }
          }
        }
      }
    }
  }
}`, name, imageName)
}

func testAccKubernetesCronJobV1Config_modified(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule = "1 0 * * *"
    job_template {
      metadata {}
      spec {
        parallelism = 2
        template {
          metadata {
            labels = {
              foo = "bar"
            }
          }
          spec {
            container {
              name    = "hello"
              image   = "%s"
              command = ["echo", "'hello'"]
            }
          }
        }
      }
    }
  }
}`, name, imageName)
}

func testAccKubernetesCronJobV1Config_extra(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule                      = "1 0 * * *"
    timezone                      = "Etc/UTC"
    concurrency_policy            = "Forbid"
    successful_jobs_history_limit = 10
    failed_jobs_history_limit     = 10
    starting_deadline_seconds     = 60
    job_template {
      metadata {}
      spec {
        backoff_limit = 2
        template {
          metadata {}
          spec {
            container {
              name    = "hello"
              image   = "%s"
              command = ["echo", "'hello'"]
            }
          }
        }
      }
    }
  }
}`, name, imageName)
}

func testAccKubernetesCronJobV1Config_extraModified(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule                      = "1 0 * * *"
    timezone                      = "Etc/UTC"
    concurrency_policy            = "Forbid"
    successful_jobs_history_limit = 2
    failed_jobs_history_limit     = 2
    starting_deadline_seconds     = 120
    job_template {
      metadata {}
      spec {
        backoff_limit = 3
        template {
          metadata {}
          spec {
            container {
              name    = "hello"
              image   = "%s"
              command = ["echo", "'hello'"]
            }
          }
        }
      }
    }
  }
}`, name, imageName)
}

func testAccCheckKubernetesCronJobV1ForceNew(old, new *batchv1.CronJob, wantNew bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if wantNew {
			if old.ObjectMeta.UID == new.ObjectMeta.UID {
				return fmt.Errorf("Expecting forced replacement")
			}
		} else {
			if old.ObjectMeta.UID != new.ObjectMeta.UID {
				return fmt.Errorf("Unexpected forced replacement")
			}
		}
		return nil
	}
}

func testAccKubernetesCronJobV1ConfigMinimal(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule = "*/1 * * * *"
    job_template {
      metadata {}
      spec {
        template {
          metadata {}
          spec {
            container {
              name    = "test"
              image   = "%s"
              command = ["sleep", "5"]
            }
            termination_grace_period_seconds = 1
          }
        }
      }
    }
  }
}
`, name, imageName)
}

func testAccKubernetesCronJobV1ConfigMinimalWithBackoffLimitPerIndex(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule = "*/1 * * * *"
    job_template {
      metadata {}
      spec {
        backoff_limit_per_index = 3
        max_failed_indexes      = 4
        completions             = 4
        completion_mode         = "Indexed"
        pod_failure_policy {
          rule {
            action = "FailJob"
            on_exit_codes {
              container_name = "test"
              operator       = "In"
              values         = [1, 2, 42]
            }
          }
          rule {
            action = "Ignore"
            on_pod_condition {
              status = "False"
              type   = "DisruptionTarget"
            }
          }
        }
        template {
          metadata {}
          spec {

            container {
              name    = "test"
              image   = "%s"
              command = ["sleep", "5"]
            }
            termination_grace_period_seconds = 1
          }
        }
      }
    }
  }
}
`, name, imageName)
}

func testAccKubernetesCronJobV1ConfigMinimalWithPodFailurePolicy(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule = "*/1 * * * *"
    job_template {
      metadata {}
      spec {
        pod_failure_policy {
          rule {
            action = "FailJob"
            on_exit_codes {
              container_name = "test"
              operator       = "In"
              values         = [1, 2, 42]
            }
          }
          rule {
            action = "Ignore"
            on_pod_condition {
              status = "False"
              type   = "DisruptionTarget"
            }
          }
        }
        template {
          metadata {}
          spec {

            container {
              name    = "test"
              image   = "%s"
              command = ["sleep", "5"]
            }
            termination_grace_period_seconds = 1
          }
        }
      }
    }
  }
}
`, name, imageName)
}

func testAccKubernetesCronJobV1ConfigMinimalWithJobTemplateNamespace(name, imageName string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = "%s"
  }
  spec {
    schedule = "*/1 * * * *"
    job_template {
      metadata {
        // The namespace field is just a stub and does not influence where the Pod will be created.
        // The Pod will be created within the same Namespace as the Cron Job resource.
        namespace = "fake" // Doesn't have to exist.
      }
      spec {
        template {
          metadata {}
          spec {
            container {
              name    = "test"
              image   = "%s"
              command = ["sleep", "1"]
            }
            termination_grace_period_seconds = 1
          }
        }
      }
    }
  }
}
`, name, imageName)
}

// Inserting an init container in front of a restartable sidecar must not give
// the new container the sidecar's restart_policy: containers match by name.
func TestAccKubernetesCronJobV1_insertInitContainer(t *testing.T) {
	var conf batchv1.CronJob
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_cron_job_v1.test"
	config := func(inserted string) string {
		return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    schedule = "0 0 1 1 *"
    suspend  = true
    job_template {
      metadata {}
      spec {
        template {
          metadata {}
          spec {
            init_container {
              name    = "a"
              image   = %[2]q
              command = ["true"]
            }
            %[3]s
            init_container {
              name           = "b"
              image          = %[2]q
              restart_policy = "Always"
              command        = ["sleep", "3600"]
            }
            container {
              name    = "main"
              image   = %[2]q
              command = ["true"]
            }
          }
        }
      }
    }
  }
}
`, name, kubetest.BusyboxImage, inserted)
	}
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{Config: config("")},
			{
				Config: config(fmt.Sprintf(`init_container {
              name    = "c"
              image   = %q
              command = ["true"]
            }`, kubetest.BusyboxImage)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesCronJobV1Exists(resourceName, &conf),
					func(*terraform.State) error {
						got := ""
						for _, c := range conf.Spec.JobTemplate.Spec.Template.Spec.InitContainers {
							policy := ""
							if c.RestartPolicy != nil {
								policy = string(*c.RestartPolicy)
							}
							got += c.Name + "=" + policy + ","
						}
						if got != "a=,c=,b=Always," {
							return fmt.Errorf("init containers: got %s, want a=,c=,b=Always,", got)
						}
						return nil
					},
				),
			},
		},
	})
}
