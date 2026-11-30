// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	k8sbatchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Creating a CronJob runs one Job from its template and one from a manifest,
// and waits for both. A Job that fails makes the action fail.
func TestAccKubernetesJobRunAction_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		TerraformVersionChecks:   kubetest.ActionsSupported,
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesCronJobV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccJobRunConfig(name, ""),
				Check:  testAccCheckJobsCompleted(name),
			},
			{
				Config:      testAccJobRunConfig(name, testAccJobRunFailingConfig(name)),
				ExpectError: regexp.MustCompile(`did\s+not\s+complete:\s+the\s+Job\s+failed`),
			},
		},
	})
}

func testAccJobRunConfig(name, extra string) string {
	return fmt.Sprintf(`resource "kubernetes_cron_job_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    schedule = "0 0 1 1 *"
    suspend  = true
    job_template {
      metadata {
        labels = {
          source = "cron-job"
        }
      }
      spec {
        ttl_seconds_after_finished = 120
        template {
          metadata {}
          spec {
            restart_policy = "Never"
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
  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.kubernetes_job_run.cron_job, action.kubernetes_job_run.manifest]
    }
  }
}

action "kubernetes_job_run" "cron_job" {
  config {
    cron_job = kubernetes_cron_job_v1.test.metadata[0].name
  }
}

action "kubernetes_job_run" "manifest" {
  config {
    timeout = "5m"
    manifest = {
      apiVersion = "batch/v1"
      kind       = "Job"
      metadata = {
        generateName = "%[1]s-"
        labels = {
          source = "manifest"
        }
      }
      spec = {
        ttlSecondsAfterFinished = 120
        template = {
          spec = {
            restartPolicy = "Never"
            containers = [{
              name    = "main"
              image   = %[2]q
              command = ["true"]
            }]
          }
        }
      }
    }
  }
}
%[3]s`, name, kubetest.BusyboxImage, extra)
}

func testAccJobRunFailingConfig(name string) string {
	return fmt.Sprintf(`
resource "terraform_data" "failing" {
  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.kubernetes_job_run.failing]
    }
  }
}

action "kubernetes_job_run" "failing" {
  config {
    manifest = {
      apiVersion = "batch/v1"
      kind       = "Job"
      metadata = {
        generateName = "%[1]s-failing-"
      }
      spec = {
        backoffLimit            = 0
        ttlSecondsAfterFinished = 120
        template = {
          spec = {
            restartPolicy = "Never"
            containers = [{
              name    = "main"
              image   = %[2]q
              command = ["false"]
            }]
          }
        }
      }
    }
  }
}
`, name, kubetest.BusyboxImage)
}

// testAccCheckJobsCompleted finds one completed Job from each source.
func testAccCheckJobsCompleted(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		jobs, err := conn.BatchV1().Jobs("default").List(context.Background(), metav1.ListOptions{})
		if err != nil {
			return err
		}
		completed := map[string]int{}
		for _, job := range jobs.Items {
			owned := len(job.OwnerReferences) == 1 && job.OwnerReferences[0].Name == name
			if job.GenerateName != name+"-" || owned != (job.Labels["source"] == "cron-job") {
				continue
			}
			for _, condition := range job.Status.Conditions {
				if condition.Type == k8sbatchv1.JobComplete && condition.Status == corev1.ConditionTrue {
					completed[job.Labels["source"]]++
				}
			}
		}
		if completed["cron-job"] != 1 || completed["manifest"] != 1 {
			return fmt.Errorf("completed Jobs by source: %v", completed)
		}
		return nil
	}
}
