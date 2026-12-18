// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Kubernetes lets every argument change except the volume source, the volume
// mode and a node affinity that is set: those replace the volume.
func TestAccKubernetesPersistentVolumeV1_updateAndReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_v1.test"
	var created, updated, replaced k8stypes.UID
	affinity := func(zone string) string {
		return fmt.Sprintf(`mount_options = ["noatime"]
    node_affinity {
      required {
        node_selector_term {
          match_expressions {
            key      = "topology.kubernetes.io/zone"
            operator = "In"
            values   = [%q]
          }
        }
      }
    }`, zone)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{
				Config: testAccPersistentVolumeV1Config(name, "1Gi", `["ReadWriteOnce"]`, "Retain", "first", "/tmp/first", ""),
				Check:  testAccPersistentVolumeUID(name, &created),
			},
			{
				Config: testAccPersistentVolumeV1Config(name, "2Gi", `["ReadWriteOnce", "ReadOnlyMany"]`, "Recycle", "second", "/tmp/first", affinity("a")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &updated),
					testAccUIDsEqual(&created, &updated, true),
					resource.TestCheckResourceAttr(resourceName, "spec.0.capacity.storage", "2Gi"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.access_modes.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.persistent_volume_reclaim_policy", "Recycle"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.storage_class_name", "second"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.mount_options.0", "noatime"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.node_affinity.0.required.0.node_selector_term.0.match_expressions.0.values.0", "a"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    resourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				// An equal quantity in another spelling is no change.
				Config:           testAccPersistentVolumeV1Config(name, "2048Mi", `["ReadWriteOnce", "ReadOnlyMany"]`, "Recycle", "second", "/tmp/first", affinity("a")),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: testAccPersistentVolumeV1Config(name, "2Gi", `["ReadWriteOnce", "ReadOnlyMany"]`, "Recycle", "second", "/tmp/first", affinity("b")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &replaced),
					testAccUIDsEqual(&updated, &replaced, false),
				),
			},
			{
				Config: testAccPersistentVolumeV1Config(name, "2Gi", `["ReadWriteOnce", "ReadOnlyMany"]`, "Recycle", "second", "/tmp/second", affinity("b")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "spec.0.persistent_volume_source.0.host_path.0.path", "/tmp/second"),
			},
		},
	})
}

// A node affinity that the configuration omits is not managed: one set
// outside Terraform, as a CSI driver does, plans no change. Configuring the
// same one, with its values in another order, records it in place; a
// different one replaces the volume, since Kubernetes cannot change it.
func TestAccKubernetesPersistentVolumeV1_nodeAffinityNotConfigured(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_v1.test"
	var created, adopted, replaced k8stypes.UID
	config := testAccPersistentVolumeV1Config(name, "1Gi", `["ReadWriteOnce"]`, "Retain", "", "/tmp/data", "")
	withAffinity := func(values string) string {
		return testAccPersistentVolumeV1Config(name, "1Gi", `["ReadWriteOnce"]`, "Retain", "", "/tmp/data", fmt.Sprintf(`node_affinity {
      required {
        node_selector_term {
          match_expressions {
            key      = "kubernetes.io/os"
            operator = "In"
            values   = %s
          }
        }
      }
    }`, values))
	}
	setNodeAffinity := func() {
		conn, err := kubetest.Clientset()
		if err != nil {
			t.Fatal(err)
		}
		patch := `{"spec":{"nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/os","operator":"In","values":["windows","linux"]}]}]}}}}`
		if _, err := conn.CoreV1().PersistentVolumes().Patch(context.Background(), name, k8stypes.MergePatchType, []byte(patch), metav1.PatchOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig:        setNodeAffinity,
				Config:           config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &created),
					resource.TestCheckResourceAttr(resourceName, "spec.0.node_affinity.#", "0"),
				),
			},
			{
				// Planned only: the volume's own affinity differs, so it would be replaced.
				Config:             withAffinity(`["windows"]`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
			},
			{
				Config: withAffinity(`["linux", "windows"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &adopted),
					testAccUIDsEqual(&created, &adopted, true),
				),
			},
			{
				Config: withAffinity(`["windows"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &replaced),
					testAccUIDsEqual(&created, &replaced, false),
				),
			},
		},
	})
}

// A value that is not known while planning never replaces the volume: the
// plan is an update, an apply that would need the replacement fails without
// changing the volume, and the next plan, which knows the value, replaces it.
func TestAccKubernetesPersistentVolumeV1_unknownNeverReplaces(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_v1.test"
	var created, kept, replaced k8stypes.UID
	config := func(path, label string) string {
		return fmt.Sprintf(`resource "terraform_data" "path" {
  input = %[2]q
}

resource "kubernetes_persistent_volume_v1" "test" {
  metadata {
    name = %[1]q
    labels = {
      revision = %[3]q
    }
  }
  spec {
    capacity = {
      storage = "1Gi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    persistent_volume_source {
      host_path {
        path = terraform_data.path.output
      }
    }
  }
}
`, name, path, label)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config("/tmp/first", "one"),
				Check:  testAccPersistentVolumeUID(name, &created),
			},
			{
				Config:      config("/tmp/second", "one"),
				ExpectError: regexp.MustCompile(`inconsistent final plan`),
			},
			{
				// The path is now known, and differs from the volume's.
				Config: config("/tmp/second", "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &replaced),
					testAccUIDsEqual(&created, &replaced, false),
				),
			},
			{
				// An unknown path that turns out unchanged keeps the volume.
				Config: config("/tmp/second", "two"),
				Taint:  []string{"terraform_data.path"},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeUID(name, &kept),
					testAccUIDsEqual(&replaced, &kept, true),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.revision", "two"),
				),
			},
		},
	})
}

// Kubernetes takes a claim reference without the claim's UID and then treats
// a bound claim as lost. Writing down the claim that already holds the volume,
// from state that predates the binding, must leave the pair bound.
func TestAccKubernetesPersistentVolumeV1_claimRefOfBoundClaim(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	config := func(claimRef string) string {
		return fmt.Sprintf(`resource "kubernetes_persistent_volume_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    capacity = {
      storage = "1Gi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    %[2]s
    persistent_volume_source {
      host_path {
        path = "/tmp/%[1]s"
      }
    }
  }
}

resource "kubernetes_persistent_volume_claim_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    volume_name        = kubernetes_persistent_volume_v1.test.metadata[0].name
    resources {
      requests = {
        storage = "1Gi"
      }
    }
  }
}
`, name, claimRef)
	}
	stillBound := func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		// The volume controller reacts within its sync period.
		time.Sleep(10 * time.Second)
		claim, err := conn.CoreV1().PersistentVolumeClaims("default").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		volume, err := conn.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if claim.Status.Phase != "Bound" || volume.Spec.ClaimRef == nil || volume.Spec.ClaimRef.UID != claim.UID {
			return fmt.Errorf("the pair is no longer bound: claim phase %s, volume claimRef %+v", claim.Status.Phase, volume.Spec.ClaimRef)
		}
		return nil
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{Config: config("")},
			{
				Config: config(fmt.Sprintf(`claim_ref = {
      name = %q
    }`, name)),
				Check: stillBound,
			},
		},
	})
}

func testAccPersistentVolumeV1Config(name, capacity, accessModes, reclaimPolicy, storageClass, path, extra string) string {
	return fmt.Sprintf(`resource "kubernetes_persistent_volume_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    capacity = {
      storage = %[2]q
    }
    access_modes                     = %[3]s
    persistent_volume_reclaim_policy = %[4]q
    storage_class_name               = %[5]q
    %[7]s
    persistent_volume_source {
      host_path {
        path = %[6]q
      }
    }
  }
}
`, name, capacity, accessModes, reclaimPolicy, storageClass, path, extra)
}

func testAccPersistentVolumeUID(name string, uid *k8stypes.UID) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		volume, err := conn.CoreV1().PersistentVolumes().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*uid = volume.UID
		return nil
	}
}

// testAccUIDsEqual checks that an object was kept (same) or replaced.
func testAccUIDsEqual(before, after *k8stypes.UID, same bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if (*before == *after) != same {
			return fmt.Errorf("UID was %s and is %s, expected same object: %t", *before, *after, same)
		}
		return nil
	}
}
