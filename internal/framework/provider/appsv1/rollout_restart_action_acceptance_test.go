// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package appsv1_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// An update of a ConfigMap restarts the three workload kinds and waits for
// their rollouts. The restart is not reported as drift afterwards.
func TestAccKubernetesRolloutRestartAction_trigger(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	const deployment = "kubernetes_deployment_v1.test.metadata[0].name"
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		TerraformVersionChecks:   kubetest.ActionsSupported,
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckWorkloadsV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccRolloutRestartConfig(name, "one", deployment),
				Check:  testAccCheckWorkloadsRestarted(name, false),
			},
			{
				Config: testAccRolloutRestartConfig(name, "two", deployment),
				Check:  resource.ComposeAggregateTestCheckFunc(testAccCheckWorkloadsRestarted(name, true), testAccCheckRolloutsComplete(name)),
			},
			{
				Config:      testAccRolloutRestartConfig(name, "three", fmt.Sprintf("%q", name+"-missing")),
				ExpectError: regexp.MustCompile(`-missing\s+does\s+not\s+exist`),
			},
		},
	})
}

// testAccRolloutRestartConfig restarts the three workloads when the ConfigMap
// changes. deployment is the expression that names the Deployment.
func testAccRolloutRestartConfig(name, value, deployment string) string {
	return testAccWorkloadsV1Config(name, "", "") + fmt.Sprintf(`
resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = %[1]q
  }
  data = {
    value = %[2]q
  }
  lifecycle {
    action_trigger {
      events = [after_update]
      actions = [
        action.kubernetes_rollout_restart.deployment,
        action.kubernetes_rollout_restart.daemon_set,
        action.kubernetes_rollout_restart.stateful_set,
      ]
    }
  }
}

action "kubernetes_rollout_restart" "deployment" {
  config {
    kind = "Deployment"
    name = %[3]s
  }
}

action "kubernetes_rollout_restart" "daemon_set" {
  config {
    kind      = "DaemonSet"
    name      = kubernetes_daemon_set_v1.test.metadata[0].name
    namespace = "default"
    timeout   = "5m"
  }
}

action "kubernetes_rollout_restart" "stateful_set" {
  config {
    kind = "StatefulSet"
    name = kubernetes_stateful_set_v1.test.metadata[0].name
    wait = false
  }
}
`, name, value, deployment)
}

// testAccCheckWorkloadsRestarted checks whether the three workloads carry the
// restart annotation, and that the state never records it.
func testAccCheckWorkloadsRestarted(name string, restarted bool) resource.TestCheckFunc {
	live := func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx, apps := context.Background(), conn.AppsV1()
		deployment, err := apps.Deployments("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		daemonSet, err := apps.DaemonSets("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		statefulSet, err := apps.StatefulSets("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for kind, annotations := range map[string]map[string]string{
			"Deployment":  deployment.Spec.Template.Annotations,
			"DaemonSet":   daemonSet.Spec.Template.Annotations,
			"StatefulSet": statefulSet.Spec.Template.Annotations,
		} {
			if _, ok := annotations[restartedAtAnnotation]; ok != restarted {
				return fmt.Errorf("%s: restart annotation present: %t, want %t", kind, ok, restarted)
			}
		}
		return nil
	}
	checks := []resource.TestCheckFunc{live}
	for _, address := range workloadAddresses {
		checks = append(checks, resource.TestCheckNoResourceAttr(address, "spec.0.template.0.metadata.0.annotations."+restartedAtAnnotation))
	}
	return resource.ComposeAggregateTestCheckFunc(checks...)
}

// testAccCheckRolloutsComplete checks that the rollouts the action waited
// for, of the Deployment and the DaemonSet, are over.
func testAccCheckRolloutsComplete(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx, apps := context.Background(), conn.AppsV1()
		deployment, err := apps.Deployments("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		daemonSet, err := apps.DaemonSets("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if deployment.Status.UpdatedReplicas != 1 || deployment.Status.Replicas != 1 || deployment.Status.AvailableReplicas != 1 ||
			daemonSet.Status.UpdatedNumberScheduled != daemonSet.Status.DesiredNumberScheduled {
			return fmt.Errorf("rollouts not complete: deployment %+v, daemon set %+v", deployment.Status, daemonSet.Status)
		}
		return nil
	}
}
