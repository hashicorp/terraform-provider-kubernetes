// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// A larger storage request is patched in place, an equal quantity in another
// spelling plans nothing, and a smaller request replaces the claim.
func TestAccKubernetesPersistentVolumeClaimV1_requestsGrowAndShrink(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_claim_v1.test"
	var created, grown, replaced k8stypes.UID

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccPersistentVolumeClaimV1ConfigBound(name, "1Gi", true, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeClaimUID(name, &created),
					resource.TestCheckResourceAttr(resourceName, "spec.0.volume_name", name),
				),
			},
			{
				Config: testAccPersistentVolumeClaimV1ConfigBound(name, "2Gi", true, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// An omitted data source stays known, which the replacement dry run relies on.
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("data_source"), knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeClaimUID(name, &grown),
					testAccUIDsEqual(&created, &grown, true),
					resource.TestCheckResourceAttr(resourceName, "spec.0.resources.0.requests.storage", "2Gi"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// An equal quantity in another spelling, and the value Kubernetes
				// assigned to an omitted argument, are no change.
				Config:           testAccPersistentVolumeClaimV1ConfigBound(name, "2048Mi", true, `volume_mode = "Filesystem"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				// The volume stays released, so the new claim cannot bind.
				Config: testAccPersistentVolumeClaimV1ConfigBound(name, "1Gi", false, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeClaimUID(name, &replaced),
					testAccUIDsEqual(&grown, &replaced, false),
				),
			},
		},
	})
}

// "" on storage_class_name and volume_name means unset, as in 3.x: adding it
// to an existing claim must not replace the claim.
func TestAccKubernetesPersistentVolumeClaimV1_emptyStringsAreUnset(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	var created, kept k8stypes.UID
	config := func(extra string) string {
		return fmt.Sprintf(`resource "kubernetes_persistent_volume_claim_v1" "test" {
  metadata {
    name = %[1]q
  }
  wait_until_bound = false
  spec {
    access_modes = ["ReadWriteOnce"]
    %[2]s
    resources {
      requests = {
        storage = "1Gi"
      }
    }
    selector {
      match_labels = {
        volume = %[1]q
      }
    }
  }
}
`, name, extra)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(""),
				Check:  testAccPersistentVolumeClaimUID(name, &created),
			},
			{
				Config: config(`storage_class_name = ""
    volume_name        = ""`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeClaimUID(name, &kept),
					testAccUIDsEqual(&created, &kept, true),
				),
			},
		},
	})
}

// A new claim sends storage_class_name = "" so that it gets no class (#1379), a
// data_source_ref is copied to data_source by Kubernetes without a diff, a
// changed data source replaces the claim, and a data_source that Kubernetes
// would drop is refused.
func TestAccKubernetesPersistentVolumeClaimV1_dataSourceAndEmptyClass(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_claim_v1.test"
	var created, replaced k8stypes.UID
	config := func(source string) string {
		return fmt.Sprintf(`resource "kubernetes_persistent_volume_claim_v1" "test" {
  metadata {
    name = %[1]q
  }
  wait_until_bound = false
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = ""
    data_source_ref = {
      api_group = "example.com"
      kind      = "Populator"
      name      = %[2]q
    }
    resources {
      requests = {
        storage = "1Gi"
      }
    }
  }
}
`, name, source)
	}
	checkLive := func(source string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			conn, err := kubetest.Clientset()
			if err != nil {
				return err
			}
			claim, err := conn.CoreV1().PersistentVolumeClaims("default").Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != "" {
				return fmt.Errorf("storageClassName = %v, want \"\"", claim.Spec.StorageClassName)
			}
			if claim.Spec.DataSource == nil || claim.Spec.DataSource.Name != source {
				return fmt.Errorf("dataSource = %+v, want a copy of dataSourceRef %q", claim.Spec.DataSource, source)
			}
			return nil
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{
				// Kubernetes would drop this data_source and provision an empty volume.
				Config:      strings.Replace(config("seed"), "data_source_ref", "data_source", 1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Unsupported data_source`),
			},
			{
				Config:           config("seed"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkLive("seed"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.data_source.kind", "Populator"),
					testAccPersistentVolumeClaimUID(name, &created),
				),
				ConfigStateChecks: []statecheck.StateCheck{statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
					"api_version": knownvalue.StringExact("v1"),
					"kind":        knownvalue.StringExact("PersistentVolumeClaim"),
					"name":        knownvalue.StringExact(name),
					"namespace":   knownvalue.StringExact("default"),
				})},
			},
			{
				Config: config("other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkLive("other"),
					testAccPersistentVolumeClaimUID(name, &replaced),
					testAccUIDsEqual(&created, &replaced, false),
				),
			},
		},
	})
}

// A changed selector replaces the claim even when the request is not known
// until apply, and a claim cannot drop its storage request or set it to zero.
func TestAccKubernetesPersistentVolumeClaimV1_immutableArguments(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_claim_v1.test"
	config := func(size, label, requests string) string {
		return fmt.Sprintf(`resource "terraform_data" "size" {
  input = %[2]q
}

resource "kubernetes_persistent_volume_claim_v1" "test" {
  metadata {
    name = %[1]q
  }
  wait_until_bound = false
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = %[1]q
    resources {
      %[4]s
    }
    selector {
      match_labels = {
        volume = %[3]q
      }
    }
  }
}
`, name, size, label, requests)
	}
	requests := `requests = {
        storage = terraform_data.size.output
      }`

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{Config: config("1Gi", "first", requests)},
			{
				Config: config("2Gi", "second", requests),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "spec.0.selector.0.match_labels.volume", "second"),
			},
			{
				Config: config("2Gi", "second", `requests = {
        storage             = "2Gi"
        "example.com/units" = "many"
      }`),
				ExpectError: regexp.MustCompile(`must be a\s+Kubernetes quantity`),
			},
			{
				Config:      config("2Gi", "second", ""),
				ExpectError: regexp.MustCompile(`Missing storage request`),
			},
			{
				Config: config("2Gi", "second", `requests = {
        storage = "0"
      }`),
				ExpectError: regexp.MustCompile(`Invalid storage request`),
			},
			{
				// Another request that is not known until apply hides neither.
				Config: config("3Gi", "third", `requests = {
        storage             = "0"
        "example.com/units" = terraform_data.size.output
      }`),
				ExpectError: regexp.MustCompile(`Invalid storage request`),
			},
			{
				Config: config("3Gi", "third", `requests = {
        "example.com/units" = terraform_data.size.output
      }`),
				ExpectError: regexp.MustCompile(`Missing storage request`),
			},
		},
	})
}

// State holds "" for volume_name until a refresh records the volume that
// bound the claim. Writing that volume down without a refresh is no reason to
// replace the claim; naming another volume is.
func TestAccKubernetesPersistentVolumeClaimV1_assignedAfterCreate(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_persistent_volume_claim_v1.test"
	var created, kept k8stypes.UID
	config := func(volumeName string) string {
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
  wait_until_bound = false
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = kubernetes_persistent_volume_v1.test.spec[0].storage_class_name
    volume_name        = %[2]q
    resources {
      requests = {
        storage = "1Gi"
      }
    }
  }
}
`, name, volumeName)
	}
	waitUntilBound := func() {
		conn, err := kubetest.Clientset()
		if err != nil {
			t.Fatal(err)
		}
		for range 30 {
			claim, err := conn.CoreV1().PersistentVolumeClaims("default").Get(context.Background(), name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if claim.Spec.VolumeName == name {
				return
			}
			time.Sleep(time.Second)
		}
		t.Fatal("the claim was not bound to the volume")
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { kubetest.PreCheck(t) },
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		CheckDestroy:             testAccCheckPersistentVolumesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(""),
				Check:  testAccPersistentVolumeClaimUID(name, &created),
			},
			{
				PreConfig:          waitUntilBound,
				Config:             config("another-volume"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)},
				},
			},
			{
				Config: config(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccPersistentVolumeClaimUID(name, &kept),
					testAccUIDsEqual(&created, &kept, true),
				),
			},
		},
	})
}

// testAccPersistentVolumeClaimV1ConfigBound is a claim bound to a volume of a
// class that allows expansion, which Kubernetes requires to change a request.
func testAccPersistentVolumeClaimV1ConfigBound(name, storage string, wait bool, extra string) string {
	return fmt.Sprintf(`resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }
  storage_provisioner    = "kubernetes.io/no-provisioner"
  allow_volume_expansion = true
}

resource "kubernetes_persistent_volume_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec {
    capacity = {
      storage = "5Gi"
    }
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = kubernetes_storage_class_v1.test.metadata[0].name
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
  wait_until_bound = %[3]t
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = kubernetes_storage_class_v1.test.metadata[0].name
    volume_name        = kubernetes_persistent_volume_v1.test.metadata[0].name
    %[4]s
    resources {
      requests = {
        storage = %[2]q
      }
    }
  }
}
`, name, storage, wait, extra)
}

func testAccPersistentVolumeClaimUID(name string, uid *k8stypes.UID) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		claim, err := conn.CoreV1().PersistentVolumeClaims("default").Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*uid = claim.UID
		return nil
	}
}
