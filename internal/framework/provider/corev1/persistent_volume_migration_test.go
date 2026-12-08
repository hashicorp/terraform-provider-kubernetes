// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// The last release that serves both resources from SDKv2.
const persistentVolumeSDKv2Release = "3.5.0"

// State written by the SDKv2 resources plans no change and keeps the volumes
// and the claim, from the state a 3.x refresh wrote and from the state a 3.x
// apply left, before any refresh.
func TestAccKubernetesPersistentVolumeV1_upgradeFromSDKv2(t *testing.T) {
	for name, refreshed := range map[string]bool{"refreshed": true, "withoutRefresh": false} {
		t.Run(name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-test")
			var before, after persistentVolumeUIDs
			released := resource.TestStep{
				ExternalProviders: kubetest.ReleasedProvider(persistentVolumeSDKv2Release),
				Config:            testAccPersistentVolumeMigrationConfig(name, "_v1", false),
				Check:             testAccPersistentVolumeUIDs(name, &before),
			}
			steps := []resource.TestStep{released}
			test := resource.TestCase{
				PreCheck:     func() { kubetest.PreCheck(t) },
				CheckDestroy: testAccCheckPersistentVolumesDestroyed,
			}
			if refreshed {
				// A second 3.x run records the claim reference of the bound volume.
				again := released
				again.Check = resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.test", "spec.0.claim_ref.0.name", name)
				steps = append(steps, again)
			} else {
				test.AdditionalCLIOptions = &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}}
			}
			test.Steps = append(steps, resource.TestStep{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   testAccPersistentVolumeMigrationConfig(name, "_v1", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUIDs(name, &after),
					testAccPersistentVolumeUIDsEqual(&before, &after),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.reserved", "spec.0.claim_ref.name", name+"-reserved"),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.reserved", "spec.0.claim_ref.namespace", "default"),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.test", "spec.0.node_affinity.0.required.0.node_selector_term.0.match_expressions.0.key", "kubernetes.io/os"),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_claim_v1.test", "spec.0.volume_name", name),
				),
			})
			resource.ParallelTest(t, test)
		})
	}
}

// A moved block takes state of the deprecated types, which stay on SDKv2, to
// the versioned types without touching the objects.
func TestAccKubernetesPersistentVolumeV1_moveFromDeprecatedType(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	var before, after persistentVolumeUIDs
	moved := `
moved {
  from = kubernetes_persistent_volume.test
  to   = kubernetes_persistent_volume_v1.test
}

moved {
  from = kubernetes_persistent_volume.reserved
  to   = kubernetes_persistent_volume_v1.reserved
}

moved {
  from = kubernetes_persistent_volume_claim.test
  to   = kubernetes_persistent_volume_claim_v1.test
}
`
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:               func() { kubetest.PreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:           testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				ExternalProviders: kubetest.ReleasedProvider(persistentVolumeSDKv2Release),
				Config:            testAccPersistentVolumeMigrationConfig(name, "", false),
				Check:             testAccPersistentVolumeUIDs(name, &before),
			},
			{
				ProtoV6ProviderFactories: kubetest.ProviderFactories,
				Config:                   testAccPersistentVolumeMigrationConfig(name, "_v1", true) + moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("kubernetes_persistent_volume_v1.test", plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction("kubernetes_persistent_volume_v1.reserved", plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction("kubernetes_persistent_volume_claim_v1.test", plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUIDs(name, &after),
					testAccPersistentVolumeUIDsEqual(&before, &after),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.test", "spec.0.claim_ref.name", name),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_v1.reserved", "spec.0.claim_ref.name", name+"-reserved"),
					resource.TestCheckResourceAttr("kubernetes_persistent_volume_claim_v1.test", "wait_until_bound", "true"),
				),
			},
		},
	})
}

// Terraform deletes an object before creating its replacement. A plan that
// replaces a volume or claim with one Kubernetes does not accept, or with a
// name another object holds, is refused, and both objects are kept.
func TestAccKubernetesPersistentVolumeV1_replacementKubernetesRejects(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	var before, after persistentVolumeUIDs
	// object names the volume and the claim under test; a change of revision
	// leaves their labels unknown while planning.
	config := func(object, path, storageClass, revision string) string {
		return fmt.Sprintf(`resource "terraform_data" "revision" {
  input = %[5]q
}

resource "kubernetes_persistent_volume_v1" "test" {
  metadata {
    name = %[4]q
    labels = {
      revision = terraform_data.revision.output
    }
  }
  spec {
    capacity = {
      storage = "1Gi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[3]q
    persistent_volume_source {
      host_path {
        path = %[2]q
      }
    }
  }
}

resource "kubernetes_persistent_volume_v1" "reserved" {
  metadata {
    name = "%[1]s-reserved"
  }
  spec {
    capacity = {
      storage = "1Gi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = "%[1]s-reserved"
    persistent_volume_source {
      host_path {
        path = "/tmp/reserved"
      }
    }
  }
}

resource "kubernetes_persistent_volume_claim_v1" "test" {
  metadata {
    name = %[4]q
    labels = {
      revision = terraform_data.revision.output
    }
  }
  wait_until_bound = false
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[3]q
    resources {
      requests = {
        storage = "1Gi"
      }
    }
    selector {
      match_labels = {
        path = "none"
      }
    }
  }
}

resource "kubernetes_persistent_volume_claim_v1" "reserved" {
  metadata {
    name = "%[1]s-reserved"
  }
  wait_until_bound = false
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = "%[1]s-reserved"
    resources {
      requests = {
        storage = "1Gi"
      }
    }
    selector {
      match_labels = {
        path = "none"
      }
    }
  }
}
`, name, path, storageClass, object, revision)
	}
	// Both the volume and the claim are refused for the name that is taken.
	bothTaken := regexp.MustCompile(`(?s)volume\s+named.*claim\s+named|claim\s+named.*volume\s+named`)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(name, "/tmp/first", name, "one"),
				Check:  testAccPersistentVolumeUIDs(name, &before),
			},
			{
				// The path and the class replace the volume and the claim; the class is not a valid name.
				Config:      config(name, "/tmp/second", "Not_A_Valid_Class", "one"),
				ExpectError: regexp.MustCompile(`Kubernetes rejects the replacement`),
			},
			{
				// The new names are held by the other volume and claim; deleting these does not free them.
				Config:      config(name+"-reserved", "/tmp/first", name, "one"),
				ExpectError: bothTaken,
			},
			{
				// The same with part of the new objects not known until apply.
				Config:      config(name+"-reserved", "/tmp/first", name, "two"),
				ExpectError: bothTaken,
			},
			{
				Config:           config(name, "/tmp/first", name, "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUIDs(name, &after),
					testAccPersistentVolumeUIDsEqual(&before, &after),
				),
			},
		},
	})
}

// testAccPersistentVolumeMigrationConfig is a volume bound by a claim and a
// volume reserved for a claim that does not exist. suffix selects the
// deprecated ("") or versioned ("_v1") types, and object the claim_ref syntax
// of the Framework resource.
func testAccPersistentVolumeMigrationConfig(name, suffix string, object bool) string {
	claimRef := "claim_ref {"
	if object {
		claimRef = "claim_ref = {"
	}
	return fmt.Sprintf(`resource "kubernetes_persistent_volume%[2]s" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    capacity = {
      storage = "2048Mi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    mount_options      = ["noatime"]
    persistent_volume_source {
      host_path {
        path = "/tmp/%[1]s"
      }
    }
    node_affinity {
      required {
        node_selector_term {
          match_expressions {
            key      = "kubernetes.io/os"
            operator = "In"
            values   = ["linux"]
          }
        }
      }
    }
  }
}

resource "kubernetes_persistent_volume%[2]s" "reserved" {
  metadata {
    name = "%[1]s-reserved"
  }
  spec {
    capacity = {
      storage = "1Gi"
    }
    access_modes = ["ReadWriteMany"]
    %[3]s
      name = "%[1]s-reserved"
    }
    persistent_volume_source {
      nfs {
        server = "10.0.0.10"
        path   = "/exports"
      }
    }
  }
}

resource "kubernetes_persistent_volume_claim%[2]s" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    volume_name        = kubernetes_persistent_volume%[2]s.test.metadata[0].name
    resources {
      requests = {
        storage = "1024Mi"
      }
    }
  }
}
`, name, suffix, claimRef)
}

// persistentVolumeUIDs holds the UIDs of the objects of
// testAccPersistentVolumeMigrationConfig.
type persistentVolumeUIDs struct {
	volume, reserved, claim k8stypes.UID
}

func testAccPersistentVolumeUIDs(name string, uids *persistentVolumeUIDs) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		volume, err := conn.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		reserved, err := conn.CoreV1().PersistentVolumes().Get(ctx, name+"-reserved", metav1.GetOptions{})
		if err != nil {
			return err
		}
		claim, err := conn.CoreV1().PersistentVolumeClaims("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*uids = persistentVolumeUIDs{volume: volume.UID, reserved: reserved.UID, claim: claim.UID}
		return nil
	}
}

func testAccPersistentVolumeUIDsEqual(before, after *persistentVolumeUIDs) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if *before != *after {
			return fmt.Errorf("objects were replaced: UIDs were %+v and are %+v", *before, *after)
		}
		return nil
	}
}

func testAccCheckPersistentVolumesDestroyed(s *terraform.State) error {
	conn, err := kubetest.Clientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, rs := range s.RootModule().Resources {
		switch rs.Type {
		case "kubernetes_persistent_volume_v1", "kubernetes_persistent_volume":
			_, err = conn.CoreV1().PersistentVolumes().Get(ctx, rs.Primary.ID, metav1.GetOptions{})
		case "kubernetes_persistent_volume_claim_v1", "kubernetes_persistent_volume_claim":
			_, err = conn.CoreV1().PersistentVolumeClaims(rs.Primary.Attributes["metadata.0.namespace"]).Get(ctx, rs.Primary.Attributes["metadata.0.name"], metav1.GetOptions{})
		default:
			continue
		}
		if err == nil {
			return fmt.Errorf("%s %s still exists", rs.Type, rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
