// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package manifestv2_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// One trigger creates a Job from a manifest and waits for a condition, and a
// Pod from YAML and waits for a field. An object that shows a failure fails
// the action at once.
func TestAccKubernetesManifestCreateAction_basic(t *testing.T) {
	name := randomName()
	t.Cleanup(func() {
		// The action leaves what it creates; a Pod has no time to live.
		if conn, err := kubetest.Clientset(); err == nil {
			_ = conn.CoreV1().Pods("default").DeleteCollection(context.Background(), metav1.DeleteOptions{}, metav1.ListOptions{LabelSelector: "test=" + name})
		}
	})
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		TerraformVersionChecks:   kubetest.ActionsSupported,
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccManifestCreateConfig(name, "true"),
				Check:  testAccCheckManifestCreated(name),
			},
			{
				Config:      testAccManifestCreateConfig(name, "false"),
				ExpectError: regexp.MustCompile(`reports\s+a\s+failure:\s+status.phase\s+is\s+"Failed"`),
			},
		},
	})
}

// testAccManifestCreateConfig creates the Job and the Pod when the trigger
// resource is created or its input changes. command is what the Pod runs.
func testAccManifestCreateConfig(name, command string) string {
	return fmt.Sprintf(`resource "terraform_data" "trigger" {
  input = %[2]q
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.kubernetes_manifest_create.job, action.kubernetes_manifest_create.pod]
    }
  }
}

action "kubernetes_manifest_create" "job" {
  config {
    manifest = {
      apiVersion = "batch/v1"
      kind       = "Job"
      metadata = {
        generateName = "%[1]s-"
        labels = {
          test = %[1]q
        }
      }
      spec = {
        ttlSecondsAfterFinished = 120
        template = {
          spec = {
            restartPolicy = "Never"
            containers = [{
              name    = "main"
              image   = %[3]q
              command = ["true"]
            }]
          }
        }
      }
    }
    wait {
      condition {
        type = "Complete"
      }
    }
    failure {
      condition {
        type = "Failed"
      }
    }
    timeout = "5m"
  }
}

action "kubernetes_manifest_create" "pod" {
  config {
    yaml_body = <<-EOT
      apiVersion: v1
      kind: Pod
      metadata:
        generateName: %[1]s-
        labels:
          test: %[1]s
      spec:
        restartPolicy: Never
        containers:
          - name: main
            image: %[3]s
            command: ["%[2]s"]
    EOT
    wait {
      fields = {
        "status.phase" = "^Succeeded$"
      }
    }
    failure {
      fields = {
        "status.phase" = "^Failed$"
      }
    }
  }
}
`, name, command, kubetest.BusyboxImage)
}

// testAccCheckManifestCreated finds the completed Job and the succeeded Pod.
func testAccCheckManifestCreated(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx, selector := context.Background(), metav1.ListOptions{LabelSelector: "test=" + name}
		jobs, err := conn.BatchV1().Jobs("default").List(ctx, selector)
		if err != nil {
			return err
		}
		complete := 0
		for _, job := range jobs.Items {
			for _, condition := range job.Status.Conditions {
				if condition.Type == batchv1.JobComplete && condition.Status == corev1.ConditionTrue {
					complete++
				}
			}
		}
		pods, err := conn.CoreV1().Pods("default").List(ctx, selector)
		if err != nil {
			return err
		}
		succeeded := 0
		for _, pod := range pods.Items {
			if len(pod.OwnerReferences) == 0 && pod.Status.Phase == corev1.PodSucceeded {
				succeeded++
			}
		}
		if complete != 1 || succeeded != 1 {
			return fmt.Errorf("complete Jobs: %d, succeeded Pods: %d, want one of each", complete, succeeded)
		}
		return nil
	}
}
