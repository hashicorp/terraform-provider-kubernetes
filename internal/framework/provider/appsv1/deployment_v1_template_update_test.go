// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package appsv1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	appsv1 "k8s.io/api/apps/v1"
)

// TestAccKubernetesDeploymentV1_templateUpdatesInPlace changes pod template
// fields that must update the Deployment in place: inserting an init container
// does not move restart_policy onto its neighbour (#3049), an ephemeral volume
// can become an emptyDir (#2917), and scheduling gates and image pull secrets
// can be removed with [].
func TestAccKubernetesDeploymentV1_templateUpdatesInPlace(t *testing.T) {
	var before, after appsv1.Deployment
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_deployment_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesDeploymentV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesDeploymentV1Config_templateUpdates(name, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesDeploymentV1Exists(resourceName, &before),
					testAccCheckDeploymentTemplate(&before, "a=,b=Always", "ephemeral", 1, 1),
				),
			},
			{
				Config: testAccKubernetesDeploymentV1Config_templateUpdates(name, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesDeploymentV1Exists(resourceName, &after),
					testAccCheckDeploymentTemplate(&after, "c=,a=,b=Always", "emptyDir", 0, 0),
					func(*terraform.State) error {
						if before.UID != after.UID {
							return fmt.Errorf("Deployment replaced: UID %s became %s", before.UID, after.UID)
						}
						return nil
					},
				),
			},
		},
	})
}

func testAccCheckDeploymentTemplate(obj *appsv1.Deployment, initContainers, volume string, gates, pullSecrets int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		spec := obj.Spec.Template.Spec
		got := ""
		for i, c := range spec.InitContainers {
			if i > 0 {
				got += ","
			}
			policy := ""
			if c.RestartPolicy != nil {
				policy = string(*c.RestartPolicy)
			}
			got += c.Name + "=" + policy
		}
		if got != initContainers {
			return fmt.Errorf("init containers: got %s, want %s", got, initContainers)
		}
		if source := spec.Volumes[0].VolumeSource; (volume == "ephemeral") != (source.Ephemeral != nil) || (volume == "emptyDir") != (source.EmptyDir != nil) {
			return fmt.Errorf("volume source: want %s, got %+v", volume, source)
		}
		if len(spec.SchedulingGates) != gates || len(spec.ImagePullSecrets) != pullSecrets {
			return fmt.Errorf("got %d scheduling gates and %d image pull secrets, want %d and %d", len(spec.SchedulingGates), len(spec.ImagePullSecrets), gates, pullSecrets)
		}
		return nil
	}
}

func testAccKubernetesDeploymentV1Config_templateUpdates(name string, updated bool) string {
	initC, volume, gates, secrets := "", `ephemeral {
            volume_claim_template {
              spec {
                access_modes = ["ReadWriteOnce"]
                resources { requests = { storage = "1Gi" } }
              }
            }
          }`, `[{ name = "example.com/hold" }]`, `[{ name = "registry-credentials" }]`
	if updated {
		initC = fmt.Sprintf(`init_container {
          name    = "c"
          image   = %q
          command = ["true"]
        }`, kubetest.BusyboxImage)
		volume, gates, secrets = `empty_dir { medium = "Memory" }`, "[]", "[]"
	}
	return fmt.Sprintf(`resource "kubernetes_deployment_v1" "test" {
  metadata {
    name = %[1]q
  }
  wait_for_rollout = false
  spec {
    replicas = 0
    selector {
      match_labels = { app = %[1]q }
    }
    template {
      metadata {
        labels = { app = %[1]q }
      }
      spec {
        scheduling_gates   = %[5]s
        image_pull_secrets = %[6]s
        %[3]s
        init_container {
          name    = "a"
          image   = %[2]q
          command = ["true"]
        }
        init_container {
          name           = "b"
          image          = %[2]q
          restart_policy = "Always"
          command        = ["sleep", "3600"]
        }
        container {
          name    = "main"
          image   = %[2]q
          command = ["sleep", "3600"]
          volume_mount {
            name       = "scratch"
            mount_path = "/scratch"
          }
        }
        volume {
          name = "scratch"
          %[4]s
        }
      }
    }
  }
}
`, name, kubetest.BusyboxImage, initC, volume, gates, secrets)
}
