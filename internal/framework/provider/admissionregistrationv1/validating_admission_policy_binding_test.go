// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
)

func TestAccValidatingAdmissionPolicyBinding_basic(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_validating_admission_policy_binding_v1.test"
	updatedInPlace := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckValidatingAdmissionPolicyBindingDestroy(name),
		Steps: []resource.TestStep{
			{
				Config: testValidatingAdmissionPolicyBindingConfig(name, `["Deny"]`, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.name", name),
					resource.TestCheckResourceAttr(resourceName, "spec.policy_name", name),
					resource.TestCheckResourceAttr(resourceName, "spec.validation_actions.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceName, "spec.validation_actions.*", "Deny"),
					resource.TestCheckResourceAttr(resourceName, "spec.param_ref.name", name+"-params"),
					resource.TestCheckResourceAttr(resourceName, "spec.match_resources.namespace_selector.match_labels.tf-acc-test", "one"),
				),
			},
			{
				Config:           testValidatingAdmissionPolicyBindingConfig(name, `["Audit", "Warn"]`, "two"),
				ConfigPlanChecks: updatedInPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "spec.validation_actions.#", "2"),
					resource.TestCheckTypeSetElemAttr(resourceName, "spec.validation_actions.*", "Audit"),
					resource.TestCheckTypeSetElemAttr(resourceName, "spec.validation_actions.*", "Warn"),
					resource.TestCheckResourceAttr(resourceName, "spec.match_resources.namespace_selector.match_labels.tf-acc-test", "two"),
				),
			},
			{
				// A change made outside Terraform is detected and reverted.
				PreConfig: func() {
					conn, err := kubetest.Clientset()
					if err != nil {
						t.Fatal(err)
					}
					_, err = conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Patch(context.Background(), name,
						types.MergePatchType, []byte(`{"spec":{"validationActions":["Audit"]}}`), metav1.PatchOptions{})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config:           testValidatingAdmissionPolicyBindingConfig(name, `["Audit", "Warn"]`, "two"),
				ConfigPlanChecks: updatedInPlace,
				Check:            resource.TestCheckResourceAttr(resourceName, "spec.validation_actions.#", "2"),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccValidatingAdmissionPolicyBinding_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-test")
	resourceName := "kubernetes_validating_admission_policy_binding_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckValidatingAdmissionPolicyBindingDestroy(name),
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testValidatingAdmissionPolicyBindingConfig(name, `["Audit"]`, "one"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
						"api_version": knownvalue.StringExact("admissionregistration.k8s.io/v1"),
						"kind":        knownvalue.StringExact("ValidatingAdmissionPolicyBinding"),
						"name":        knownvalue.StringExact(name),
					}),
				},
			},
			{
				ResourceName:    resourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func testAccCheckValidatingAdmissionPolicyBindingDestroy(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := kubetest.Clientset()
		if err != nil {
			return err
		}
		_, err = conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Get(context.Background(), name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("ValidatingAdmissionPolicyBinding %q still exists", name)
	}
}

// The namespace selector matches no namespace, so the binding denies nothing
// on a shared cluster.
func testValidatingAdmissionPolicyBindingConfig(name, validationActions, namespaceLabel string) string {
	return fmt.Sprintf(`
resource "kubernetes_validating_admission_policy_v1" "test" {
  metadata = {
    name = %[1]q
  }

  spec = {
    failure_policy = "Fail"

    match_constraints = {
      resource_rules = [{
        api_groups   = ["apps"]
        api_versions = ["v1"]
        operations   = ["CREATE", "UPDATE"]
        resources    = ["deployments"]
      }]
    }

    audit_annotations = [{
      key              = "example"
      value_expression = "'ok'"
    }]

    validations = [{
      expression = "object.spec.replicas <= 5"
      message    = "Replica count must not exceed 5"
    }]
  }
}

resource "kubernetes_validating_admission_policy_binding_v1" "test" {
  metadata = {
    name = %[1]q
  }

  spec = {
    policy_name        = kubernetes_validating_admission_policy_v1.test.metadata.name
    validation_actions = %[2]s

    param_ref = {
      name                       = "%[1]s-params"
      namespace                  = "default"
      parameter_not_found_action = "Deny"
    }

    match_resources = {
      namespace_selector = {
        match_labels = {
          "tf-acc-test" = %[3]q
        }
      }
    }
  }
}
`, name, validationActions, namespaceLabel)
}
