// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

const volumeAttributesClassResource = "kubernetes_volume_attributes_class_v1.test"

// Labels and annotations change in place. Kubernetes forbids updates to
// driver_name and parameters, so those replace the class. A class deleted
// outside Terraform is created again.
func TestAccKubernetesVolumeAttributesClassV1_basic(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-vac")
	metadata := fmt.Sprintf("name = %q", name)
	labelled := metadata + `
    labels      = { team = "storage" }
    annotations = { "example.com/owner" = "terraform" }`
	uid := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	sameUID, newUID := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
	newClass := func(config string, action plancheck.ResourceActionType) resource.TestStep {
		return resource.TestStep{
			Config:            config,
			ConfigStateChecks: []statecheck.StateCheck{newUID.AddStateValue(volumeAttributesClassResource, uid)},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(volumeAttributesClassResource, action)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		}
	}
	deleteClass := func() {
		conn, err := kubetest.Clientset()
		if err != nil {
			t.Fatal(err)
		}
		classes := conn.StorageV1().VolumeAttributesClasses()
		if err := classes.Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		err = wait.PollUntilContextTimeout(context.Background(), time.Second, time.Minute, true, func(ctx context.Context) (bool, error) {
			_, err := classes.Get(ctx, name, metav1.GetOptions{})
			return apierrors.IsNotFound(err), nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	recreated := newClass(testAccVolumeAttributesClassConfig(labelled, "pd.csi.storage.gke.io", "4000"), plancheck.ResourceActionCreate)
	recreated.PreConfig = deleteClass
	recreated.Check = testAccCheckVolumeAttributesClass(name, "pd.csi.storage.gke.io", "4000", "storage")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.34.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckVolumeAttributesClassDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccVolumeAttributesClassConfig(metadata, "ebs.csi.aws.com", "3000"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckVolumeAttributesClass(name, "ebs.csi.aws.com", "3000", ""),
					resource.TestCheckResourceAttr(volumeAttributesClassResource, "id", name),
					resource.TestCheckResourceAttr(volumeAttributesClassResource, "driver_name", "ebs.csi.aws.com"),
					resource.TestCheckResourceAttr(volumeAttributesClassResource, "parameters.%", "2"),
					resource.TestCheckResourceAttr(volumeAttributesClassResource, "parameters.iops", "3000"),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(volumeAttributesClassResource, uid)},
				ConfigPlanChecks:  resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: testAccVolumeAttributesClassConfig(labelled, "ebs.csi.aws.com", "3000"),
				Check:  testAccCheckVolumeAttributesClass(name, "ebs.csi.aws.com", "3000", "storage"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(volumeAttributesClassResource, uid),
					newUID.AddStateValue(volumeAttributesClassResource, uid),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(volumeAttributesClassResource, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{ResourceName: volumeAttributesClassResource, ImportState: true, ImportStateVerify: true},
			newClass(testAccVolumeAttributesClassConfig(labelled, "ebs.csi.aws.com", "4000"), plancheck.ResourceActionReplace),
			newClass(testAccVolumeAttributesClassConfig(labelled, "pd.csi.storage.gke.io", "4000"), plancheck.ResourceActionReplace),
			recreated,
		},
	})
}

// A class with a generated name records its identity and imports by it.
func TestAccKubernetesVolumeAttributesClassV1_identity(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.34.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckVolumeAttributesClassDestroyed,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{
				Config: testAccVolumeAttributesClassConfig(`generate_name = "tf-acc-vac-"`, "ebs.csi.aws.com", "3000"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(volumeAttributesClassResource, map[string]knownvalue.Check{
						"api_version": knownvalue.StringExact("storage.k8s.io/v1"),
						"kind":        knownvalue.StringExact("VolumeAttributesClass"),
						"name":        knownvalue.StringRegexp(regexp.MustCompile(`^tf-acc-vac-.+`)),
					}),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{ResourceName: volumeAttributesClassResource, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity},
		},
	})
}

// testAccCheckVolumeAttributesClass compares the class in Kubernetes with the
// configuration; team is its expected "team" label, or "" for none.
func testAccCheckVolumeAttributesClass(name, driver, iops, team string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		class, err := conn.StorageV1().VolumeAttributesClasses().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		want := map[string]string{"iops": iops, "throughput": "125"}
		if class.DriverName != driver || !reflect.DeepEqual(class.Parameters, want) || class.Labels["team"] != team {
			return fmt.Errorf("VolumeAttributesClass %s has driver %q, parameters %v and labels %v", name, class.DriverName, class.Parameters, class.Labels)
		}
		return nil
	}
}

func testAccCheckVolumeAttributesClassDestroyed(s *terraform.State) error {
	conn, err := kubetest.Clientset()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_volume_attributes_class_v1" {
			continue
		}
		_, err := conn.StorageV1().VolumeAttributesClasses().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("VolumeAttributesClass %s still exists", rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// A cluster that does not serve the API refuses the class with an error saying
// so; this runs only on such clusters.
func TestAccKubernetesVolumeAttributesClassV1_notServed(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionAtLeast(t, "1.34.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      testAccVolumeAttributesClassConfig(fmt.Sprintf("name = %q", acctest.RandomWithPrefix("tf-acc-vac-unserved")), "ebs.csi.aws.com", "4000"),
			ExpectError: regexp.MustCompile(`does\s+not\s+serve\s+storage\.k8s\.io/v1\s+volumeattributesclasses`),
		}},
	})
}

func testAccVolumeAttributesClassConfig(metadata, driver, iops string) string {
	return fmt.Sprintf(`resource "kubernetes_volume_attributes_class_v1" "test" {
  metadata {
    %s
  }
  driver_name = %q
  parameters = {
    iops       = %q
    throughput = "125"
  }
}
`, metadata, driver, iops)
}
