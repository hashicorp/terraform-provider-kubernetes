// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/corev1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	coreapi "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var serviceAccountTypes = []struct {
	name, alias string
	adopt       bool
}{
	{"kubernetes_service_account_v1", "kubernetes_service_account", false},
	{"kubernetes_default_service_account_v1", "kubernetes_default_service_account", true},
}

// Exercise the actual production mux, including the SDK resources used by live fixtures.
var serviceAccountMuxFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "service-account-test")
	},
}

func serviceAccountServer(t *testing.T) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	server, err := serviceAccountMuxFactories["kubernetes"]()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil || serviceAccountDiagnosticError(schema.Diagnostics) {
		t.Fatalf("GetProviderSchema: %v, %v", err, schema.Diagnostics)
	}
	return server, schema
}

func serviceAccountDiagnosticError(diags []*tfprotov6.Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return true
		}
	}
	return false
}

func serviceAccountValue(typ tftypes.Type, overrides map[string]tftypes.Value) tftypes.Value {
	values := map[string]tftypes.Value{}
	for name, fieldType := range typ.(tftypes.Object).AttributeTypes {
		values[name] = tftypes.NewValue(fieldType, nil)
	}
	for name, value := range overrides {
		values[name] = value
	}
	return tftypes.NewValue(typ, values)
}

// The tests below port kubernetes/resource_kubernetes_service_account_v1_test.go and
// resource_kubernetes_default_service_account_v1_test.go with the same configurations,
// steps and assertions. They use the mux because the configurations also create SDKv2
// resources (kubernetes_secret_v1, kubernetes_namespace). Import steps verify every
// attribute: SDKv2 ignored metadata.0.resource_version and automount_service_account_token.

// TestAccKubernetesServiceAccountV1_basic starts from the required fields only, then runs the
// ported SDKv2 step (every field except generate_name) and its import, then updates each field
// in turn. Every update keeps the UID, and the final import shows the API holds the values.
func TestAccKubernetesServiceAccountV1_basic(t *testing.T) {
	var conf coreapi.ServiceAccount
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	labelPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("TestLabelOne")
	annotationPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations").AtMapKey("TestAnnotationOne")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			// Required fields only.
			{
				Config: testAccKubernetesServiceAccountV1Config_noAttributes(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			// The ported SDKv2 steps.
			{
				Config: testAccKubernetesServiceAccountV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "true"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-three$"),
						regexp.MustCompile("^" + name + "-four$"),
					}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-one$"),
						regexp.MustCompile("^" + name + "-two$"),
						regexp.MustCompile("^" + name + "-token-[a-z0-9]+$"),
					}),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Update labels.
			{
				Config: testAccKubernetesServiceAccountV1Config_basicUpdated(name, "updated", "one", "two", "four", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, annotationPath, knownvalue.StringExact("one")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-one")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-two")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-three")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-four")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			// Update annotations.
			{
				Config: testAccKubernetesServiceAccountV1Config_basicUpdated(name, "updated", "updated", "two", "four", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, annotationPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-one")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-two")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-three")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-four")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			// Update secret.
			{
				Config: testAccKubernetesServiceAccountV1Config_basicUpdated(name, "updated", "updated", "five", "four", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, annotationPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-one")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-five")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-three")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-four")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			// Update image_pull_secret.
			{
				Config: testAccKubernetesServiceAccountV1Config_basicUpdated(name, "updated", "updated", "five", "six", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, annotationPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-one")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-five")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-three")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-six")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			// Update automount_service_account_token.
			{
				Config: testAccKubernetesServiceAccountV1Config_basicUpdated(name, "updated", "updated", "five", "six", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, annotationPath, knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-one")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-five")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("image_pull_secret"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-three")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"name": knownvalue.StringExact(name + "-six")}),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccKubernetesServiceAccountV1_identity(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		CheckDestroy: serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(
						resourceName, map[string]knownvalue.Check{
							"namespace":   knownvalue.StringExact("default"),
							"name":        knownvalue.StringExact(name),
							"api_version": knownvalue.StringExact("v1"),
							"kind":        knownvalue.StringExact("ServiceAccount"),
						},
					),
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

func TestAccKubernetesServiceAccountV1_default_secret(t *testing.T) {
	var conf coreapi.ServiceAccount
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccServiceAccountV1SkipIfClusterVersionGreaterThanOrEqual(t, "1.24.0")
		},
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_default_secret(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "default_secret_name"),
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

func TestAccKubernetesServiceAccountV1_automount(t *testing.T) {
	var conf coreapi.ServiceAccount
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_automount(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "false"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-three$"),
						regexp.MustCompile("^" + name + "-four$"),
					}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-one$"),
						regexp.MustCompile("^" + name + "-two$"),
						regexp.MustCompile("^" + name + "-token-[a-z0-9]+$"),
					}),
				),
			},
		},
	})
}

func TestAccKubernetesServiceAccountV1_update(t *testing.T) {
	var conf coreapi.ServiceAccount
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	updateKeepsIdentity := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
		plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
		plancheck.ExpectKnownValue(resourceName, serviceAccountUIDPath, knownvalue.NotNull()),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "true"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-three$"),
						regexp.MustCompile("^" + name + "-four$"),
					}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-one$"),
						regexp.MustCompile("^" + name + "-two$"),
						regexp.MustCompile("^" + name + "-token-[a-z0-9]+$"),
					}),
				),
			},
			{
				Config: testAccKubernetesServiceAccountV1Config_modified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: updateKeepsIdentity,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.Different", "1234"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "3"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "false"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-three$"),
						regexp.MustCompile("^" + name + "-four$"),
					}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-one$"),
						regexp.MustCompile("^" + name + "-two$"),
						regexp.MustCompile("^" + name + "-token-[a-z0-9]+$"),
					}),
				),
			},
			{
				Config: testAccKubernetesServiceAccountV1Config_noAttributes(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: updateKeepsIdentity,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "secret.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "image_pull_secret.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "true"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + name + "-token-[a-z0-9]+$"),
					}),
				),
			},
		},
	})
}

func TestAccKubernetesServiceAccountV1_generatedName(t *testing.T) {
	var conf coreapi.ServiceAccount
	prefix := "tf-acc-test-gen-"
	resourceName := "kubernetes_service_account_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_generatedName(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesServiceAccountV1Exists(resourceName, &conf),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", prefix),
					resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+prefix)),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "automount_service_account_token", "true"),
					testAccCheckServiceAccountV1ImagePullSecrets(&conf, []*regexp.Regexp{}),
					testAccCheckServiceAccountV1Secrets(&conf, []*regexp.Regexp{
						regexp.MustCompile("^" + prefix + "[a-z0-9]+-token-[a-z0-9]+$"),
					}),
				),
			},
		},
	})
}

func testAccCheckKubernetesServiceAccountV1Exists(n string, obj *coreapi.ServiceAccount) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		out, err := serviceAccountLiveGet(namespace, name)
		if err != nil {
			return err
		}
		*obj = *out
		return nil
	}
}

func testAccCheckServiceAccountV1ImagePullSecrets(m *coreapi.ServiceAccount, expected []*regexp.Regexp) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if len(expected) == 0 && len(m.ImagePullSecrets) == 0 {
			return nil
		}
		names := make([]string, 0, len(m.ImagePullSecrets))
		for _, ref := range m.ImagePullSecrets {
			names = append(names, ref.Name)
		}
		if !testAccServiceAccountV1MatchAnyName(names, expected) {
			return fmt.Errorf("%s image pull secrets don't match.\nExpected: %q\nGiven: %q",
				m.Name, expected, m.ImagePullSecrets)
		}
		return nil
	}
}

func testAccCheckServiceAccountV1Secrets(m *coreapi.ServiceAccount, expected []*regexp.Regexp) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if testAccServiceAccountV1ClusterVersionGreaterThanOrEqual("1.24.0") {
			return nil
		}
		if len(expected) == 0 && len(m.Secrets) == 0 {
			return nil
		}
		names := make([]string, 0, len(m.Secrets))
		for _, ref := range m.Secrets {
			names = append(names, ref.Name)
		}
		if !testAccServiceAccountV1MatchAnyName(names, expected) {
			return fmt.Errorf("%s secrets don't match.\nExpected: %q\nGiven: %q",
				m.Name, expected, m.Secrets)
		}
		return nil
	}
}

// testAccServiceAccountV1MatchAnyName reports whether any expected pattern matches any
// name, as SDKv2's matchLocalObjectReferenceName and matchObjectReferenceName did.
func testAccServiceAccountV1MatchAnyName(names []string, expected []*regexp.Regexp) bool {
	for _, r := range expected {
		for _, name := range names {
			if r.MatchString(name) {
				return true
			}
		}
	}
	return false
}

func testAccServiceAccountV1ClusterVersionGreaterThanOrEqual(vs string) bool {
	conn, err := mainClientset()
	if err != nil {
		return false
	}
	info, err := conn.ServerVersion()
	if err != nil {
		return false
	}
	cv, err := version.NewVersion(info.GitVersion)
	if err != nil {
		return false
	}
	v, err := version.NewVersion(vs)
	if err != nil {
		return false
	}
	return cv.GreaterThanOrEqual(v)
}

func testAccServiceAccountV1SkipIfClusterVersionGreaterThanOrEqual(t *testing.T, vs string) {
	if testAccServiceAccountV1ClusterVersionGreaterThanOrEqual(vs) {
		t.Skipf("This test does not run on cluster versions %v and above", vs)
	}
}

func testAccKubernetesServiceAccountV1Config_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name = "%s"
  }

  secret {
    name = "${kubernetes_secret_v1.one.metadata.0.name}"
  }

  secret {
    name = "${kubernetes_secret_v1.two.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.three.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.four.metadata.0.name}"
  }
}

resource "kubernetes_secret_v1" "one" {
  metadata {
    name = "%s-one"
  }
}

resource "kubernetes_secret_v1" "two" {
  metadata {
    name = "%s-two"
  }
}

resource "kubernetes_secret_v1" "three" {
  metadata {
    name = "%s-three"
  }
}

resource "kubernetes_secret_v1" "four" {
  metadata {
    name = "%s-four"
  }
}
`, name, name, name, name, name)
}

// testAccKubernetesServiceAccountV1Config_basicUpdated is testAccKubernetesServiceAccountV1Config_basic
// with the given values for one label, one annotation, the second secret, the second image
// pull secret and automount. Secrets five and six are the replacement references.
func testAccKubernetesServiceAccountV1Config_basicUpdated(name, labelOne, annotationOne, secondSecret, secondPullSecret string, automount bool) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "%[2]s"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "%[3]s"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name = "%[1]s"
  }

  secret {
    name = kubernetes_secret_v1.one.metadata.0.name
  }

  secret {
    name = kubernetes_secret_v1.%[4]s.metadata.0.name
  }

  image_pull_secret {
    name = kubernetes_secret_v1.three.metadata.0.name
  }

  image_pull_secret {
    name = kubernetes_secret_v1.%[5]s.metadata.0.name
  }

  automount_service_account_token = %[6]t
}

resource "kubernetes_secret_v1" "one" {
  metadata {
    name = "%[1]s-one"
  }
}

resource "kubernetes_secret_v1" "two" {
  metadata {
    name = "%[1]s-two"
  }
}

resource "kubernetes_secret_v1" "three" {
  metadata {
    name = "%[1]s-three"
  }
}

resource "kubernetes_secret_v1" "four" {
  metadata {
    name = "%[1]s-four"
  }
}

resource "kubernetes_secret_v1" "five" {
  metadata {
    name = "%[1]s-five"
  }
}

resource "kubernetes_secret_v1" "six" {
  metadata {
    name = "%[1]s-six"
  }
}
`, name, annotationOne, labelOne, secondSecret, secondPullSecret, automount)
}

func testAccKubernetesServiceAccountV1Config_default_secret(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
  }
}`, name)
}

func testAccKubernetesServiceAccountV1Config_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      Different         = "1234"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
    }

    name = "%s"
  }

  secret {
    name = "${kubernetes_secret_v1.one.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.two.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.three.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.four.metadata.0.name}"
  }

  automount_service_account_token = false
}

resource "kubernetes_secret_v1" "one" {
  metadata {
    name = "%s-one"
  }
}

resource "kubernetes_secret_v1" "two" {
  metadata {
    name = "%s-two"
  }
}

resource "kubernetes_secret_v1" "three" {
  metadata {
    name = "%s-three"
  }
}

resource "kubernetes_secret_v1" "four" {
  metadata {
    name = "%s-four"
  }
}
`, name, name, name, name, name)
}

func testAccKubernetesServiceAccountV1Config_noAttributes(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_generatedName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "%s"
  }
}
`, prefix)
}

func testAccKubernetesServiceAccountV1Config_automount(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name = "%s"
  }

  secret {
    name = "${kubernetes_secret_v1.one.metadata.0.name}"
  }

  secret {
    name = "${kubernetes_secret_v1.two.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.three.metadata.0.name}"
  }

  image_pull_secret {
    name = "${kubernetes_secret_v1.four.metadata.0.name}"
  }

  automount_service_account_token = false
}

resource "kubernetes_secret_v1" "one" {
  metadata {
    name = "%s-one"
  }
}

resource "kubernetes_secret_v1" "two" {
  metadata {
    name = "%s-two"
  }
}

resource "kubernetes_secret_v1" "three" {
  metadata {
    name = "%s-three"
  }
}

resource "kubernetes_secret_v1" "four" {
  metadata {
    name = "%s-four"
  }
}
`, name, name, name, name, name)
}

// TestAccKubernetesServiceAccountV1_importUnsetAutomount imports an account made outside
// Terraform without automountServiceAccountToken, as `kubectl create serviceaccount` makes
// it. Kubernetes mounts its token, so the import reads true and plans nothing when the
// setting is omitted; setting false then writes false to the account.
func TestAccKubernetesServiceAccountV1_importUnsetAutomount(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := "kubernetes_service_account_v1.test"
	importConfig := testAccKubernetesServiceAccountV1Config_importUnsetAutomount(name)
	disabledConfig := testAccKubernetesServiceAccountV1Config_importUnsetAutomountDisabled(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccCreateServiceAccountV1UnsetAutomount(t, name) },
				Config:    importConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			{
				Config: disabledConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(false)),
				},
				Check: testAccCheckServiceAccountV1LiveAutomountFalse(name),
			},
		},
	})
}

func testAccKubernetesServiceAccountV1Config_importUnsetAutomount(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_service_account_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_importUnsetAutomountDisabled(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %q
  }

  automount_service_account_token = false
}
`, name)
}

// testAccCreateServiceAccountV1UnsetAutomount creates the account through the client with
// automountServiceAccountToken unset, as `kubectl create serviceaccount` does. If the import
// fails, Terraform never manages the account, so the cleanup removes it.
func testAccCreateServiceAccountV1UnsetAutomount(t *testing.T, name string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	account := &coreapi.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
	created, err := client.CoreV1().ServiceAccounts("default").Create(context.Background(), account, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create ServiceAccount %q: %v", name, err)
	}
	t.Cleanup(func() {
		err := client.CoreV1().ServiceAccounts("default").Delete(context.Background(), name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete ServiceAccount %q: %v", name, err)
		}
	})
	if created.AutomountServiceAccountToken != nil {
		t.Fatalf("precondition: automountServiceAccountToken is %v, want unset", *created.AutomountServiceAccountToken)
	}
}

func testAccCheckServiceAccountV1LiveAutomountFalse(name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		account, err := serviceAccountLiveGet("default", name)
		if err != nil {
			return err
		}
		if account.AutomountServiceAccountToken == nil || *account.AutomountServiceAccountToken {
			return fmt.Errorf("live automountServiceAccountToken = %v, want false", account.AutomountServiceAccountToken)
		}
		return nil
	}
}

// TestAccKubernetesServiceAccountV1_nameAndGenerateNameConflict verifies that setting both
// name and generate_name, including generate_name = "", is rejected at plan time by the
// shared schema's ConflictsWith validator, as for kubernetes_config_map_v1. The pattern is
// that validator's summary, so an unrelated error mentioning "name" cannot satisfy it.
func TestAccKubernetesServiceAccountV1_nameAndGenerateNameConflict(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	conflictConfig := testAccKubernetesServiceAccountV1Config_nameAndGenerateName(name)
	emptyPrefixConfig := testAccKubernetesServiceAccountV1Config_nameAndEmptyGenerateName(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config:      conflictConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config:      emptyPrefixConfig,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
		},
	})
}

func testAccKubernetesServiceAccountV1Config_nameAndGenerateName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name          = "%s"
    generate_name = "%s-"
  }
}
`, name, name)
}

func testAccKubernetesServiceAccountV1Config_nameAndEmptyGenerateName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name          = "%s"
    generate_name = ""
  }
}
`, name)
}

func serviceAccountLiveDestroy(state *terraform.State) error {
	client, err := mainClientset()
	if err != nil {
		return err
	}
	for _, rs := range state.RootModule().Resources {
		managed := false
		for _, kind := range serviceAccountTypes {
			managed = managed || rs.Type == kind.name || rs.Type == kind.alias
		}
		if !managed {
			continue
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		_, err = client.CoreV1().ServiceAccounts(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("ServiceAccount still exists: %s", rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func serviceAccountLiveGet(namespace, name string) (*coreapi.ServiceAccount, error) {
	client, err := mainClientset()
	if err != nil {
		return nil, err
	}
	return client.CoreV1().ServiceAccounts(namespace).Get(context.Background(), name, metav1.GetOptions{})
}

const serviceAccountFakeAPINamespace = "sa-loopback-owned"

func serviceAccountHTTPJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func serviceAccountDynamic(t *testing.T, value tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	dynamic, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	return &dynamic
}

// Optional token discovery must not make otherwise readable accounts unimportable. The fake
// API server provides a forbidden, missing or retained legacy token Secret, which is hard to
// set up on a cluster running Kubernetes 1.24 or later.
func TestServiceAccountImportTokenDiscovery(t *testing.T) {
	for _, kind := range serviceAccountTypes {
		for _, mode := range []string{"forbidden", "missing", "no-tokens", "retained-token"} {
			t.Run(kind.name+"/"+mode, func(t *testing.T) {
				name := "account"
				if kind.adopt {
					name = "default"
				}
				account := &coreapi.ServiceAccount{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"}, ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serviceAccountFakeAPINamespace, UID: "retained-uid"}}
				token := name + "-token-retained"
				if mode != "no-tokens" {
					account.Secrets = []coreapi.ObjectReference{{Name: token}}
				}
				api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						t.Errorf("import mutated API: %s", r.Method)
						w.WriteHeader(405)
						return
					}
					switch r.URL.Path {
					case "/api/v1/namespaces/" + serviceAccountFakeAPINamespace + "/serviceaccounts/" + name:
						serviceAccountHTTPJSON(w, http.StatusOK, account)
					case "/api/v1/namespaces/" + serviceAccountFakeAPINamespace + "/secrets/" + token:
						switch mode {
						case "retained-token":
							serviceAccountHTTPJSON(w, 200, &coreapi.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}, ObjectMeta: metav1.ObjectMeta{Name: token, Annotations: map[string]string{coreapi.ServiceAccountNameKey: name, coreapi.ServiceAccountUIDKey: string(account.UID)}}, Type: coreapi.SecretTypeServiceAccountToken})
						case "forbidden":
							serviceAccountHTTPJSON(w, 403, &metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonForbidden, Code: 403, Message: "secrets/get denied"})
						case "missing":
							serviceAccountHTTPJSON(w, 404, &metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: 404})
						default:
							t.Errorf("unexpected token lookup")
						}
					default:
						t.Errorf("unexpected import request: %s", r.URL.Path)
						w.WriteHeader(404)
					}
				}))
				defer api.Close()
				ctx := context.Background()
				server, schemas := serviceAccountServer(t)
				config := serviceAccountDynamic(t, serviceAccountValue(schemas.Provider.ValueType(), map[string]tftypes.Value{"host": tftypes.NewValue(tftypes.String, api.URL)}))
				configured, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: config})
				if err != nil || serviceAccountDiagnosticError(configured.Diagnostics) {
					t.Fatalf("configure: %v %#v", err, configured)
				}
				imported, err := server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{TypeName: kind.name, ID: serviceAccountFakeAPINamespace + "/" + name})
				if err != nil || serviceAccountDiagnosticError(imported.Diagnostics) || len(imported.ImportedResources) != 1 {
					t.Fatalf("import: %v %#v", err, imported)
				}
				// Import sets only the ID; Terraform's following Read discovers the token.
				read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
					TypeName: kind.name, CurrentState: imported.ImportedResources[0].State,
					CurrentIdentity: imported.ImportedResources[0].Identity,
				})
				if err != nil || serviceAccountDiagnosticError(read.Diagnostics) || read.NewState == nil {
					t.Fatalf("read after import: %v %#v", err, read)
				}
				state, err := read.NewState.Unmarshal(schemas.ResourceSchemas[kind.name].ValueType())
				if err != nil {
					t.Fatal(err)
				}
				var values map[string]tftypes.Value
				if err := state.As(&values); err != nil {
					t.Fatal(err)
				}
				expected := ""
				if mode == "retained-token" {
					expected = token
				}
				if !values["default_secret_name"].Equal(tftypes.NewValue(tftypes.String, expected)) {
					t.Fatalf("default secret=%s, want %q", values["default_secret_name"], expected)
				}
				if !values["id"].Equal(tftypes.NewValue(tftypes.String, serviceAccountFakeAPINamespace+"/"+name)) {
					t.Fatal("import changed account ID")
				}
				warnings := 0
				for _, d := range read.Diagnostics {
					if d.Severity == tfprotov6.DiagnosticSeverityWarning {
						warnings++
					}
				}
				wantWarnings := 0
				if mode == "forbidden" || mode == "missing" {
					wantWarnings = 1
				}
				if warnings != wantWarnings {
					t.Fatalf("warnings=%d, want %d: %#v", warnings, wantWarnings, read.Diagnostics)
				}
			})
		}
	}
}

// serviceAccountFakeClientsets hands a resource method a client for a fake API server.
type serviceAccountFakeClientsets struct {
	kubernetes.KubeClientsets
	client *clientset.Clientset
}

func (c serviceAccountFakeClientsets) MainClientset() (*clientset.Clientset, error) {
	return c.client, nil
}

// serviceAccountConfigured returns the resource configured with a client for server, as the
// provider configures it.
func serviceAccountConfigured(t *testing.T, r fwresource.Resource, server *httptest.Server) fwresource.Resource {
	t.Helper()
	conn, err := clientset.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	var resp fwresource.ConfigureResponse
	r.(fwresource.ResourceWithConfigure).Configure(context.Background(), fwresource.ConfigureRequest{
		ProviderData: func() any { return serviceAccountFakeClientsets{client: conn} },
	}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return r
}

// TestServiceAccountLegacyMissingReadProtocol reads a deleted account from state with no
// stored identity, which only Terraform older than 1.12 sends. Read must set the identity
// before removing state, since the Framework rejects an all-null identity after Read.
// Acceptance tests run current Terraform, which always sends an identity, so they cannot
// reach this case.
func TestServiceAccountLegacyMissingReadProtocol(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		typeName, name, generateName string
		resource                     fwresource.Resource
	}{
		{"kubernetes_service_account_v1", "account", `,"generate_name":null`, corev1.NewServiceAccountV1()},
		{"kubernetes_default_service_account_v1", "default", "", corev1.NewDefaultServiceAccountV1()},
	} {
		t.Run(tc.typeName, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodGet || req.URL.Path != "/api/v1/namespaces/team/serviceaccounts/"+tc.name {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				serviceAccountHTTPJSON(w, http.StatusNotFound, &metav1.Status{
					TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
					Status:   metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound,
				})
			}))
			defer server.Close()
			r := serviceAccountConfigured(t, tc.resource, server)
			var schema fwresource.SchemaResponse
			r.Schema(ctx, fwresource.SchemaRequest{}, &schema)
			raw := tfprotov6.RawState{JSON: fmt.Appendf(nil, `{
				"id":"team/%[1]s",
				"metadata":[{"name":"%[1]s","namespace":"team","uid":"uid-1","resource_version":"10",
				"generation":0,"labels":null,"annotations":null%[2]s}],
				"secret":null,"image_pull_secret":null,"automount_service_account_token":true,
				"default_secret_name":"","timeouts":null
			}`, tc.name, tc.generateName)}
			value, err := raw.Unmarshal(schema.Schema.Type().TerraformType(ctx))
			if err != nil {
				t.Fatal(err)
			}
			state := tfsdk.State{Schema: schema.Schema, Raw: value}
			identitySchema := common.NamespacedIdentitySchema()
			identity := tfsdk.ResourceIdentity{
				Schema: identitySchema, Raw: tftypes.NewValue(identitySchema.Type().TerraformType(ctx), nil),
			}
			responseIdentity := identity
			response := fwresource.ReadResponse{State: state, Identity: &responseIdentity}
			r.Read(ctx, fwresource.ReadRequest{State: state, Identity: &identity}, &response)
			if response.Diagnostics.HasError() || !response.State.Raw.IsNull() {
				t.Fatalf("missing ServiceAccount must be removed: %v", response.Diagnostics)
			}
			var got common.NamespacedResourceIdentity
			if diags := response.Identity.Get(ctx, &got); diags.HasError() {
				t.Fatal(diags)
			}
			if got.Name.ValueString() != tc.name || got.Namespace.ValueString() != "team" || got.Kind.ValueString() != "ServiceAccount" {
				t.Fatalf("identity = %#v, want ServiceAccount team/%s", got, tc.name)
			}
		})
	}
}

// TestServiceAccountCreateTimeoutBoundsAPICalls checks that timeouts.create bounds every API
// call in Create, as in SDKv2, not only the waits. A hung API call cannot be produced on a
// healthy cluster, so the fake server holds the request; the test checks the outcome, not
// the request.
func TestServiceAccountCreateTimeoutBoundsAPICalls(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(3 * time.Second):
		}
		http.Error(w, "too late", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	defer close(release)
	r := serviceAccountConfigured(t, corev1.NewServiceAccountV1(), server)
	var schema fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schema)
	raw := tfprotov6.RawState{JSON: []byte(`{
		"id":null,
		"metadata":[{"name":"account","namespace":"ns","generate_name":null,"uid":null,"resource_version":null,
		"generation":null,"labels":null,"annotations":null}],
		"secret":null,"image_pull_secret":null,"automount_service_account_token":true,
		"default_secret_name":null,"timeouts":{"create":"200ms"}
	}`)}
	value, err := raw.Unmarshal(schema.Schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	plan := tfsdk.Plan{Schema: schema.Schema, Raw: value}
	resp := fwresource.CreateResponse{State: tfsdk.State{Schema: schema.Schema, Raw: tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil)}}
	start := time.Now()
	r.Create(ctx, fwresource.CreateRequest{Plan: plan}, &resp)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("create took %s; timeouts.create did not bound the API call", elapsed)
	}
	if !resp.Diagnostics.HasError() {
		t.Fatal("create succeeded past its timeout")
	}
	if detail := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(detail, "context deadline exceeded") {
		t.Fatalf("unexpected error: %s", detail)
	}
}

// TestAccKubernetesServiceAccountV1_completeName runs the lifecycle of an account with every
// field set and named by name: create, import, update in place, import again.
func TestAccKubernetesServiceAccountV1_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesServiceAccountV1Config_completeName(name)
	updatedConfig := testAccKubernetesServiceAccountV1Config_completeNameUpdated(name)
	resourceName := serviceAccountResourceName
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.StringExact("default/"+name)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("generate_name"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("TestLabelOne"), knownvalue.StringExact("one")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations").AtMapKey("TestAnnotationOne"), knownvalue.StringExact("one")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts.create"},
			},
			{
				Config: updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("TestLabelOne"), knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations").AtMapKey("TestAnnotationOne"), knownvalue.StringExact("updated")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("automount_service_account_token"), knownvalue.Bool(true)),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts.create"},
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_completeGenerateName is the same lifecycle for an account
// named by generate_name. The update must keep the generated name and the UID.
func TestAccKubernetesServiceAccountV1_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-acc-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesServiceAccountV1Config_completeGenerateName(prefix)
	updatedConfig := testAccKubernetesServiceAccountV1Config_completeGenerateNameUpdated(prefix)
	resourceName := serviceAccountResourceName
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameName := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					sameName.AddStateValue(resourceName, serviceAccountNamePath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("generate_name"), knownvalue.StringExact(prefix)),
					statecheck.ExpectKnownValue(resourceName, serviceAccountNamePath, knownvalue.StringRegexp(regexp.MustCompile("^"+prefix))),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts.create"},
			},
			{
				Config: updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(resourceName, serviceAccountNamePath, knownvalue.NotNull()),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					sameName.AddStateValue(resourceName, serviceAccountNamePath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("tf-acc-updated"), knownvalue.StringExact("true")),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts.create"},
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_replacement changes each field that forces a new account:
// name, namespace and generate_name, including switching between name and generate_name.
// Each step must replace the account, so its UID changes.
func TestAccKubernetesServiceAccountV1_replacement(t *testing.T) {
	suffix := acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	otherNamespace := "tf-acc-test-" + suffix
	firstName := "tf-acc-test-first-" + suffix
	secondName := "tf-acc-test-second-" + suffix
	firstPrefix := "tf-acc-test-first-" + suffix + "-"
	secondPrefix := "tf-acc-test-second-" + suffix + "-"
	resourceName := serviceAccountResourceName
	newUID := statecheck.CompareValue(compare.ValuesDiffer())
	replace := []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroyNamespace(otherNamespace),
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_replacementName(otherNamespace, "default", firstName),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			// name
			{
				Config:           testAccKubernetesServiceAccountV1Config_replacementName(otherNamespace, "default", secondName),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			// namespace
			{
				Config:           testAccKubernetesServiceAccountV1Config_replacementName(otherNamespace, otherNamespace, secondName),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			// name to generate_name
			{
				Config:           testAccKubernetesServiceAccountV1Config_replacementGenerateName(otherNamespace, otherNamespace, firstPrefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			// generate_name
			{
				Config:           testAccKubernetesServiceAccountV1Config_replacementGenerateName(otherNamespace, otherNamespace, secondPrefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			// generate_name removed, back to name
			{
				Config:           testAccKubernetesServiceAccountV1Config_replacementName(otherNamespace, otherNamespace, firstName),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_labelKeyWithSlash adds, changes and removes a label whose
// key contains "/", which the JSON patch path must escape.
func TestAccKubernetesServiceAccountV1_labelKeyWithSlash(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := serviceAccountResourceName
	labelPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	update := []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesServiceAccountV1Config_noAttributes(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			{
				Config:           testAccKubernetesServiceAccountV1Config_slashLabel(name, "first"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"example.com/team": knownvalue.StringExact("first"),
					})),
				},
			},
			{
				Config:           testAccKubernetesServiceAccountV1Config_slashLabel(name, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.MapExact(map[string]knownvalue.Check{
						"example.com/team": knownvalue.StringExact("second"),
					})),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:           testAccKubernetesServiceAccountV1Config_noAttributes(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, labelPath, knownvalue.Null()),
				},
				Check: testAccCheckServiceAccountV1LiveLabels("default", name, map[string]string{}),
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_disappears deletes the account outside Terraform. The
// next plan must create it again, with a new UID.
func TestAccKubernetesServiceAccountV1_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)
	resourceName := serviceAccountResourceName
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			{
				PreConfig: func() { testAccDeleteServiceAccountV1(t, "default", name) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_generateName_disappears covers an account named by
// generate_name: an unrelated update keeps the generated name and UID, and after the account
// is deleted outside Terraform the next plan creates a new one from the same prefix. The
// test finds the account to delete by its label, since the name is generated.
func TestAccKubernetesServiceAccountV1_generateName_disappears(t *testing.T) {
	prefix := fmt.Sprintf("tf-acc-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	marker := acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
	config := testAccKubernetesServiceAccountV1Config_generateNameMarked(prefix, marker, true)
	updatedConfig := testAccKubernetesServiceAccountV1Config_generateNameMarked(prefix, marker, false)
	resourceName := serviceAccountResourceName
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameName := statecheck.CompareValue(compare.ValuesSame())
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					sameName.AddStateValue(resourceName, serviceAccountNamePath),
					statecheck.ExpectKnownValue(resourceName, serviceAccountNamePath, knownvalue.StringRegexp(regexp.MustCompile("^"+prefix))),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, serviceAccountUIDPath),
					sameName.AddStateValue(resourceName, serviceAccountNamePath),
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
				},
			},
			{
				PreConfig: func() { testAccDeleteServiceAccountV1ByMarker(t, "default", marker) },
				Config:    updatedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, serviceAccountUIDPath),
					statecheck.ExpectKnownValue(resourceName, serviceAccountNamePath, knownvalue.StringRegexp(regexp.MustCompile("^"+prefix))),
				},
			},
		},
	})
}

// Identity import accepts only kind ServiceAccount and api_version v1, like the released
// rbacv1 resources. 3.5.0 read only namespace and name, so the rejection is new behaviour.
func TestAccKubernetesServiceAccountV1_identityImportRejectsWrongType(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccKubernetesServiceAccountV1Config_noAttributes(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				ResourceName:           serviceAccountResourceName,
				ImportState:            true,
				ImportStateKind:        resource.ImportBlockWithResourceIdentity,
				ImportStateConfigExact: true,
				Config:                 testAccKubernetesServiceAccountV1Config_identityImport(name, "kubernetes_service_account_v1", "default", "Pod", "v1"),
				ExpectError:            regexp.MustCompile(`Invalid service account identity`),
			},
			{
				ResourceName:           serviceAccountResourceName,
				ImportState:            true,
				ImportStateKind:        resource.ImportBlockWithResourceIdentity,
				ImportStateConfigExact: true,
				Config:                 testAccKubernetesServiceAccountV1Config_identityImport(name, "kubernetes_service_account_v1", "default", "ServiceAccount", "v2"),
				ExpectError:            regexp.MustCompile(`Invalid service account identity`),
			},
		},
	})
}

// TestAccKubernetesServiceAccountV1_validation covers the plan-time validation of the
// configuration. Each step plans one invalid configuration.
func TestAccKubernetesServiceAccountV1_validation(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: serviceAccountMuxFactories,
		CheckDestroy:             serviceAccountLiveDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidName(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`metadata\[0\]\.name\s+a\s+lowercase\s+RFC\s+1123\s+subdomain`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidGenerateName(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`metadata\[0\]\.generate_name\s+a\s+lowercase\s+RFC\s+1123\s+label`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidLabelKey(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`labels\["invalid\s+key"\]\s+key\s+name\s+part\s+must\s+consist`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidLabelValue(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`labels\["app"\]\s+value\s+a\s+valid\s+label\s+must`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidAnnotationKey(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`annotations\["invalid\s+key"\]\s+key\s+name\s+part\s+must\s+consist`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_nullLabel(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`labels\["a"\]\s+value\s+must\s+be\s+a\s+string`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_nullAnnotation(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`annotations\["a"\]\s+value\s+must\s+be\s+a\s+string`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_twoMetadataBlocks(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+most\s+1\s+elements`),
			},
			{
				Config:      testAccKubernetesServiceAccountV1Config_invalidCreateTimeout(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid\s+Attribute\s+Value\s+Time\s+Duration`),
			},
		},
	})
}

// testAccDeleteServiceAccountV1 deletes an account outside Terraform.
func testAccDeleteServiceAccountV1(t *testing.T, namespace, name string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CoreV1().ServiceAccounts(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete ServiceAccount %s/%s: %v", namespace, name, err)
	}
}

// testAccDeleteServiceAccountV1ByMarker deletes, outside Terraform, the one account carrying
// the tf-acc-marker label.
func testAccDeleteServiceAccountV1ByMarker(t *testing.T, namespace, marker string) {
	t.Helper()
	client, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := client.CoreV1().ServiceAccounts(namespace).List(context.Background(), metav1.ListOptions{LabelSelector: "tf-acc-marker=" + marker})
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts.Items) != 1 {
		t.Fatalf("found %d ServiceAccounts with tf-acc-marker=%s, want 1", len(accounts.Items), marker)
	}
	testAccDeleteServiceAccountV1(t, namespace, accounts.Items[0].Name)
}

// testAccCheckServiceAccountV1LiveLabels compares the live account's labels, which state cannot
// show once a key is removed.
func testAccCheckServiceAccountV1LiveLabels(namespace, name string, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		account, err := serviceAccountLiveGet(namespace, name)
		if err != nil {
			return err
		}
		if len(account.Labels) != len(want) {
			return fmt.Errorf("live labels = %v, want %v", account.Labels, want)
		}
		for k, v := range want {
			if account.Labels[k] != v {
				return fmt.Errorf("live labels = %v, want %v", account.Labels, want)
			}
		}
		return nil
	}
}

func testAccKubernetesServiceAccountV1Config_completeNameUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      TestAnnotationOne = "updated"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "updated"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }
  secret {
    name = "sa-one"
  }
  secret {
    name = "sa-two"
  }
  image_pull_secret {
    name = "sa-three"
  }
  image_pull_secret {
    name = "sa-four"
  }
  automount_service_account_token = true
  timeouts {
    create = "45s"
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_replacementName(otherNamespace, namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "other" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    namespace = "%s"
    name      = "%s"
  }
  depends_on = [kubernetes_namespace_v1.other]
}
`, otherNamespace, namespace, name)
}

func testAccKubernetesServiceAccountV1Config_replacementGenerateName(otherNamespace, namespace, prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "other" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_service_account_v1" "test" {
  metadata {
    namespace     = "%s"
    generate_name = "%s"
  }
  depends_on = [kubernetes_namespace_v1.other]
}
`, otherNamespace, namespace, prefix)
}

func testAccKubernetesServiceAccountV1Config_slashLabel(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      "example.com/team" = "%s"
    }
  }
}
`, name, value)
}

// testAccKubernetesServiceAccountV1Config_generateNameMarked names the account by prefix and
// labels it with marker, so the test can find it. automount is the field the update changes.
func testAccKubernetesServiceAccountV1Config_generateNameMarked(prefix, marker string, automount bool) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "%s"
    labels = {
      tf-acc-marker = "%s"
    }
  }
  automount_service_account_token = %t
}
`, prefix, marker, automount)
}

func testAccKubernetesServiceAccountV1Config_identityImport(name, resourceType, namespace, kind, apiVersion string) string {
	return fmt.Sprintf(`resource %[2]q "test" {
  metadata {
    name = %[1]q
  }
}

import {
  to = %[2]s.test
  identity = {
    namespace   = %[3]q
    name        = %[1]q
    kind        = %[4]q
    api_version = %[5]q
  }
}
`, name, resourceType, namespace, kind, apiVersion)
}

func testAccKubernetesServiceAccountV1Config_invalidName() string {
	return `resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "INVALID NAME"
  }
}
`
}

func testAccKubernetesServiceAccountV1Config_invalidGenerateName() string {
	return `resource "kubernetes_service_account_v1" "test" {
  metadata {
    generate_name = "INVALID PREFIX-"
  }
}
`
}

func testAccKubernetesServiceAccountV1Config_invalidLabelKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      "invalid key" = "value"
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_invalidLabelValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      app = "invalid value"
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_invalidAnnotationKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      "invalid key" = "value"
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_nullLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    labels = {
      a = null
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_nullAnnotation(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
    annotations = {
      a = null
    }
  }
}
`, name)
}

func testAccKubernetesServiceAccountV1Config_twoMetadataBlocks(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
  }
  metadata {
    name = "%s-second"
  }
}
`, name, name)
}

func testAccKubernetesServiceAccountV1Config_invalidCreateTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
  }
  timeouts {
    create = "not-a-duration"
  }
}
`, name)
}
