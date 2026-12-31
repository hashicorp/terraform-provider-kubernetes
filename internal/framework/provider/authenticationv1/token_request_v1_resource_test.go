// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package authenticationv1_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// Ported from the SDKv2 TestAccKubernetesTokenRequestV1_basic with its steps and assertions.
// Only the service account exists check changed, and spec uses attribute syntax.
func TestAccKubernetesTokenRequestV1_basic(t *testing.T) {
	saName := "kubernetes_service_account_v1.test"
	resourceName := "kubernetes_token_request_v1.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_basic(`["api"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckTokenRequestV1ServiceAccountExists(resourceName),
					resource.TestCheckResourceAttr(saName, "metadata.0.name", "tokentest"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", "tokentest"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.audiences.0", "api"),
					resource.TestCheckResourceAttrSet(resourceName, "token"),
				),
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_basic(`["api", "vault"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckTokenRequestV1ServiceAccountExists(resourceName),
					resource.TestCheckResourceAttr(saName, "metadata.0.name", "tokentest"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", "tokentest"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.audiences.0", "api"),
					resource.TestCheckResourceAttr(resourceName, "spec.0.audiences.1", "vault"),
					resource.TestCheckResourceAttrSet(resourceName, "token"),
				),
			},
		},
	})
}

// With spec omitted, the API server fills in the default audiences and expiration, and the
// resource stores them. This is the shape that blocked a port with spec as a block: config
// has no spec and state has one, which the framework rejects for a block.
func TestAccKubernetesTokenRequestV1_specOmitted(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("id"), knownvalue.StringExact("default/"+name)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec"), knownvalue.ListSizeExact(1)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("audiences"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Int64Exact(3600)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref"), knownvalue.ListSizeExact(0)),
					statecheck.ExpectSensitiveValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tokenPath, knownvalue.NotNull()),
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// Labels and annotations update in place without a request to the API server, as in SDKv2:
// the token is not reissued. With spec omitted, the framework marks spec unknown on every
// non-empty plan, so this also covers UseStateForUnknown on spec.
func TestAccKubernetesTokenRequestV1_updateMetadata(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	sameToken := statecheck.CompareValue(compare.ValuesSame())
	sameID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_requiredOnly(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_metadata(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"TestLabelOne": knownvalue.StringExact("one"),
					})),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"TestAnnotationOne": knownvalue.StringExact("one"),
					})),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_metadataUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"TestLabelOne": knownvalue.StringExact("uno"),
						"TestLabelTwo": knownvalue.StringExact("two"),
					})),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"TestAnnotationTwo": knownvalue.StringExact("two"),
					})),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					sameID.AddStateValue(tokenRequestV1Address, idPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
				},
			},
		},
	})
}

// Every field except generate_name, then a metadata update that must not reissue the token.
func TestAccKubernetesTokenRequestV1_completeName(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	sameToken := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_completeName(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(tokenRequestV1Address, "spec.0.bound_object_ref.0.uid", "kubernetes_secret_v1.test", "metadata.0.uid"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("id"), knownvalue.StringExact("default/"+name)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("default")),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"environment": knownvalue.StringExact("test"),
					})),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.MapExact(map[string]knownvalue.Check{
						"example.com/note": knownvalue.StringExact("complete"),
					})),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("audiences"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.StringExact("api"),
						knownvalue.StringExact("vault"),
					})),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Int64Exact(700)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0).AtMapKey("api_version"), knownvalue.StringExact("v1")),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Secret")),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tokenPath, knownvalue.NotNull()),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_completeNameUpdatedMetadata(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.MapExact(map[string]knownvalue.Check{
						"environment": knownvalue.StringExact("updated"),
					})),
				},
			},
		},
	})
}

// The service account name comes from metadata.name, so generate_name leaves it empty and
// the request fails, as it does in SDKv2.
func TestAccKubernetesTokenRequestV1_completeGenerateName(t *testing.T) {
	prefix := "tf-acc-token-"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_completeGenerateName(prefix),
				ExpectError: regexp.MustCompile(`resource\s+name\s+may\s+not\s+be\s+empty`),
			},
		},
	})
}

// Every spec field is ForceNew in SDKv2: a change issues a new token.
func TestAccKubernetesTokenRequestV1_specRequiresReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	tokenChanges := statecheck.CompareValue(compare.ValuesDiffer())
	sameTokenAfterSpecRemoved := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_completeName(name),
				ConfigStateChecks: []statecheck.StateCheck{
					tokenChanges.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_completeNameAudiences(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					tokenChanges.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_completeNameExpirationSeconds(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					tokenChanges.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Int64Exact(800)),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_completeNameBoundObjectRef(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					tokenChanges.AddStateValue(tokenRequestV1Address, tokenPath),
					sameTokenAfterSpecRemoved.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact(name+"-other")),
				},
			},
			// spec is Optional+Computed: removing it from config keeps the prior spec, as
			// SDKv2 did, and the token stays. Only the dropped labels and annotations update.
			{
				Config: testAccKubernetesTokenRequestV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameTokenAfterSpecRemoved.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Int64Exact(800)),
				},
			},
		},
	})
}

// spec is Optional+Computed: removing it from config keeps the stored spec and token, as in
// SDKv2. Terraform proposes a prior bound_object_ref with its non-computed fields null when
// config omits spec, so this guards against an update that changes nothing on every plan.
func TestAccKubernetesTokenRequestV1_specRemovedFromConfig(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	sameToken := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_completeName(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_completeNameWithoutSpec(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("Secret")),
				},
			},
		},
	})
}

// SDKv2 sent no audiences for `audiences = []`, stored the server defaults, and then planned
// a replacement on every run. The framework stores the configured empty list.
func TestAccKubernetesTokenRequestV1_emptyAudiences(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	config := testAccKubernetesTokenRequestV1Config_emptyAudiences(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("audiences"), knownvalue.ListSizeExact(0)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, tokenPath, knownvalue.NotNull()),
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

// bound_object_ref fields are Optional without Computed: an unset one stays null.
func TestAccKubernetesTokenRequestV1_partialBoundObjectRef(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	sameToken := statecheck.CompareValue(compare.ValuesSame())
	boundObjectRef := tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("bound_object_ref").AtSliceIndex(0)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesTokenRequestV1Config_partialBoundObjectRef(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
					statecheck.ExpectKnownValue(tokenRequestV1Address, boundObjectRef.AtMapKey("kind"), knownvalue.StringExact("Secret")),
					statecheck.ExpectKnownValue(tokenRequestV1Address, boundObjectRef.AtMapKey("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(tokenRequestV1Address, boundObjectRef.AtMapKey("api_version"), knownvalue.Null()),
					statecheck.ExpectKnownValue(tokenRequestV1Address, boundObjectRef.AtMapKey("uid"), knownvalue.Null()),
				},
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_partialBoundObjectRefLabels(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameToken.AddStateValue(tokenRequestV1Address, tokenPath),
				},
			},
		},
	})
}

// Create against a service account that does not exist returns the API server's not-found
// error, as SDKv2 did.
func TestAccKubernetesTokenRequestV1_serviceAccountNotFound(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token-missing")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_serviceAccountNotFound(name),
				ExpectError: regexp.MustCompile(`serviceaccounts\s+"` + name + `"\s+not\s+found`),
			},
		},
	})
}

// The API server keeps no TokenRequest, and SDKv2 Read never called it. Deleting the service
// account out of band therefore recreates the service account and leaves the token request
// as it is.
func TestAccKubernetesTokenRequestV1_serviceAccountDisappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")
	config := testAccKubernetesTokenRequestV1Config_requiredOnly(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					if err := testAccTokenRequestV1DeleteServiceAccountOutOfBand("default", name); err != nil {
						t.Fatal(err)
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("kubernetes_service_account_v1.test", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(tokenRequestV1Address, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// expiration_seconds keeps the SDKv2 minimum of 600, checked at plan time.
func TestAccKubernetesTokenRequestV1_expirationSecondsBoundary(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_expirationSeconds(name, 599),
				ExpectError: regexp.MustCompile(`must\s+be\s+at\s+least\s+600`),
			},
			{
				Config: testAccKubernetesTokenRequestV1Config_expirationSeconds(name, 600),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(tokenRequestV1Address, tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Int64Exact(600)),
				},
			},
		},
	})
}

// spec and bound_object_ref keep SDKv2's MaxItems: 1.
func TestAccKubernetesTokenRequestV1_specSizeLimit(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_twoSpecs(name),
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+most\s+1\s+elements`),
			},
		},
	})
}

func TestAccKubernetesTokenRequestV1_boundObjectRefSizeLimit(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_twoBoundObjectRefs(name),
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+most\s+1\s+elements`),
			},
		},
	})
}

// An empty spec or bound_object_ref list would force a new token over state that holds the
// API server's values, where SDKv2 read zero blocks as omitted; null is the omitted form.
func TestAccKubernetesTokenRequestV1_emptyListsRejected(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_emptySpec(name),
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+least\s+1\s+elements`),
			},
			{
				Config:      testAccKubernetesTokenRequestV1Config_emptyBoundObjectRef(name),
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+least\s+1\s+elements`),
			},
		},
	})
}

func TestAccKubernetesTokenRequestV1_missingMetadata(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1Config_missingMetadata(),
				ExpectError: regexp.MustCompile(`(?s)(metadata.*required|Missing required argument|Missing Configuration for Required Attribute|Invalid Block|at least 1 elements)`),
			},
		},
	})
}

// The 4.0 breaking change: spec and bound_object_ref are attributes, so block syntax is
// rejected at plan time and nothing is created.
func TestAccKubernetesTokenRequestV1_specBlockSyntaxRejected(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-token")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTokenRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesTokenRequestV1SDKv2Config_basicName(name),
				ExpectError: regexp.MustCompile(`Unsupported\s+block\s+type`),
			},
		},
	})
}

func testAccKubernetesTokenRequestV1Config_basic(audiences string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "tokentest"
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [{
    audiences = %s
  }]
}
`, audiences)
}

func testAccKubernetesTokenRequestV1Config_requiredOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_metadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
    labels = {
      TestLabelOne = "one"
    }
    annotations = {
      TestAnnotationOne = "one"
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_metadataUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
    labels = {
      TestLabelOne = "uno"
      TestLabelTwo = "two"
    }
    annotations = {
      TestAnnotationTwo = "two"
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api", "vault"]
    expiration_seconds = 700
    bound_object_ref = [{
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.test.metadata.0.name
      uid         = kubernetes_secret_v1.test.metadata.0.uid
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeNameUpdatedMetadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "updated"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api", "vault"]
    expiration_seconds = 700
    bound_object_ref = [{
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.test.metadata.0.name
      uid         = kubernetes_secret_v1.test.metadata.0.uid
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeNameWithoutSpec(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeNameAudiences(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api"]
    expiration_seconds = 700
    bound_object_ref = [{
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.test.metadata.0.name
      uid         = kubernetes_secret_v1.test.metadata.0.uid
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeNameExpirationSeconds(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api"]
    expiration_seconds = 800
    bound_object_ref = [{
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.test.metadata.0.name
      uid         = kubernetes_secret_v1.test.metadata.0.uid
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeNameBoundObjectRef(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "other" {
  metadata {
    name = "%[1]s-other"
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name      = kubernetes_service_account_v1.test.metadata.0.name
    namespace = "default"
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api"]
    expiration_seconds = 800
    bound_object_ref = [{
      api_version = "v1"
      kind        = "Secret"
      name        = kubernetes_secret_v1.other.metadata.0.name
      uid         = kubernetes_secret_v1.other.metadata.0.uid
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    generate_name = %[1]q
    labels = {
      environment = "test"
    }
    annotations = {
      "example.com/note" = "complete"
    }
  }
  spec = [{
    audiences          = ["api", "vault"]
    expiration_seconds = 700
  }]
}
`, prefix)
}

func testAccKubernetesTokenRequestV1Config_emptyAudiences(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [{
    audiences = []
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_partialBoundObjectRef(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [{
    bound_object_ref = [{
      kind = "Secret"
      name = kubernetes_secret_v1.test.metadata.0.name
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_partialBoundObjectRefLabels(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
    labels = {
      TestLabelOne = "one"
    }
  }
  spec = [{
    bound_object_ref = [{
      kind = "Secret"
      name = kubernetes_secret_v1.test.metadata.0.name
    }]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_serviceAccountNotFound(name string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = %[1]q
  }
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_expirationSeconds(name string, seconds int) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = kubernetes_service_account_v1.test.metadata.0.name
  }
  spec = [{
    expiration_seconds = %[2]d
  }]
}
`, name, seconds)
}

func testAccKubernetesTokenRequestV1Config_twoSpecs(name string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec = [
    { audiences = ["api"] },
    { audiences = ["vault"] },
  ]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_twoBoundObjectRefs(name string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec = [{
    bound_object_ref = [
      { kind = "Secret", name = "one" },
      { kind = "Secret", name = "two" },
    ]
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_emptySpec(name string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec = []
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_emptyBoundObjectRef(name string) string {
	return fmt.Sprintf(`resource "kubernetes_token_request_v1" "test" {
  metadata {
    name = %[1]q
  }
  spec = [{
    audiences        = ["api"]
    bound_object_ref = []
  }]
}
`, name)
}

func testAccKubernetesTokenRequestV1Config_missingMetadata() string {
	return `resource "kubernetes_token_request_v1" "test" {
  spec = [{
    audiences = ["api"]
  }]
}
`
}
