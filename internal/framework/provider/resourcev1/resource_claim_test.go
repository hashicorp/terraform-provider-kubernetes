// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// claimSpec is a claim spec that every cluster serving the API keeps: an exact
// request, a prioritized list, a constraint and driver configuration. The
// parameters are hand-written JSON, which Kubernetes returns without the
// whitespace.
func claimSpec(count int) string {
	return fmt.Sprintf(`{
      devices = {
        requests = [
          {
            name = "gpu"
            exactly = {
              device_class_name = kubernetes_device_class_v1.test.metadata[0].name
              selectors         = [{ cel = { expression = "device.attributes[\"gpu.example.com\"].model == \"a100\"" } }]
              count             = %d
            }
          },
          {
            name = "nic"
            first_available = [
              { name = "all", device_class_name = kubernetes_device_class_v1.test.metadata[0].name, allocation_mode = "All" },
              { name = "one", device_class_name = kubernetes_device_class_v1.test.metadata[0].name },
            ]
          },
        ]
        constraints = [{ requests = ["gpu"], match_attribute = "gpu.example.com/numa" }]
        config = [{
          requests = ["gpu"]
          opaque = {
            driver     = "gpu.example.com"
            parameters = "{ \"kind\": \"GpuConfig\",\n  \"apiVersion\": \"gpu.example.com/v1\", \"note\": \"<1.0>\" }"
          }
        }]
      }
    }`, count)
}

// claimClassConfig is the empty DeviceClass that the claims request from.
func claimClassConfig(name string) string {
	return fmt.Sprintf(`resource "kubernetes_device_class_v1" "test" {
  metadata {
    name = %q
  }
  spec = {}
}
`, name)
}

func resourceClaimResource(name, purpose, spec string) string {
	return fmt.Sprintf(`resource "kubernetes_resource_claim_v1" "test" {
  metadata {
    name = %q
    labels = {
      purpose = %q
    }
  }
  spec = %s
}
`, name, purpose, spec)
}

func resourceClaimConfig(name, purpose string, count int) string {
	return claimClassConfig(name) + resourceClaimResource(name, purpose, claimSpec(count))
}

// resourceClaimTemplateResource labels the template with purpose and the
// claims generated from it with app.
func resourceClaimTemplateResource(name, purpose, app string) string {
	return fmt.Sprintf(`resource "kubernetes_resource_claim_template_v1" "test" {
  metadata {
    name = %q
    labels = {
      purpose = %q
    }
  }
  spec = {
    metadata = {
      labels = { app = %q }
    }
    spec = %s
  }
}
`, name, purpose, app, claimSpec(1))
}

// claimDefaults checks the values Kubernetes assigns to omitted arguments of
// the claim spec at the given state path.
func claimDefaults(address, spec string) resource.TestCheckFunc {
	return resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(address, spec+".devices.requests.0.exactly.allocation_mode", "ExactCount"),
		resource.TestCheckNoResourceAttr(address, spec+".devices.requests.1.first_available.0.count"),
		resource.TestCheckResourceAttr(address, spec+".devices.requests.1.first_available.1.count", "1"),
	)
}

// importedClaim imports by ID. Import reads the parameters as Kubernetes holds
// them, without the configured whitespace; TestAccResourceV1_identity checks
// that such an import plans no change.
func importedClaim(address, parameters string) resource.TestStep {
	return resource.TestStep{
		ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{parameters},
	}
}

// TestAccResourceClaimV1_lifecycle creates and imports a ResourceClaim, changes
// its labels in place, replaces it when its immutable spec changes, and creates
// it again after it is deleted outside Terraform.
func TestAccResourceClaimV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-resource-claim")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uid := func() statecheck.StateCheck { return sameUID.AddStateValue(claimAddress, uidPath) }
	recreated := changed(claimAddress, resourceClaimConfig(name, "inference", 3), plancheck.ResourceActionCreate)
	recreated.PreConfig = func() {
		conn, err := kubetest.Clientset()
		if err == nil {
			err = conn.ResourceV1().ResourceClaims("default").Delete(context.Background(), name, metav1.DeleteOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	resource.ParallelTest(t, testCase(t,
		resource.TestStep{
			Config: resourceClaimConfig(name, "training", 2),
			Check:  claimDefaults(claimAddress, "spec"),
			ConfigStateChecks: []statecheck.StateCheck{
				uid(), statecheck.ExpectKnownValue(claimAddress, tfjsonpath.New("id"), knownvalue.StringExact("default/"+name)),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: emptyPlan},
		},
		importedClaim(claimAddress, "spec.devices.config.0.opaque.parameters"),
		changed(claimAddress, resourceClaimConfig(name, "inference", 2), plancheck.ResourceActionUpdate, uid()),
		changed(claimAddress, resourceClaimConfig(name, "inference", 3), plancheck.ResourceActionReplace),
		recreated,
	))
}

// TestAccResourceClaimV1_capacity sets fields that only clusters with the
// DRAConsumableCapacity and DRADeviceTaints features keep.
func TestAccResourceClaimV1_capacity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-resource-claim")
	config := claimClassConfig(name) + resourceClaimResource(name, "training", `{
    devices = {
      requests = [{
        name = "gpu"
        exactly = {
          device_class_name = kubernetes_device_class_v1.test.metadata[0].name
          capacity          = { requests = { memory = "4096Mi" } }
          tolerations       = [{ key = "gpu.example.com/degraded", operator = "Exists", effect = "NoExecute", toleration_seconds = 300 }]
        }
      }]
    }
  }`)
	steps := kubetest.FeatureSteps("1.36.0", "DRAConsumableCapacity", config,
		resource.TestCheckResourceAttr(claimAddress, "spec.devices.requests.0.exactly.tolerations.0.toleration_seconds", "300"))
	// Kubernetes reads the quantity back as 4Gi, which is no change.
	steps[1].ConfigPlanChecks = resource.ConfigPlanChecks{PostApplyPostRefresh: emptyPlan}
	resource.ParallelTest(t, testCase(t, steps...))
}

// TestAccResourceClaimTemplateV1_lifecycle creates and imports a
// ResourceClaimTemplate, changes its labels in place, and replaces it when its
// immutable spec changes.
func TestAccResourceClaimTemplateV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-claim-template")
	config := func(purpose, app string) string {
		return claimClassConfig(name) + resourceClaimTemplateResource(name, purpose, app)
	}
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uid := func() statecheck.StateCheck { return sameUID.AddStateValue(claimTemplateAddress, uidPath) }

	resource.ParallelTest(t, testCase(t,
		resource.TestStep{
			Config: config("training", "worker"),
			Check:  claimDefaults(claimTemplateAddress, "spec.spec"),
			ConfigStateChecks: []statecheck.StateCheck{
				uid(), statecheck.ExpectKnownValue(claimTemplateAddress, tfjsonpath.New("spec").AtMapKey("metadata").AtMapKey("annotations"), knownvalue.Null()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: emptyPlan},
		},
		importedClaim(claimTemplateAddress, "spec.spec.devices.config.0.opaque.parameters"),
		changed(claimTemplateAddress, config("inference", "worker"), plancheck.ResourceActionUpdate, uid()),
		changed(claimTemplateAddress, config("inference", "server"), plancheck.ResourceActionReplace),
	))
}
