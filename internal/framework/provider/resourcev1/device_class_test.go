// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// deviceClassSpec selects the devices of one driver and configures them.
// parameters is an HCL expression for the driver parameters.
func deviceClassSpec(driver, parameters string) string {
	return fmt.Sprintf(`{
    selectors = [{ cel = { expression = "device.driver == \"%[1]s\"" } }]
    config = [{
      opaque = {
        driver     = %[1]q
        parameters = %[2]s
      }
    }]
  }`, driver, parameters)
}

func deviceClassConfig(name, tier, spec string) string {
	return fmt.Sprintf(`resource "kubernetes_device_class_v1" "test" {
  metadata {
    name = %q
    labels = {
      tier = %q
    }
  }
  spec = %s
}
`, name, tier, spec)
}

// TestAccDeviceClassV1_lifecycle creates and imports a DeviceClass, changes
// its labels and spec in place, and replaces it when its name changes.
func TestAccDeviceClassV1_lifecycle(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-device-class")
	created := deviceClassSpec("gpu.example.com", `jsonencode({ apiVersion = "gpu.example.com/v1", kind = "GpuConfig", replicas = 4 })`)
	// The same document with other key order and whitespace.
	respelled := deviceClassSpec("gpu.example.com", `"{ \"replicas\": 4,\n \"kind\": \"GpuConfig\", \"apiVersion\": \"gpu.example.com/v1\" }"`)
	updated := deviceClassSpec("accelerator.example.com", `jsonencode({ apiVersion = "accelerator.example.com/v1", kind = "Config" })`)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	uid := func() statecheck.StateCheck { return sameUID.AddStateValue(deviceClassAddress, uidPath) }
	update := changed(deviceClassAddress, deviceClassConfig(name, "silver", updated), plancheck.ResourceActionUpdate, uid())
	update.Check = testAccDeviceClassSpec(name, `{
		"selectors": [{"cel": {"expression": "device.driver == \"accelerator.example.com\""}}],
		"config": [{"opaque": {"driver": "accelerator.example.com", "parameters": {"apiVersion": "accelerator.example.com/v1", "kind": "Config"}}}]}`)
	empty := changed(deviceClassAddress, deviceClassConfig(name, "silver", "{}"), plancheck.ResourceActionUpdate, uid())
	empty.Check = testAccDeviceClassSpec(name, `{}`)

	resource.ParallelTest(t, testCase(t,
		resource.TestStep{
			Config: deviceClassConfig(name, "gold", created),
			ConfigStateChecks: []statecheck.StateCheck{
				uid(),
				statecheck.ExpectKnownValue(deviceClassAddress, tfjsonpath.New("id"), knownvalue.StringExact(name)),
				statecheck.ExpectKnownValue(deviceClassAddress, tfjsonpath.New("spec").AtMapKey("extended_resource_name"), knownvalue.Null()),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: emptyPlan},
		},
		resource.TestStep{ResourceName: deviceClassAddress, ImportState: true, ImportStateVerify: true},
		resource.TestStep{
			Config:           deviceClassConfig(name, "gold", respelled),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: emptyPlan},
		},
		update,
		empty,
		changed(deviceClassAddress, deviceClassConfig(name+"-renamed", "silver", "{}"), plancheck.ResourceActionReplace),
	))
}

// TestAccDeviceClassV1_extendedResourceName sets a field that only clusters
// with the DRAExtendedResource feature keep.
func TestAccDeviceClassV1_extendedResourceName(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-device-class")
	config := deviceClassConfig(name, "gold", fmt.Sprintf(`{
    extended_resource_name = "example.com/%s"
  }`, name))
	resource.ParallelTest(t, testCase(t, kubetest.FeatureSteps("1.36.0", "DRAExtendedResource", config,
		resource.TestCheckResourceAttr(deviceClassAddress, "spec.extended_resource_name", "example.com/"+name))...))
}

// testAccDeviceClassSpec compares the spec that Kubernetes holds with the
// expected API JSON, with driver parameters compared as decoded values.
func testAccDeviceClassSpec(name, wantJSON string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		object, err := conn.ResourceV1().DeviceClasses().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		var want, got any
		if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
			return err
		}
		raw, err := json.Marshal(object.Spec)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("DeviceClass API spec = %s, want %s", raw, wantJSON)
		}
		return nil
	}
}
