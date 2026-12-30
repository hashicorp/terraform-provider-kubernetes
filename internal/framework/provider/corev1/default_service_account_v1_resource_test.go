// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	coreapi "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Acceptance tests for kubernetes_default_service_account_v1, which adopts the namespace's
// existing "default" ServiceAccount. The first three are a 1:1 port of the SDKv2 tests; the
// rest cover what only this resource does: adoption in Create and the import name check.
// Everything else is the regular ServiceAccount's code, tested in its own suite.

func TestAccKubernetesDefaultServiceAccountV1_basic(t *testing.T) {
	var conf coreapi.ServiceAccount
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_default_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesDefaultServiceAccountV1Config_basic(namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", "default"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "0"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccKubernetesDefaultServiceAccountV1_secrets(t *testing.T) {
	var conf coreapi.ServiceAccount
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_default_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesDefaultServiceAccountV1Config_secrets(namespace, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", "default"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "1"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-two$"),
					}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "one$"),
						regexp.MustCompile("^default-token-[a-z0-9]+$"),
					}),
				),
			},
		},
	})
}

func TestAccKubernetesDefaultServiceAccountV1_automountServiceAccountToken(t *testing.T) {
	var conf coreapi.ServiceAccount
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_default_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesDefaultServiceAccountV1Config_automountServiceAccountToken(namespace),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", "default"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "false"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func testAccKubernetesDefaultServiceAccountV1Config_basic(namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace" "test" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata.0.name

    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
}
`, namespace)
}

func testAccKubernetesDefaultServiceAccountV1Config_secrets(namespace string, name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace" "test" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata.0.name
  }

  secret {
    name = kubernetes_secret_v1.one.metadata[0].name
  }

  image_pull_secret {
    name = kubernetes_secret_v1.two.metadata[0].name
  }
}

resource "kubernetes_secret_v1" "one" {
  metadata {
    name      = "%s-one"
    namespace = kubernetes_namespace.test.metadata.0.name
  }
}

resource "kubernetes_secret_v1" "two" {
  metadata {
    name      = "%s-two"
    namespace = kubernetes_namespace.test.metadata.0.name
  }
}
`, namespace, name, name)
}

func testAccKubernetesDefaultServiceAccountV1Config_automountServiceAccountToken(namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace" "test" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata.0.name
  }

  automount_service_account_token = false
}
`, namespace)
}

// TestAccKubernetesDefaultServiceAccountV1_adoptKeepsImagePullSecrets adopts a default account
// that already has an image pull secret, with image_pull_secret omitted. Adoption leaves the
// reference on the live object, and the next plan proposes removing it, as in 3.5.0.
func TestAccKubernetesDefaultServiceAccountV1_adoptKeepsImagePullSecrets(t *testing.T) {
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	fixture := testAccDefaultServiceAccountV1Namespace(namespace)
	config := testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroyNamespace(namespace),
		Steps: []resource.TestStep{
			{
				Config: fixture,
			},
			{
				PreConfig:          func() { testAccAddDefaultServiceAccountV1ImagePullSecret(t, namespace, "preexisting-pull") },
				Config:             config,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(defaultServiceAccountResourceName, plancheck.ResourceActionCreate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(defaultServiceAccountResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(defaultServiceAccountResourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{})),
					},
				},
				Check: testAccCheckDefaultServiceAccountV1LivePullSecret(namespace, "preexisting-pull"),
			},
		},
	})
}

// TestAccKubernetesDefaultServiceAccountV1_updatesAfterAdoption changes each field of an adopted
// default account in turn. Each step is an in-place update that keeps the UID and writes the
// new value to the live object.
func TestAccKubernetesDefaultServiceAccountV1_updatesAfterAdoption(t *testing.T) {
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := defaultServiceAccountResourceName
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	update := []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroyNamespace(namespace),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "first", "first", "sa-one", "sa-three", true),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "first", "first", "sa-one", "sa-three", true),
			},
			// labels
			{
				Config:           testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "second", "first", "sa-one", "sa-three", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "second", "first", "sa-one", "sa-three", true),
			},
			// annotations
			{
				Config:           testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "second", "second", "sa-one", "sa-three", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "second", "second", "sa-one", "sa-three", true),
			},
			// secret
			{
				Config:           testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "second", "second", "sa-two", "sa-three", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "second", "second", "sa-two", "sa-three", true),
			},
			// image_pull_secret
			{
				Config:           testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "second", "second", "sa-two", "sa-four", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "second", "second", "sa-two", "sa-four", true),
			},
			// automount_service_account_token
			{
				Config: testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, "second", "second", "sa-two", "sa-four", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             update,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: testAccCheckDefaultServiceAccountV1Live(namespace, "second", "second", "sa-two", "sa-four", false),
			},
		},
	})
}

// TestAccKubernetesDefaultServiceAccountV1_importRejectsOtherName imports an identifier that
// does not name the default account. 3.5.0 imported it, and the next plan replaced that
// account; the import now fails.
func TestAccKubernetesDefaultServiceAccountV1_importRejectsOtherName(t *testing.T) {
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesDefaultServiceAccountV1Config_noAttributes(namespace)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroyNamespace(namespace),
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				ResourceName:  defaultServiceAccountResourceName,
				ImportState:   true,
				ImportStateId: namespace + "/other",
				ExpectError:   regexp.MustCompile(`must\s+be\s+named\s+"default"`),
			},
		},
	})
}

// testAccAddDefaultServiceAccountV1ImagePullSecret adds an image pull secret reference to the
// namespace's default account outside Terraform.
func testAccAddDefaultServiceAccountV1ImagePullSecret(t *testing.T, namespace, secret string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch, err := json.Marshal(map[string]any{"imagePullSecrets": []map[string]string{{"name": secret}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().ServiceAccounts(namespace).Patch(context.Background(), "default",
		k8stypes.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
}

func testAccCheckDefaultServiceAccountV1LivePullSecret(namespace, secret string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		account, err := serviceAccountLiveGet(namespace, "default")
		if err != nil {
			return err
		}
		for _, reference := range account.ImagePullSecrets {
			if reference.Name == secret {
				return nil
			}
		}
		return fmt.Errorf("live imagePullSecrets = %v, want %q kept", account.ImagePullSecrets, secret)
	}
}

// testAccCheckDefaultServiceAccountV1Live compares the live default account with the values
// testAccKubernetesDefaultServiceAccountV1Config_adoptedFields configures.
func testAccCheckDefaultServiceAccountV1Live(namespace, label, annotation, secret, pullSecret string, automount bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		account, err := serviceAccountLiveGet(namespace, "default")
		if err != nil {
			return err
		}
		if account.Labels["tf-acc"] != label || account.Annotations["tf-acc"] != annotation {
			return fmt.Errorf("live labels %v and annotations %v, want tf-acc=%q and tf-acc=%q", account.Labels, account.Annotations, label, annotation)
		}
		var secrets, pullSecrets []string
		for _, reference := range account.Secrets {
			secrets = append(secrets, reference.Name)
		}
		for _, reference := range account.ImagePullSecrets {
			pullSecrets = append(pullSecrets, reference.Name)
		}
		if !slices.Contains(secrets, secret) || len(pullSecrets) != 1 || pullSecrets[0] != pullSecret {
			return fmt.Errorf("live secrets %v and image pull secrets %v, want %q and %q", secrets, pullSecrets, secret, pullSecret)
		}
		if account.AutomountServiceAccountToken == nil || *account.AutomountServiceAccountToken != automount {
			return fmt.Errorf("live automountServiceAccountToken = %v, want %t", account.AutomountServiceAccountToken, automount)
		}
		return nil
	}
}

// testAccKubernetesDefaultServiceAccountV1Config_adoptedFields adopts the default account with
// the given values. Kubernetes does not check that referenced Secrets exist.
func testAccKubernetesDefaultServiceAccountV1Config_adoptedFields(namespace, label, annotation, secret, pullSecret string, automount bool) string {
	return testAccDefaultServiceAccountV1Namespace(namespace) + fmt.Sprintf(`
resource "kubernetes_default_service_account_v1" "test" {
  metadata {
    namespace = kubernetes_namespace.test.metadata[0].name
    labels = {
      tf-acc = "%s"
    }
    annotations = {
      tf-acc = "%s"
    }
  }
  secret {
    name = "%s"
  }
  image_pull_secret {
    name = "%s"
  }
  automount_service_account_token = %t
}
`, label, annotation, secret, pullSecret, automount)
}
