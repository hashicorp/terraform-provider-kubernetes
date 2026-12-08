// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Cordoning a node makes it unschedulable and leaves its pods. Draining it,
// selected by label, evicts them, and uncordoning makes it schedulable again.
// The test empties a node, so it runs only against the node that
// TF_ACC_KUBERNETES_DRAIN_NODE names.
func TestAccKubernetesNodeActions_cordonDrainUncordon(t *testing.T) {
	node := os.Getenv("TF_ACC_KUBERNETES_DRAIN_NODE")
	if node == "" {
		t.Skip("TF_ACC_KUBERNETES_DRAIN_NODE must name a node this test may empty")
	}
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	t.Cleanup(func() {
		// A failed run must not leave the node unschedulable.
		if conn, err := kubetest.Clientset(); err == nil {
			_, _ = conn.CoreV1().Nodes().Patch(context.Background(), node, k8stypes.MergePatchType, []byte(`{"spec":{"unschedulable":null}}`), metav1.PatchOptions{})
		}
	})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		TerraformVersionChecks:   kubetest.ActionsSupported,
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckNodeUnschedulable(node, false),
		Steps: []resource.TestStep{
			{
				Config: testAccNodeDrainConfig(node, name, "kubernetes_node_cordon", fmt.Sprintf("name = %q", node)),
				Check:  resource.ComposeAggregateTestCheckFunc(testAccCheckNodeUnschedulable(node, true), testAccCheckPodsOnNode(node, name, 1)),
			},
			{
				Config: testAccNodeDrainConfig(node, name, "kubernetes_node_drain", fmt.Sprintf("label_selector = %q", "kubernetes.io/hostname="+node)),
				Check:  resource.ComposeAggregateTestCheckFunc(testAccCheckNodeUnschedulable(node, true), testAccCheckPodsOnNode(node, name, 0)),
			},
			{
				Config: testAccNodeDrainConfig(node, name, "kubernetes_node_uncordon", fmt.Sprintf("name = %q", node)),
				Check:  testAccCheckNodeUnschedulable(node, false),
			},
		},
	})
}

// testAccNodeDrainConfig runs a pod on the node, then invokes the action on
// the node that target selects.
func testAccNodeDrainConfig(node, name, action, target string) string {
	return fmt.Sprintf(`resource "kubernetes_deployment_v1" "test" {
  metadata {
    name = %[2]q
  }
  spec {
    replicas = 1
    selector {
      match_labels = {
        app = %[2]q
      }
    }
    template {
      metadata {
        labels = {
          app = %[2]q
        }
      }
      spec {
        termination_grace_period_seconds = 1
        node_selector = {
          "kubernetes.io/hostname" = %[1]q
        }
        container {
          name    = "main"
          image   = %[4]q
          command = ["sleep", "300"]
        }
      }
    }
  }
}

resource "terraform_data" "maintenance" {
  input      = %[3]q
  depends_on = [kubernetes_deployment_v1.test]
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.%[3]s.test]
    }
  }
}

action %[3]q "test" {
  config {
    %[5]s
  }
}
`, node, name, action, kubetest.BusyboxImage, target)
}

func testAccCheckNodeUnschedulable(node string, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		live, err := conn.CoreV1().Nodes().Get(context.Background(), node, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if live.Spec.Unschedulable != want {
			return fmt.Errorf("node %s unschedulable: %t, want %t", node, live.Spec.Unschedulable, want)
		}
		return nil
	}
}

// testAccCheckPodsOnNode counts the pods of the test's Deployment on the node.
func testAccCheckPodsOnNode(node, name string, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		pods, err := conn.CoreV1().Pods("default").List(context.Background(), metav1.ListOptions{LabelSelector: "app=" + name, FieldSelector: "spec.nodeName=" + node})
		if err != nil {
			return err
		}
		if len(pods.Items) != want {
			return fmt.Errorf("%d pods of the test are on node %s, want %d", len(pods.Items), node, want)
		}
		return nil
	}
}
