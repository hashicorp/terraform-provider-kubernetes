// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/corev1"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	k8sv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Every test here uses testAccMuxProtoV6ProviderFactories: until the switch the muxed server
// serves kubernetes_secret_v1 from SDKv2, afterwards from the framework, so each test shows
// the framework keeps the SDKv2 behaviour it describes. The exceptions say "Framework only:
// SDKv2 cannot pass it" in their comment and name the accepted difference they check; they
// fail until the switch.

const secretV1Address = "kubernetes_secret_v1.test"

// State paths compared across steps with statecheck.CompareValue: the same uid means the
// object was not replaced, and the same resource_version means it was not modified. It does
// not show that no request was sent: a PATCH that changes nothing leaves resource_version as
// it was.
var (
	secretV1UIDPath             = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	secretV1ResourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
	secretV1NamePath            = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	secretV1LabelsPath          = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")
	secretV1AnnotationsPath     = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations")
)

// secretV1EmptyMap is a map that is known and has no keys, as opposed to null.
var secretV1EmptyMap = knownvalue.MapExact(map[string]knownvalue.Check{})

// TestAccKubernetesSecretV1_basic ports the SDKv2 test with its steps, configurations and
// assertions. Each in-place update also asserts the update action and the unchanged uid, and
// an import after each step shows the API holds what state says. The last step changes
// type, which replaces the Secret.
func TestAccKubernetesSecretV1_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_emptyData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					// data = {} is stored as {}; binary_data, not configured, is null.
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), secretV1EmptyMap),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					testAccCheckKubernetesSecretV1Exists(resourceName),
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
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// SDKv2 Read never sets wait_for_service_account_token, so an import leaves it
				// unset while state holds the configured or default value.
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"},
			},
			{
				Config: testAccKubernetesSecretV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					testAccCheckKubernetesSecretV1Exists(resourceName),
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
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(resourceName, "data.two", "second"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "first", "two": "second"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_modified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					testAccCheckKubernetesSecretV1Exists(resourceName),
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
					resource.TestCheckResourceAttr(resourceName, "data.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(resourceName, "data.two", "second"),
					resource.TestCheckResourceAttr(resourceName, "data.nine", "ninth"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "first", "two": "second", "nine": "ninth"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_noData(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					newUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), secretV1EmptyMap),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					testAccCheckKubernetesSecretV1Exists(resourceName),
					// The removed labels and annotations: SDKv2 stores {} after an update and
					// the framework null, an accepted difference, so only "no keys" is checked
					// here; TestAccKubernetesSecretV1_metadataMapsAsConfigured checks the shape.
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			// type is ForceNew: the Secret is replaced.
			{
				Config: testAccKubernetesSecretV1Config_typeSpecified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "admin"),
					resource.TestCheckResourceAttr(resourceName, "data.password", "password"),
					resource.TestCheckResourceAttr(resourceName, "type", "kubernetes.io/basic-auth"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "password": "password"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
		},
	})
}

// TestAccKubernetesSecretV1_completeName goes from the required arguments only, to every
// argument that can be set with name, then changes each mutable one, then returns to the
// required arguments. Every step is an in-place update of the same object.
func TestAccKubernetesSecretV1_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			// Required arguments only: type, immutable and wait_for_service_account_token take
			// their defaults, and data is computed from the empty Secret.
			{
				Config: testAccKubernetesSecretV1Config_requiredOnly(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					// Omitted maps are null; data (Optional+Computed) holds the empty map Read
					// returned.
					statecheck.ExpectKnownValue(resourceName, secretV1LabelsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, secretV1AnnotationsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), secretV1EmptyMap),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					resource.TestCheckResourceAttr(resourceName, "id", "default/"+name),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "0"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			// Every argument except generate_name (conflicts with name) and the write-only
			// ones (they conflict with data and binary_data).
			{
				Config: testAccKubernetesSecretV1Config_completeName(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// Both readable payload maps are sensitive, so the plan does not show
						// their values.
						plancheck.ExpectSensitiveValue(resourceName, tfjsonpath.New("data")),
						plancheck.ExpectSensitiveValue(resourceName, tfjsonpath.New("binary_data")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/team", "a"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/note", "first"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "admin"),
					resource.TestCheckResourceAttr(resourceName, "data.password", "s3cr3t"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.raw.bin", "3q2+7w=="),
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "false"),
					resource.TestCheckResourceAttr(resourceName, "timeouts.create", "2m"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"username": "admin",
						"password": "s3cr3t",
						"raw.bin":  "\xde\xad\xbe\xef",
					}),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// Read never sets wait_for_service_account_token, and an import cannot tell
				// binary_data keys from data keys: every live key lands in data.
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token", "binary_data", "data.%", "data.raw.bin"},
			},
			// Each mutable argument changes: in each map a plain key and a key with a "/"
			// change value, and a plain key and a "/" key are added; data and binary_data
			// change, wait and timeouts. The "/" keys go through the per-key patch path, whose
			// JSON pointer must escape the "/".
			{
				Config: testAccKubernetesSecretV1Config_completeNameUpdated(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "4"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "updated"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/team", "b"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/tier", "backend"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "4"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "updated"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/note", "second"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/owner", "platform"),
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name,
						map[string]string{"TestLabelOne": "updated", "TestLabelTwo": "two", "example.com/team": "b", "example.com/tier": "backend"},
						map[string]string{"TestAnnotationOne": "updated", "TestAnnotationTwo": "two", "example.com/note": "second", "example.com/owner": "platform"}),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "root"),
					resource.TestCheckResourceAttr(resourceName, "data.token", "abc"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.raw.bin", "AQID"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.extra.bin", "aGVsbG8="),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
					resource.TestCheckResourceAttr(resourceName, "timeouts.create", "3m"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"username":  "root",
						"token":     "abc",
						"raw.bin":   "\x01\x02\x03",
						"extra.bin": "hello",
					}),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// As above: Read never sets wait, and an import puts every key in data.
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token", "binary_data", "data.%", "data.raw.bin", "data.extra.bin"},
			},
			// Back to the required arguments: labels, annotations and binary_data are removed,
			// data is Optional+Computed and keeps its value, the rest return to defaults.
			{
				Config: testAccKubernetesSecretV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					// SDKv2 stores {} for the removed labels, annotations and binary_data; the
					// framework stores null, as configured. This test runs on both, so it
					// checks "no keys" only; _removedMapsAsConfigured checks the exact
					// framework value (null) for each of the three.
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "0"),
					// Every key, the "/" ones included, is gone from the live object.
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name, map[string]string{}, map[string]string{}),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "root"),
					resource.TestCheckResourceAttr(resourceName, "data.token", "abc"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "root", "token": "abc"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
		},
	})
}

// TestAccKubernetesSecretV1_completeGenerateName is _completeName with generate_name. The
// server-assigned name must stay known in the update plans, and no update replaces the
// object.
func TestAccKubernetesSecretV1_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-acc-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	namePattern := regexp.MustCompile("^" + prefix)
	nameMatchesPrefix := knownvalue.StringRegexp(namePattern)
	idMatchesPrefix := knownvalue.StringRegexp(regexp.MustCompile("^default/" + prefix))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameName := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameName.AddStateValue(resourceName, secretV1NamePath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(resourceName, "metadata.0.name", namePattern),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", prefix),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_completeGenerateName(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), idMatchesPrefix),
						plancheck.ExpectKnownValue(resourceName, secretV1NamePath, nameMatchesPrefix),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameName.AddStateValue(resourceName, secretV1NamePath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", prefix),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/team", "a"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/note", "first"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "false"),
					resource.TestCheckResourceAttr(resourceName, "timeouts.create", "2m"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"username": "admin",
						"password": "s3cr3t",
						"raw.bin":  "\xde\xad\xbe\xef",
					}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token", "binary_data", "data.%", "data.raw.bin"}, // see _completeName
			},
			{
				Config: testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), idMatchesPrefix),
						plancheck.ExpectKnownValue(resourceName, secretV1NamePath, nameMatchesPrefix),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameName.AddStateValue(resourceName, secretV1NamePath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "4"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.TestLabelOne", "updated"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/team", "b"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.example.com/tier", "backend"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "4"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.TestAnnotationOne", "updated"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/note", "second"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.example.com/owner", "platform"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "root"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
					resource.TestCheckResourceAttr(resourceName, "timeouts.create", "3m"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"username":  "root",
						"token":     "abc",
						"raw.bin":   "\x01\x02\x03",
						"extra.bin": "hello",
					}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token", "binary_data", "data.%", "data.raw.bin", "data.extra.bin"}, // see _completeName
			},
		},
	})
}

// TestAccKubernetesSecretV1_updateSingleArgument changes one argument per step, with name and
// with generate_name: an annotation, then timeouts.create, then wait_for_service_account_token.
// Each is an in-place update of the same object with the name known in the plan; the last two
// are state-only, so the object's resource_version does not change.
func TestAccKubernetesSecretV1_updateSingleArgument(t *testing.T) {
	for _, tc := range []struct {
		name      string
		nameField string
		config    func(nameValue, note, createTimeout string, wait bool) string
	}{
		{name: "name", nameField: "name", config: testAccKubernetesSecretV1Config_singleArgumentName},
		{name: "generateName", nameField: "generate_name", config: testAccKubernetesSecretV1Config_singleArgumentGenerateName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
			namePattern := regexp.MustCompile("^" + value + "$")
			if tc.nameField == "generate_name" {
				value += "-"
				namePattern = regexp.MustCompile("^" + value)
			}
			resourceName := secretV1Address
			liveData := map[string]string{"text": "value", "blob": "\x00\xff"}
			sameUID := statecheck.CompareValue(compare.ValuesSame())
			sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
			expectUpdate := []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
				plancheck.ExpectKnownValue(resourceName, secretV1NamePath, knownvalue.StringRegexp(namePattern)),
			}

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
				Steps: []resource.TestStep{
					{
						Config: tc.config(value, "first", "2m", false),
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(resourceName, secretV1UIDPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceName, "metadata.0."+tc.nameField, value),
							resource.TestCheckResourceAttr(resourceName, "type", "example.com/fixture"),
							resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "false"),
							resource.TestCheckResourceAttr(resourceName, "timeouts.create", "2m"),
							testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
							testAccCheckKubernetesSecretV1Data(resourceName, liveData),
						),
					},
					{
						Config: tc.config(value, "second", "2m", false),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: expectUpdate,
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(resourceName, secretV1UIDPath),
							sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.note", "second"),
							testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
							testAccCheckKubernetesSecretV1Data(resourceName, liveData),
						),
					},
					{
						Config: tc.config(value, "second", "3m", false),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: expectUpdate,
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(resourceName, secretV1UIDPath),
							sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceName, "timeouts.create", "3m"),
							testAccCheckKubernetesSecretV1Data(resourceName, liveData),
						),
					},
					{
						Config: tc.config(value, "second", "3m", true),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: expectUpdate,
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(resourceName, secretV1UIDPath),
							sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
							testAccCheckKubernetesSecretV1Data(resourceName, liveData),
						),
					},
				},
			})
		})
	}
}

// TestAccKubernetesSecretV1_immutable ports the SDKv2 test: with immutable = true a data
// change or immutable back to false replaces the Secret; false to true is in place.
func TestAccKubernetesSecretV1_immutable(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	newUID := statecheck.CompareValue(compare.ValuesDiffer())
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			// create an immutable secret
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, true, "password"),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
				),
			},
			// import the secret
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			// changing the data for the immutable secret will force recreate
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, true, "newpassword"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"SECRET": "newpassword"}),
				),
			},
			// change immutable back to false will force recreate
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, false, "password"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"SECRET": "password"}),
				),
			},
			// change immutable from false to true wont force recreate
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, true, "password"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					testAccCheckKubernetesSecretV1Immutable(resourceName, true),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableRequiresReplace covers the other CustomizeDiff cases:
// with immutable = true, a binary_data change and removing immutable (unset is false) each
// replace the Secret.
func TestAccKubernetesSecretV1_immutableRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_immutableBinaryData(name, "aGVsbG8gd29ybGQ="),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "greeting.bin": "hello world"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableBinaryData(name, "Z29vZGJ5ZQ=="),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "greeting.bin": "goodbye"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableRemoved(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
					testAccCheckKubernetesSecretV1Immutable(resourceName, false),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableBinaryDataRemoved: with immutable = true kept, removing
// a populated binary_data map is a binary_data change, so CustomizeDiff replaces the Secret
// (sequence force-new-immutable-binary_data-removed). The new Secret holds the data key and
// no binary key, and binary_data is null in state. Adding binary_data back replaces it again.
// An in-place update here would be refused by the API, which allows no data write to an
// immutable Secret.
func TestAccKubernetesSecretV1_immutableBinaryDataRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_immutableBinaryData(name, "aGVsbG8gd29ybGQ="),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Immutable(resourceName, true),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "greeting.bin": "hello world"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableBinaryDataRemoved(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					testAccCheckKubernetesSecretV1Immutable(resourceName, true),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableBinaryData(name, "aGVsbG8gd29ybGQ="),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Immutable(resourceName, true),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "greeting.bin": "hello world"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableMetadataUpdate: with immutable = true, omitting data
// (Optional+Computed) plans nothing, and a label or annotation change is an in-place update
// that must not write data (the API refuses any data write to an immutable Secret).
func TestAccKubernetesSecretV1_immutableMetadataUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	liveData := map[string]string{"username": "admin", "password": "s3cr3t", "greeting.bin": "hello world"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_immutableWithData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, liveData),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableDataOmitted(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.username", "admin"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutableDataOmittedWithMetadata(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// data and binary_data stay known and as they are: data planned as
						// unknown fails here.
						testAccExpectSecretV1Unchanged(resourceName, "data", "binary_data"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.note", "first"),
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableSetWithDataChange: CustomizeDiff looks at the prior value
// of immutable. Setting immutable = true together with a data change, on a Secret that is not
// immutable yet, is one in-place update that writes the new data and then locks it.
func TestAccKubernetesSecretV1_immutableSetWithDataChange(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, false, "password"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "immutable", "false"),
					testAccCheckKubernetesSecretV1Immutable(resourceName, false),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_immutable(name, true, "newpassword"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "immutable", "true"),
					resource.TestCheckResourceAttr(resourceName, "data.SECRET", "newpassword"),
					testAccCheckKubernetesSecretV1Immutable(resourceName, true),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"SECRET": "newpassword"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dotInName ports the SDKv2 test. The name is random here (the SDKv2
// test uses the fixed "dot.test"), so it cannot collide with the SDKv2 test on a shared
// cluster. A data change on the dotted name is then an in-place update.
func TestAccKubernetesSecretV1_dotInName(t *testing.T) {
	name := fmt.Sprintf("dot.test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dotInSecretName(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_dotInSecretNameWithData(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.name", name),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
		},
	})
}

// TestAccKubernetesSecretV1_generatedName ports the SDKv2 test, then adds a label: the update
// must be in place, with the server-assigned name known in the plan. A new
// generate_name then replaces the Secret.
func TestAccKubernetesSecretV1_generatedName(t *testing.T) {
	prefix := "tf-acc-test-gen-"
	newPrefix := "tf-acc-test-regen-"
	resourceName := secretV1Address
	namePattern := regexp.MustCompile("^" + prefix)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameName := statecheck.CompareValue(compare.ValuesSame())
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_generatedName(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameName.AddStateValue(resourceName, secretV1NamePath),
					statecheck.ExpectKnownValue(resourceName, secretV1LabelsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, secretV1AnnotationsPath, knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", prefix),
					resource.TestMatchResourceAttr(resourceName, "metadata.0.name", namePattern),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.uid"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_generatedNameWithLabel(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(resourceName, secretV1NamePath, knownvalue.StringRegexp(namePattern)),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameName.AddStateValue(resourceName, secretV1NamePath),
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", prefix),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "first", "two": "second"}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			// generate_name is ForceNew: a new prefix replaces the Secret under a new name.
			{
				Config: testAccKubernetesSecretV1Config_generatedNameWithLabel(newPrefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.generate_name", newPrefix),
					resource.TestMatchResourceAttr(resourceName, "metadata.0.name", regexp.MustCompile("^"+newPrefix)),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "first", "two": "second"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryData ports the SDKv2 test and checks the live bytes. Both
// changes are in-place updates.
func TestAccKubernetesSecretV1_binaryData(t *testing.T) {
	prefix := "tf-acc-test-gen-"
	resourceName := secretV1Address
	baseDir := testAccSecretV1SDKv2PackageDir(t)
	binary1 := testAccSecretV1Fixture(t, baseDir, "binary.data")
	binary2 := testAccSecretV1Fixture(t, baseDir, "binary2.data")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryData(prefix, baseDir),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "1"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": binary1}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryData2(prefix, baseDir),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "2"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": binary1, "two": binary2}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataCombined(prefix, baseDir),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "2"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"HOST": "127.0.0.1",
						"PORT": "80",
						"one":  binary1,
						"two":  binary2,
					}),
				),
			},
			// binary_data = {} removes every binary key from the object, a former binary key
			// comes back as a text key, and an empty data value is written as it is.
			{
				Config: testAccKubernetesSecretV1Config_binaryDataEmptied(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.one", "now text"),
					resource.TestCheckResourceAttr(resourceName, "data.empty", ""),
					resource.TestCheckNoResourceAttr(resourceName, "binary_data.one"),
					resource.TestCheckNoResourceAttr(resourceName, "binary_data.two"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"one":   "now text",
						"empty": "",
					}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_data_wo ports the SDKv2 test: write-only data reaches the API and
// never state; a revision bump writes it again in place.
func TestAccKubernetesSecretV1_data_wo(t *testing.T) {
	prefix := "tf-acc-test-gen-"
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		// Write-only arguments need Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_data_wo(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "data_wo_revision", "1"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data_wo.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "one"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_data_wo2(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "data_wo_revision", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data_wo.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "one", "two": "two"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_data_woChangeWithoutRevision: a data_wo change without a revision
// change plans nothing and writes nothing; the live value stays the first one.
func TestAccKubernetesSecretV1_data_woChangeWithoutRevision(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoRevision(name, "first", 1),
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"password": "first"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoRevision(name, "second", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"password": "first"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryData_wo ports the SDKv2 test and checks the live bytes.
func TestAccKubernetesSecretV1_binaryData_wo(t *testing.T) {
	prefix := "tf-acc-test-gen-"
	resourceName := secretV1Address
	baseDir := testAccSecretV1SDKv2PackageDir(t)
	binary1 := testAccSecretV1Fixture(t, baseDir, "binary.data")
	binary2 := testAccSecretV1Fixture(t, baseDir, "binary2.data")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryData_wo(prefix, baseDir),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo_revision", "1"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data_wo.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": binary1}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryData_wo2(prefix, baseDir),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo_revision", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "data_wo.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": binary1, "two": binary2}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_data_woRotation: the revision alone decides when data_wo is
// written. A new key with the same revision plans nothing and writes nothing; a new revision
// writes the whole map; a lower revision is a change too, and an empty map then empties the
// Secret. The payload never reaches state.
func TestAccKubernetesSecretV1_data_woRotation(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	writeOnlyNull := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
		statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoMap(name, 1, `one = "fixture-one"`),
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data_wo_revision", "1"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "fixture-one"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoMap(name, 1, `one = "fixture-one", two = "fixture-two"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				}, writeOnlyNull...),
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "fixture-one"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoMap(name, 2, `one = "fixture-one", two = "fixture-two"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data_wo_revision", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one": "fixture-one", "two": "fixture-two"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoMap(name, 1, ``),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data_wo_revision", "1"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryData_woRotation is _data_woRotation for binary_data_wo, with
// the live bytes checked.
func TestAccKubernetesSecretV1_binaryData_woRotation(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	writeOnlyNull := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
		statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 1, `"one.bin" = "AP8="`),
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo_revision", "1"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one.bin": "\x00\xff"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 1, `"one.bin" = "AP8=", "two.bin" = "/gA="`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				}, writeOnlyNull...),
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one.bin": "\x00\xff"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 2, `"one.bin" = "AP8=", "two.bin" = "/gA="`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo_revision", "2"),
					resource.TestCheckResourceAttr(resourceName, "binary_data.%", "0"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"one.bin": "\x00\xff", "two.bin": "\xfe\x00"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 1, ``),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				}, writeOnlyNull...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "binary_data_wo_revision", "1"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_service_account_token ports the SDKv2 test: Create waits for the
// token controller, data.token lands in state, and the controller's
// kubernetes.io/service-account.uid annotation is kept out of state.
func TestAccKubernetesSecretV1_service_account_token(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_service_account_token(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					resource.TestCheckResourceAttrSet(resourceName, "data.token"),
					// data.token in state is the token the controller wrote.
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckNoResourceAttr(resourceName, "metadata.0.annotations.kubernetes.io/service-account.uid"),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_serviceAccountTokenWithDataWo: a token Secret filled by the
// token controller, created with data_wo and data_wo_revision = 1 and the default wait. (It
// sets a label: with labels omitted, SDKv2 3.x showed a `labels = {}` change in the plan
// without refresh right after this create, a quirk this test is not about.)
// Create sends data_wo as stringData and waits for the controller's token. Read returns
// before the payload while a revision is set, so neither the configured key nor the token
// reaches state: data and binary_data stay null after the create and after a refresh, and
// the refreshed plan is empty. The live Secret holds the configured key and a token; the
// check reads them without printing either value.
func TestAccKubernetesSecretV1_serviceAccountTokenWithDataWo(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	liveHasKeyAndToken := func(s *terraform.State) error {
		secret, err := testAccKubernetesSecretV1Live(s, resourceName)
		if err != nil {
			return err
		}
		if string(secret.Data["note"]) != "configured" {
			return fmt.Errorf("%s: live key note is missing or holds another value", secret.Name)
		}
		if len(secret.Data["token"]) == 0 {
			return fmt.Errorf("%s: live Secret has no token", secret.Name)
		}
		return nil
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0), // write-only arguments
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_serviceAccountTokenDataWo(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(1)),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(resourceName, "data.token"),
					resource.TestCheckNoResourceAttr(resourceName, "data.note"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "true"),
					liveHasKeyAndToken,
				),
			},
			// The same configuration again: the plan, after a refresh, is empty, and state
			// still holds no payload.
			{
				Config: testAccKubernetesSecretV1Config_serviceAccountTokenDataWo(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(1)),
				},
				Check: liveHasKeyAndToken,
			},
		},
	})
}

// TestAccKubernetesSecretV1_serviceAccountTokenNoWait: with wait_for_service_account_token =
// false, Create returns without a token. The Secret is immutable, so the token controller
// cannot fill it in and the result is repeatable. A label change is then in place.
func TestAccKubernetesSecretV1_serviceAccountTokenNoWait(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_serviceAccountTokenNoWait(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "type", "kubernetes.io/service-account-token"),
					resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "false"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "0"),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_serviceAccountTokenNoWaitWithLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.app", "mig"),
			},
		},
	})
}

// TestAccKubernetesSecretV1_serviceAccountTokenWaitTimeout: an immutable token Secret never
// gets a token, so Create waits for timeouts.create (10s, not the 1m default) and fails.
//
// The Secret is created before the wait, so the failed apply leaves it in the cluster; a
// cleanup registered by name before the apply removes it whatever ends up in state. The time
// the step takes shows which timeout applied: well under the 1m default. The time from the
// Secret's creation to the end of the failed step shows the wait did not give up early: at
// least the configured 10s (less one second, as creationTimestamp has whole seconds).
func TestAccKubernetesSecretV1_serviceAccountTokenWaitTimeout(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var started time.Time

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", name+"-token")
					started = time.Now()
				},
				Config:      testAccKubernetesSecretV1Config_serviceAccountTokenWaitTimeout(name),
				ExpectError: regexp.MustCompile(`(?is)context\s+deadline\s+exceeded`),
			},
			// The failed step (plan, apply with a 10s wait) took less than the 1m default
			// timeout, and at least 10s passed after the Secret was created. The Secret
			// created before waiting is still there.
			{
				PreConfig: func() {
					if elapsed := time.Since(started); elapsed >= 45*time.Second {
						t.Fatalf("the create with timeouts.create = 10s took %s; the 1m default applied", elapsed)
					}
					secret, err := testAccKubernetesSecretV1GetByName("default", name+"-token")
					if err != nil {
						t.Fatalf("the Secret created before the wait is gone: %v", err)
					}
					if waited := time.Since(secret.CreationTimestamp.Time); waited < 9*time.Second {
						t.Fatalf("the create failed %s after the Secret was created; the 10s wait ended early", waited)
					}
				},
				Config: testAccKubernetesSecretV1Config_serviceAccountOnly(name),
			},
		},
	})
}

// TestAccKubernetesSecretV1_serviceAccountTokenWithDataWoWaitTimeout is
// _serviceAccountTokenWaitTimeout with data_wo and data_wo_revision = 1: SDKv2's Create waits
// for the token whatever the write-only arguments are, so an immutable token Secret that
// never gets a token fails at timeouts.create (10s) here too. The Secret created before the
// wait holds the configured key and no token, and at least the 10s passed after its creation.
// A Create that skipped the wait while a revision is set would succeed and fail this test.
func TestAccKubernetesSecretV1_serviceAccountTokenWithDataWoWaitTimeout(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var started time.Time

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0), // write-only arguments
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", name+"-token")
					started = time.Now()
				},
				Config:      testAccKubernetesSecretV1Config_serviceAccountTokenDataWoWaitTimeout(name),
				ExpectError: regexp.MustCompile(`(?is)context\s+deadline\s+exceeded`),
			},
			// The failed step took less than the 1m default timeout; the Secret created
			// before the wait is still there, with the configured key and without a token,
			// and it was created at least 10s (less creationTimestamp's whole second) before.
			{
				PreConfig: func() {
					if elapsed := time.Since(started); elapsed >= 45*time.Second {
						t.Fatalf("the create with timeouts.create = 10s took %s; the 1m default applied", elapsed)
					}
					secret, err := testAccKubernetesSecretV1GetByName("default", name+"-token")
					if err != nil {
						t.Fatalf("the Secret created before the wait is gone: %v", err)
					}
					if string(secret.Data["note"]) != "configured" {
						t.Fatalf("%s: live key note is missing or holds another value", secret.Name)
					}
					if _, ok := secret.Data["token"]; ok {
						t.Fatalf("%s: the never-ready Secret has a token", secret.Name)
					}
					if waited := time.Since(secret.CreationTimestamp.Time); waited < 9*time.Second {
						t.Fatalf("the create failed %s after the Secret was created; the 10s wait ended early", waited)
					}
				},
				Config: testAccKubernetesSecretV1Config_serviceAccountOnly(name),
			},
		},
	})
}

// TestAccKubernetesSecretV1_serviceAccountTokenWaitDefaultTimeout is
// _serviceAccountTokenWaitTimeout without a timeouts block: Create waits for the default
// create timeout, one minute in SDKv2 (schema.DefaultTimeout(1 * time.Minute)), and fails.
// The Secret's creationTimestamp shows the wait lasted about a minute: at least 55s (not the
// 10s of the other test, nor a shorter default) and at most 75s (not a longer default such as
// 90s); the time the whole step took is a coarse second bound. The test takes a little over a
// minute.
func TestAccKubernetesSecretV1_serviceAccountTokenWaitDefaultTimeout(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var started time.Time

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", name+"-token")
					started = time.Now()
				},
				Config:      testAccKubernetesSecretV1Config_serviceAccountTokenWaitDefaultTimeout(name),
				ExpectError: regexp.MustCompile(`(?is)context\s+deadline\s+exceeded`),
			},
			// The Secret created before waiting is still there. It was created at least 55s
			// before this step (the 1m wait, less creationTimestamp's whole seconds and some
			// slack) and at most 75s before it (the 1m wait plus the error report and the
			// start of this step, with CI slack; a 90s or longer default fails here), and the
			// failed step took less than 100s (the 1m wait plus plan and apply of two small
			// objects).
			{
				PreConfig: func() {
					elapsed := time.Since(started)
					secret, err := testAccKubernetesSecretV1GetByName("default", name+"-token")
					if err != nil {
						t.Fatalf("the Secret created before the wait is gone: %v", err)
					}
					waited := time.Since(secret.CreationTimestamp.Time)
					if waited < 55*time.Second {
						t.Fatalf("the create failed %s after the Secret was created; the default wait is 1m", waited)
					}
					if waited > 75*time.Second {
						t.Fatalf("the create failed %s after the Secret was created; the default wait is 1m, not longer", waited)
					}
					if elapsed >= 100*time.Second {
						t.Fatalf("the create without timeouts.create took %s; the default wait is 1m", elapsed)
					}
				},
				Config: testAccKubernetesSecretV1Config_serviceAccountOnly(name),
			},
		},
	})
}

// TestAccKubernetesSecretV1_identity ports the SDKv2 test.
func TestAccKubernetesSecretV1_identity(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_identity(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(
						resourceName, map[string]knownvalue.Check{
							"namespace":   knownvalue.StringExact("default"),
							"name":        knownvalue.StringExact(name),
							"api_version": knownvalue.StringExact("v1"),
							"kind":        knownvalue.StringExact("Secret"),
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

// TestAccKubernetesSecretV1_importIdentityWrongKindOrAPIVersion: an identity import whose
// kind is not "Secret" or whose api_version is not "v1" is refused at plan time (PlanOnly),
// and the Secret created outside Terraform is left as it was and not adopted. This is the
// house rule for identity import (migration guide 4.1, ImportState) and the review
// checklist's negative identity test.
// Framework only: SDKv2 cannot pass it. SDKv2 3.5.0 built "<namespace>/<name>" from the
// identity without comparing kind or api_version and imported the Secret (recorded in
// sequences invalid-import-identity-kind and invalid-import-identity-api-version); the parity
// gate needs an allowlist rule for the framework's plan-time error there.
func TestAccKubernetesSecretV1_importIdentityWrongKindOrAPIVersion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kind       string
		apiVersion string
	}{
		{name: "wrongKind", kind: "ConfigMap", apiVersion: "v1"},
		{name: "wrongAPIVersion", kind: "Secret", apiVersion: "apps/v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
			var uid string

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_12_0),
				},
				Steps: []resource.TestStep{
					{
						PreConfig: func() {
							uid = testAccKubernetesSecretV1CreateOutOfBand(t, "default", name, map[string]string{"username": "admin"})
						},
						PlanOnly:    true,
						Config:      testAccKubernetesSecretV1Config_identityImport(name, tc.kind, tc.apiVersion),
						ExpectError: regexp.MustCompile(`(?is)invalid\s+identity\s+import`),
					},
					// Nothing is managed. The Secret is the one created outside Terraform, with
					// its data; the fallback cleanup registered at creation deletes it.
					{
						PreConfig: func() {
							secret, err := testAccKubernetesSecretV1GetByName("default", name)
							if err != nil {
								t.Fatalf("the Secret created outside Terraform is gone: %v", err)
							}
							if string(secret.UID) != uid {
								t.Fatalf("the Secret was replaced: uid %s, want %s", secret.UID, uid)
							}
							if err := testAccSecretV1CompareData(secret, map[string]string{"username": "admin"}); err != nil {
								t.Fatal(err)
							}
						},
						Config: testAccKubernetesSecretV1Config_none(),
					},
				},
			})
		})
	}
}

// TestAccKubernetesSecretV1_importBlock imports with an import block by ID. Read never sets
// wait_for_service_account_token, so with the argument omitted the import plans the in-place
// change to its default true, as SDKv2 does. With wait_for_service_account_token = false
// configured, SDKv2 sees no difference from the unset value and the import is a no-op.
func TestAccKubernetesSecretV1_importBlock(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
			},
			{
				ResourceName:       resourceName,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithID,
				ExpectNonEmptyPlan: true,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("wait_for_service_account_token"), knownvalue.Bool(true)),
					},
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_importBlockNoWait(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.TestCheckResourceAttr(resourceName, "wait_for_service_account_token", "false"),
			},
			{
				ResourceName:    resourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
		},
	})
}

// TestAccKubernetesSecretV1_importBlockEmptyMetadataMaps imports, with an import block by ID,
// a Secret whose configuration says `labels = {}` and `annotations = {}` (and
// wait_for_service_account_token = false, so that argument plans nothing). The object has
// no labels or annotations, so the import stores null for both. The framework then plans the
// configured {}: a state-only update of exactly the two maps, never a replacement (accepted
// difference A3-import-empty-map). ImportStateVerify cannot show this: it drops empty maps
// before comparing.
// Framework only: SDKv2 cannot pass it. SDKv2 sees no difference between null and {} and
// plans nothing for this import (sequence empty-maps, import-then-plan: only the wait
// argument changed there, as it was not configured).
func TestAccKubernetesSecretV1_importBlockEmptyMetadataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_emptyMetadataMapsNoWait(name),
			},
			{
				ResourceName:       resourceName,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithID,
				ExpectNonEmptyPlan: true,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(resourceName, "metadata.0.labels", "metadata.0.annotations"),
						testAccExpectSecretV1PriorValue(resourceName, []string{"metadata", "0", "labels"}, nil),
						testAccExpectSecretV1PriorValue(resourceName, []string{"metadata", "0", "annotations"}, nil),
						plancheck.ExpectKnownValue(resourceName, secretV1LabelsPath, secretV1EmptyMap),
						plancheck.ExpectKnownValue(resourceName, secretV1AnnotationsPath, secretV1EmptyMap),
					},
				},
			},
		},
	})
}

// TestAccKubernetesSecretV1_importBlockEmptyDataMaps is _importBlockEmptyMetadataMaps for
// `data = {}` and `binary_data = {}` on a Secret with no data. Import cannot tell binary keys
// from data keys and has none to file under binary_data, so it stores binary_data as null,
// and the framework plans the configured {}: a state-only update of binary_data alone. data
// is read from the (empty) object as {}, as SDKv2 does, so it must not change.
// Framework only: SDKv2 cannot pass it (it plans nothing for this import). The binary_data
// update needs an allowlist rule (import_plan, path binary_data, null against {}), like the
// upgrade rule requested for _UpgradeFromSDKV2_emptyDataMaps.
func TestAccKubernetesSecretV1_importBlockEmptyDataMaps(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_emptyDataMapsNoWait(name),
			},
			{
				ResourceName:       resourceName,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithID,
				ExpectNonEmptyPlan: true,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(resourceName, "binary_data"),
						testAccExpectSecretV1PriorValue(resourceName, []string{"binary_data"}, nil),
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), secretV1EmptyMap),
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), secretV1EmptyMap),
					},
				},
			},
		},
	})
}

// TestAccKubernetesSecretV1_importInvalidID: an import ID without a namespace is rejected.
func TestAccKubernetesSecretV1_importInvalidID(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
			},
			{
				ResourceName:  secretV1Address,
				ImportState:   true,
				ImportStateId: name,
				ExpectError:   regexp.MustCompile(`(?is)(namespace/name|ID format|import ID|import identifier)`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_disappears: a Secret deleted outside Terraform is removed from
// state on refresh, and the next apply creates it again.
func TestAccKubernetesSecretV1_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Exists(resourceName),
					testAccKubernetesSecretV1DeleteOutOfBand("default", name),
				),
				// The refresh after apply finds the Secret gone, so the plan creates it again.
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_ignoreMetadata covers the provider's ignore_annotations and
// ignore_labels and the built-in *.kubernetes.io filter:
//   - keys added outside Terraform that match a pattern, or are under example.kubernetes.io,
//     do not show as drift;
//   - configured keys that match a pattern stay managed;
//   - an update of a managed key leaves the unmanaged keys on the live object.
func TestAccKubernetesSecretV1_ignoreMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	externalLabels := map[string]string{
		"ignored.example/external":    "yes",
		"example.kubernetes.io/owner": "outside",
	}
	externalAnnotations := map[string]string{
		"skip.example/external":       "yes",
		"example.kubernetes.io/owner": "outside",
	}
	updatedLiveLabels := map[string]string{
		"managed":                     "two",
		"ignored.example/configured":  "b",
		"ignored.example/external":    "yes",
		"example.kubernetes.io/owner": "outside",
	}
	updatedLiveAnnotations := map[string]string{
		"note":                        "two",
		"skip.example/configured":     "b",
		"skip.example/external":       "yes",
		"example.kubernetes.io/owner": "outside",
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_ignoreMetadata(name, "one", "a"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectMetadata(t, "default", name, externalLabels, externalAnnotations)
				},
				Config:   testAccKubernetesSecretV1Config_ignoreMetadata(name, "one", "a"),
				PlanOnly: true,
			},
			{
				Config: testAccKubernetesSecretV1Config_ignoreMetadata(name, "two", "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.managed", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.ignored.example/configured", "b"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.note", "two"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.annotations.skip.example/configured", "b"),
					// The live object holds the updated configured keys (also the ones that
					// match an ignore pattern) next to the external ones, and nothing else.
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name, updatedLiveLabels, updatedLiveAnnotations),
					testAccCheckKubernetesSecretV1StateMatchesLive(resourceName),
				),
			},
			// No import step: an import has no configuration to tell configured keys that
			// match an ignore pattern from external ones, so it filters both.
		},
	})
}

// TestAccKubernetesSecretV1_defaultsExplicit: writing out the defaults of type, immutable and
// wait_for_service_account_token, and removing them again, plans nothing (type is ForceNew,
// so a difference between unset and its default would replace the Secret).
func TestAccKubernetesSecretV1_defaultsExplicit(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_defaultsExplicit(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_importBlock(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(resourceName, secretV1ResourceVersionPath),
				},
			},
		},
	})
}

// TestAccKubernetesSecretV1_typeRequiresReplace: type is ForceNew with the default "Opaque".
// Removing a non-default type replaces the Secret, a user-defined type is kept as written (no
// validator), and a label change on it is in place.
func TestAccKubernetesSecretV1_typeRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	newUID := statecheck.CompareValue(compare.ValuesDiffer())
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_typeSpecified(name),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.TestCheckResourceAttr(resourceName, "type", "kubernetes.io/basic-auth"),
			},
			{
				Config: testAccKubernetesSecretV1Config_typeOmitted(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.TestCheckResourceAttr(resourceName, "type", "Opaque"),
			},
			{
				Config: testAccKubernetesSecretV1Config_customType(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.TestCheckResourceAttr(resourceName, "type", "example.com/fixture"),
			},
			{
				Config: testAccKubernetesSecretV1Config_customTypeWithLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "type", "example.com/fixture"),
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.app", "mig"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
		},
	})
}

// TestAccKubernetesSecretV1_metadataRequiresReplace: name and namespace are ForceNew. The
// namespace plan is not applied, so the other namespace need not exist; the rename is applied.
func TestAccKubernetesSecretV1_metadataRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_namespaced(name, "default"),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
			},
			{
				Config:             testAccKubernetesSecretV1Config_namespaced(name+"-renamed", "default"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
			{
				Config:             testAccKubernetesSecretV1Config_namespaced(name, name+"-other"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
			// Applying the rename creates the new Secret and deletes the old one.
			{
				Config: testAccKubernetesSecretV1Config_namespaced(name+"-renamed", "default"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "default/"+name+"-renamed"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin"}),
					testAccCheckKubernetesSecretV1Gone("default", name),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_typeEmptyString: type = "" has no validator. Create leaves the
// type out, so the API makes the Secret "Opaque", and from then on every plan replaces the
// Secret to get "" (type is ForceNew). That is SDKv2's behaviour (sequence type-empty-string),
// kept for parity. The test checks the plan after the refresh only: the value stored right
// after the create is not compared, since SDKv2 stored the API's "Opaque" where a framework
// provider has to store the planned "".
func TestAccKubernetesSecretV1_typeEmptyString(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:             testAccKubernetesSecretV1Config_typeEmpty(name),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Type("default", name, k8sv1.SecretTypeOpaque),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
				),
			},
			{
				Config:             testAccKubernetesSecretV1Config_typeEmpty(name),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
		},
	})
}

// TestAccKubernetesSecretV1_generateNameToName: switching from generate_name to an explicit
// name, and back, replaces the Secret each time (both are ForceNew), as SDKv2 does (sequence
// generate-name-to-name). The new object has the configured or a newly generated name, and
// the old one is gone.
func TestAccKubernetesSecretV1_generateNameToName(t *testing.T) {
	prefix := fmt.Sprintf("tf-acc-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	name := strings.TrimSuffix(prefix, "-")
	newUID := statecheck.CompareValue(compare.ValuesDiffer())
	// The generated name is captured to check, in the next step, that this object is gone
	// from the cluster; no plugin-testing built-in reads the cluster by a name from an
	// earlier step's state.
	var generated string
	replace := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(secretV1Address, "metadata.0.name", regexp.MustCompile("^"+prefix+"[a-z0-9]+$")),
					func(s *terraform.State) error {
						generated = s.RootModule().Resources[secretV1Address].Primary.Attributes["metadata.0.name"]
						return nil
					},
				),
			},
			{
				Config:           testAccKubernetesSecretV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, secretV1NamePath, knownvalue.StringExact(name)),
				},
				Check: func(s *terraform.State) error {
					return testAccCheckKubernetesSecretV1Gone("default", generated)(s)
				},
			},
			{
				Config:           testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replace},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(secretV1Address, "metadata.0.name", regexp.MustCompile("^"+prefix+"[a-z0-9]+$")),
					testAccCheckKubernetesSecretV1Gone("default", name),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataLineWrapped: a binary_data value that is valid base64
// with a line break. Create decodes it, and Read stores the canonical encoding, so every
// later plan shows an update of that key (sequence binary-data-line-wrapped). That is SDKv2's
// behaviour, kept for parity: the bytes in the Secret are right, the object is never replaced,
// and an update of another key also carries the binary key.
func TestAccKubernetesSecretV1_binaryDataLineWrapped(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// After a refresh, state holds the canonical, unwrapped encoding of the live bytes, which
	// is why the configured wrapped value shows as a change (checked in both steps).
	followUp := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.greeting.bin"),
		testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data", "greeting.bin"}, "aGVsbG8gd29ybGQ="),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:             testAccKubernetesSecretV1Config_binaryDataLineWrapped(name, "admin"),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.greeting.bin"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data", "greeting.bin"}, "aGVsbG8gd29ybGQ="),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin", "greeting.bin": "hello world"}),
			},
			{
				Config:             testAccKubernetesSecretV1Config_binaryDataLineWrapped(name, "root"),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.greeting.bin", "data.username"),
					},
					PostApplyPostRefresh: followUp,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "root", "greeting.bin": "hello world"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dataBinaryDataSameKey: the same key in data and binary_data. The
// create sends data as stringData, which wins, and Read files the key under binary_data only,
// so the next plan updates data.dup and binary_data.dup. Applying it sends binary_data's bytes,
// which win this time, and the plan after that still updates data.dup. That is SDKv2's
// behaviour (sequence data-binary-data-same-key), kept for parity; the object is never
// replaced.
func TestAccKubernetesSecretV1_dataBinaryDataSameKey(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// After a refresh, dup is filed under binary_data only (never in data), holding the
	// base64 of the bytes that won: "from-data" after the create, "from-binary" after the
	// update.
	fromDataPrior := []plancheck.PlanCheck{
		testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "dup"}, nil),
		testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data", "dup"}, "ZnJvbS1kYXRh"),
	}
	fromBinaryPrior := []plancheck.PlanCheck{
		testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "dup"}, nil),
		testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data", "dup"}, "ZnJvbS1iaW5hcnk="),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:             testAccKubernetesSecretV1Config_dataBinaryDataSameKey(name),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: append([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.dup", "data.dup"),
					}, fromDataPrior...),
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"dup": "from-data"}),
			},
			{
				Config:             testAccKubernetesSecretV1Config_dataBinaryDataSameKey(name),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.dup", "data.dup"),
					}, fromDataPrior...),
					PostApplyPostRefresh: append([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "data.dup"),
					}, fromBinaryPrior...),
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"dup": "from-binary"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dataOmitted: data is Optional+Computed. Omitting it after it was
// set plans nothing and keeps the live keys; a later label update changes only the labels
// (data stays known in the plan, not unknown) and resends nothing that would remove them.
// A key added outside Terraform while data is omitted is read into state, plans nothing and
// stays in the Secret.
func TestAccKubernetesSecretV1_dataOmitted(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	liveData := map[string]string{"username": "admin", "password": "s3cr3t"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_withData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, liveData),
			},
			{
				Config: testAccKubernetesSecretV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_requiredOnlyWithLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// data stays known and as it is: a "data (unknown)" path fails here.
						// (The label path itself differs: SDKv2 holds {} for the omitted
						// labels, the framework null.)
						testAccExpectSecretV1Unchanged(resourceName, "data", "binary_data"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
			// A key added outside Terraform while data is not configured: Read stores it, the
			// plan is empty, and the key stays in the Secret.
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectData(t, "default", name, map[string]string{"outside-key": "x"})
				},
				Config: testAccKubernetesSecretV1Config_requiredOnlyWithLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "3"),
					resource.TestCheckResourceAttr(resourceName, "data.outside-key", "x"),
					testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{
						"username": "admin", "password": "s3cr3t", "outside-key": "x",
					}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dataDrift: a key added outside Terraform shows as drift on its
// own (Read stores every live key that is not in binary_data), and so do a changed value and
// an added key together. Each time the refreshed prior state holds the injected values, the
// plan changes exactly the drifted keys, and the apply restores the configured map in place.
func TestAccKubernetesSecretV1_dataDrift(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	liveData := map[string]string{"username": "admin", "password": "s3cr3t"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_withData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
			},
			// Only a key added outside Terraform: no configured value changed, so the update
			// comes from the added key alone.
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectData(t, "default", name, map[string]string{"outside-key": "x"})
				},
				Config: testAccKubernetesSecretV1Config_withData(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(resourceName, "data.outside-key"),
						testAccExpectSecretV1PriorValue(resourceName, []string{"data", "outside-key"}, "x"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckNoResourceAttr(resourceName, "data.outside-key"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectData(t, "default", name, map[string]string{"password": "changed", "outside-key": "x"})
				},
				Config: testAccKubernetesSecretV1Config_withData(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(resourceName, "data.outside-key", "data.password"),
						testAccExpectSecretV1PriorValue(resourceName, []string{"data", "outside-key"}, "x"),
						testAccExpectSecretV1PriorValue(resourceName, []string{"data", "password"}, "changed"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(resourceName, "data.password", "s3cr3t"),
					testAccCheckKubernetesSecretV1Data(resourceName, liveData),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_invalidMetadata: invalid metadata is rejected at plan time. Every
// step is PlanOnly, so an error the API gives at apply time cannot satisfy it.
func TestAccKubernetesSecretV1_invalidMetadata(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_requiredOnly("Invalid_Name"),
				ExpectError: regexp.MustCompile(`(?is)RFC 1123 subdomain`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_requiredOnlyGenerateName("tf.acc-"),
				ExpectError: regexp.MustCompile(`(?is)must\s+not\s+contain\s+dots`),
			},
			{
				// Upper case and an underscore, no dot.
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_requiredOnlyGenerateName("tf-acc-Bad_Gen-"),
				ExpectError: regexp.MustCompile(`(?is)RFC\s+1123\s+label`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_label("tf-acc-test-invalid", "bad key!", "value"),
				ExpectError: regexp.MustCompile(`(?is)name\s+part\s+must\s+consist\s+of\s+alphanumeric\s+characters`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_label("tf-acc-test-invalid", "key", "bad value!"),
				ExpectError: regexp.MustCompile(`(?is)a\s+valid\s+label\s+must\s+be\s+an\s+empty\s+string\s+or\s+consist\s+of\s+alphanumeric\s+characters`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_annotation("tf-acc-test-invalid", "example.com/bad/key"),
				ExpectError: regexp.MustCompile(`(?is)a\s+qualified\s+name\s+must\s+consist\s+of\s+alphanumeric\s+characters`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_invalidWriteOnlyArguments: the write-only revisions must be at
// least 1 and need their write-only map, and each write-only map conflicts with its readable
// counterpart.
func TestAccKubernetesSecretV1_invalidWriteOnlyArguments(t *testing.T) {
	name := "tf-acc-test-invalid"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_dataWoRevision(name, "x", 0),
				ExpectError: regexp.MustCompile(`(?is)data_wo_revision.*at least.*1`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_binaryDataWoRevision(name, 0),
				ExpectError: regexp.MustCompile(`(?is)binary_data_wo_revision.*at least.*1`),
			},
			{
				// SDKv2's RequiredWith message, or the framework validator's message for the
				// same rule (the wording differs, the rule does not).
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_dataWoRevisionOnly(name),
				ExpectError: regexp.MustCompile("(?is)(all\\s+of\\s+`data_wo,data_wo_revision`\\s+must\\s+be\\s+specified|Attribute\\s+\"data_wo\"\\s+must\\s+be\\s+specified\\s+when\\s+\"data_wo_revision\"\\s+is\\s+specified)"),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_binaryDataWoRevisionOnly(name),
				ExpectError: regexp.MustCompile("(?is)(all\\s+of\\s+`binary_data_wo,binary_data_wo_revision`\\s+must\\s+be\\s+specified|Attribute\\s+\"binary_data_wo\"\\s+must\\s+be\\s+specified\\s+when\\s+\"binary_data_wo_revision\"\\s+is\\s+specified)"),
			},
			{
				// SDKv2's ConflictsWith message, or the framework validator's message.
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_dataAndDataWo(name),
				ExpectError: regexp.MustCompile(`(?is)("data_wo":\s+conflicts\s+with\s+data|Attribute\s+"data(_wo)?"\s+cannot\s+be\s+specified\s+when\s+"data(_wo)?"\s+is\s+specified)`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_binaryDataAndBinaryDataWo(name),
				ExpectError: regexp.MustCompile(`(?is)("binary_data_wo":\s+conflicts\s+with\s+binary_data|Attribute\s+"binary_data(_wo)?"\s+cannot\s+be\s+specified\s+when\s+"binary_data(_wo)?"\s+is\s+specified)`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_invalidBlocks: the metadata block is required and single, the
// computed metadata fields (uid, generation, resource_version) and id cannot be set, and
// timeouts accepts only a valid create duration. Every step is PlanOnly: these are
// configuration errors.
func TestAccKubernetesSecretV1_invalidBlocks(t *testing.T) {
	name := "tf-acc-test-invalid"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_missingMetadata(),
				ExpectError: regexp.MustCompile(`(?is)(Insufficient metadata blocks|metadata.*required|Missing required argument|at least 1)`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_twoMetadataBlocks(name),
				ExpectError: regexp.MustCompile(`(?is)(Too many metadata blocks|at most 1)`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_metadataUID(name),
				ExpectError: regexp.MustCompile(`(?is)(unconfigurable attribute|Invalid Configuration for Read-Only Attribute)`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_metadataGeneration(name),
				ExpectError: regexp.MustCompile(`(?is)(unconfigurable\s+attribute.*metadata\.0\.generation|Invalid Configuration for Read-Only Attribute)`),
			},
			{
				// SDKv2: "Can't configure a value for "metadata.0.resource_version"" (sequence
				// invalid-set-metadata-resource_version). The framework's read-only error is
				// followed by the configuration line that sets the field.
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_metadataResourceVersion(name),
				ExpectError: regexp.MustCompile(`(?is)(unconfigurable\s+attribute.*metadata\.0\.resource_version|Invalid\s+Configuration\s+for\s+Read-Only\s+Attribute.*resource_version)`),
			},
			{
				// SDKv2 has no id in its schema ("Invalid or unknown key"); a computed-only id
				// gets Terraform's read-only message. Either way the configuration is refused.
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_configuredID(name),
				ExpectError: regexp.MustCompile(`(?is)(Invalid\s+or\s+unknown\s+key|unconfigurable\s+attribute|Invalid Configuration for Read-Only Attribute)`),
			},
			{
				// SDKv2's message, or the framework timeouts validator's summary.
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_invalidCreateTimeout(name),
				ExpectError: regexp.MustCompile(`(?is)(Error\s+parsing\s+"create"\s+timeout|Invalid\s+Attribute\s+Value\s+Time\s+Duration)`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_updateTimeout(name),
				ExpectError: regexp.MustCompile(`(?is)Unsupported argument`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_invalidValues: errors SDKv2 surfaces at apply time. A binary_data
// value that is not base64 fails before any API call. The API refuses a data key with a
// space, a binary_data key with a slash, and a kubernetes.io/basic-auth Secret with neither
// username nor password. Each input first gets a PlanOnly step: the plan succeeds and is a
// create, as in SDKv2 (no plan-time validation of these values). The next step applies it
// and fails. None leaves a Secret behind: each following step first checks the cluster by
// name, since a failed create leaves nothing in state for CheckDestroy to look at.
func TestAccKubernetesSecretV1_invalidValues(t *testing.T) {
	base64Name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	keyName := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	binaryKeyName := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	basicAuthName := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	expectGone := func(name string) func() {
		return func() {
			if err := testAccCheckKubernetesSecretV1Gone("default", name)(nil); err != nil {
				t.Fatal(err)
			}
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig:          func() { testAccKubernetesSecretV1CleanupOutOfBand(t, "default", base64Name) },
				Config:             testAccKubernetesSecretV1Config_binaryDataValue(base64Name, "not base64!"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
			{
				Config:      testAccKubernetesSecretV1Config_binaryDataValue(base64Name, "not base64!"),
				ExpectError: regexp.MustCompile(`(?is)illegal\s+base64\s+data\s+at\s+input\s+byte`),
			},
			{
				PreConfig: func() {
					expectGone(base64Name)()
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", keyName)
				},
				Config:             testAccKubernetesSecretV1Config_dataKey(keyName, "bad key"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
			{
				Config:      testAccKubernetesSecretV1Config_dataKey(keyName, "bad key"),
				ExpectError: regexp.MustCompile(`(?is)a valid config key must consist of alphanumeric characters`),
			},
			{
				PreConfig: func() {
					expectGone(keyName)()
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", binaryKeyName)
				},
				Config:             testAccKubernetesSecretV1Config_binaryDataKey(binaryKeyName, "dir/file.bin"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
			{
				Config:      testAccKubernetesSecretV1Config_binaryDataKey(binaryKeyName, "dir/file.bin"),
				ExpectError: regexp.MustCompile(`(?is)data\[dir/file\.bin\].*a valid config key must consist of alphanumeric characters`),
			},
			{
				PreConfig: func() {
					expectGone(binaryKeyName)()
					testAccKubernetesSecretV1CleanupOutOfBand(t, "default", basicAuthName)
				},
				Config:             testAccKubernetesSecretV1Config_basicAuthWithoutCredentials(basicAuthName),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
			{
				Config:      testAccKubernetesSecretV1Config_basicAuthWithoutCredentials(basicAuthName),
				ExpectError: regexp.MustCompile(`(?is)data\[username\]:\s+Required\s+value`),
			},
			// Nothing to create: this step is here so its PreConfig can check the last name.
			{
				PreConfig: expectGone(basicAuthName),
				Config:    testAccKubernetesSecretV1Config_none(),
			},
		},
	})
}

// TestAccKubernetesSecretV1_nullMapValueRejected: a null value inside metadata.labels or
// metadata.annotations is rejected at plan time (PlanOnly steps). SDKv2 accepted it and
// dropped the key; the framework rejects it (accepted difference A1-null-map-value).
// The patterns match the validator's reason, which names the map element and says it is
// null ("Attribute metadata[0].labels["a"] value must be a string, got: <null>"). Neither
// phrase appears in the configuration Terraform echoes next to the error, which only says
// `a = null`.
// Framework only: SDKv2 cannot pass it.
func TestAccKubernetesSecretV1_nullMapValueRejected(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_nullLabelValue(name),
				ExpectError: regexp.MustCompile(`(?is)metadata\[0\]\.labels\["a"\]\s+value\s+must\s+be\s+a\s+string,\s+got:\s+<null>`),
			},
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_nullAnnotationValue(name),
				ExpectError: regexp.MustCompile(`(?is)metadata\[0\]\.annotations\["a"\]\s+value\s+must\s+be\s+a\s+string,\s+got:\s+<null>`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_nameAndGenerateNameRejected: setting both name and generate_name
// is rejected at plan time (a PlanOnly step). SDKv2 accepted it (the API ignores generate_name when name is
// set); the framework rejects it (an accepted breaking change). Framework only: SDKv2 cannot
// pass it.
func TestAccKubernetesSecretV1_nameAndGenerateNameRejected(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PlanOnly:    true,
				Config:      testAccKubernetesSecretV1Config_nameAndGenerateName(name),
				ExpectError: regexp.MustCompile(`(?is)(Invalid Attribute Combination|cannot be (set|used) together|conflicts? with)`),
			},
		},
	})
}

// TestAccKubernetesSecretV1_metadataMapsAsConfigured: the framework stores labels and
// annotations exactly as configured, {} for `labels = {}` and null when they are omitted, on
// create and after an update. Framework only: SDKv2 stores null for a configured {} at create
// and {} for omitted maps after an update. That state-only difference is accepted.
func TestAccKubernetesSecretV1_metadataMapsAsConfigured(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	omitted := "kubernetes_secret_v1.omitted"
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameOmittedUID := statecheck.CompareValue(compare.ValuesSame())
	// A function: each step needs its own AddStateValue. The uid of each Secret must not
	// change, so the update is in place for both.
	shapes := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
			sameOmittedUID.AddStateValue(omitted, secretV1UIDPath),
			statecheck.ExpectKnownValue(secretV1Address, secretV1LabelsPath, secretV1EmptyMap),
			statecheck.ExpectKnownValue(secretV1Address, secretV1AnnotationsPath, secretV1EmptyMap),
			statecheck.ExpectKnownValue(omitted, secretV1LabelsPath, knownvalue.Null()),
			statecheck.ExpectKnownValue(omitted, secretV1AnnotationsPath, knownvalue.Null()),
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesSecretV1Config_metadataMapsAsConfigured(name, "first"),
				ConfigStateChecks: shapes(),
			},
			{
				Config: testAccKubernetesSecretV1Config_metadataMapsAsConfigured(name, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(omitted, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: shapes(),
			},
		},
	})
}

// TestAccKubernetesSecretV1_removedMapsAsConfigured: removing populated labels, annotations
// and binary_data from the configuration leaves each of them null in state, as configured, in
// one in-place update of the same object; data (Optional+Computed) keeps the live keys.
// Framework only: SDKv2 cannot pass it. SDKv2 stores {} for each removed map. For labels and
// annotations the framework's null is the accepted difference A3-state-empty-map; for
// binary_data (Optional, not Computed) Terraform requires the planned and stored value to be
// the configured null, which needs the same kind of allowlist rule (state, path binary_data,
// null against {}, as configured).
func TestAccKubernetesSecretV1_removedMapsAsConfigured(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resourceName := secretV1Address
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_completeName(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_requiredOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceName, secretV1UIDPath),
					statecheck.ExpectKnownValue(resourceName, secretV1LabelsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, secretV1AnnotationsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"username": knownvalue.StringExact("admin"),
						"password": knownvalue.StringExact("s3cr3t"),
					})),
				},
				Check: testAccCheckKubernetesSecretV1Data(resourceName, map[string]string{"username": "admin", "password": "s3cr3t"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_externalMetadata: labels and annotations added outside Terraform.
// Keys matching the provider's ignore_labels / ignore_annotations patterns, and keys under
// example.kubernetes.io, are filtered; other keys, including those under the exempt
// app.kubernetes.io domain, show as drift and the next apply removes them while the filtered
// keys stay. Then Terraform adds its first label and annotation: with nothing in state for
// either map, SDKv2 writes each map whole, which replaces the live map and drops the filtered
// external keys too. That is SDKv2's behaviour, kept for parity.
func TestAccKubernetesSecretV1_externalMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	filteredLabels := map[string]string{
		"ignored.example/external":    "yes",
		"example.kubernetes.io/owner": "outside",
	}
	filteredAnnotations := map[string]string{
		"skip.example/external":       "yes",
		"example.kubernetes.io/owner": "outside",
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_externalMetadataUnmanaged(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectMetadata(t, "default", name,
						map[string]string{
							"ignored.example/external":    "yes",
							"example.kubernetes.io/owner": "outside",
							"outside.example/external":    "yes",
						},
						map[string]string{
							"skip.example/external":       "yes",
							"example.kubernetes.io/owner": "outside",
							"app.kubernetes.io/part-of":   "outside",
						})
				},
				Config: testAccKubernetesSecretV1Config_externalMetadataUnmanaged(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.%", "0"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.%", "0"),
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name, filteredLabels, filteredAnnotations),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_externalMetadataFirstKeys(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.%", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.annotations.note", "first"),
					testAccCheckKubernetesSecretV1LiveMetadataExact("default", name,
						map[string]string{"app": "mig"},
						map[string]string{"note": "first"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableWriteOnlyRevision: on an immutable Secret a write-only
// revision change is an in-place update, not a replacement (only data, binary_data and
// immutable replace an immutable Secret). With the same bytes the write succeeds; with other
// bytes the API refuses it, and the Secret keeps its object and bytes.
func TestAccKubernetesSecretV1_immutableWriteOnlyRevision(t *testing.T) {
	for _, tc := range []struct {
		attribute string
		config    func(name string, revision int, value string) string
		value     string // as configured
		live      string // as stored by the API
		other     string // another configured value
	}{
		{attribute: "data_wo", config: testAccKubernetesSecretV1Config_immutableDataWo, value: "s3cr3t", live: "s3cr3t", other: "n3w-s3cr3t"},
		{attribute: "binary_data_wo", config: testAccKubernetesSecretV1Config_immutableBinaryDataWo, value: "AAEC", live: "\x00\x01\x02", other: "AQID"},
	} {
		t.Run(tc.attribute, func(t *testing.T) {
			name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
			sameUID := statecheck.CompareValue(compare.ValuesSame())
			live := map[string]string{"value": tc.live}
			update := []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
			}

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_11_0),
				},
				Steps: []resource.TestStep{
					{
						Config: tc.config(name, 1, tc.value),
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							testAccCheckKubernetesSecretV1Immutable(secretV1Address, true),
							testAccCheckKubernetesSecretV1Data(secretV1Address, live),
						),
					},
					// Other bytes under a new revision: planned in place, not applied here.
					{
						Config:             tc.config(name, 2, tc.other),
						PlanOnly:           true,
						ExpectNonEmptyPlan: true,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PostApplyPreRefresh: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
							},
							PostApplyPostRefresh: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
							},
						},
					},
					// The same bytes under a new revision: the write is accepted.
					{
						Config: tc.config(name, 2, tc.value),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: update,
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(secretV1Address, tc.attribute+"_revision", "2"),
							testAccCheckKubernetesSecretV1Data(secretV1Address, live),
						),
					},
					// Other bytes under a new revision: the API refuses the write.
					{
						Config:      tc.config(name, 3, tc.other),
						ExpectError: regexp.MustCompile(`(?is)field\s+is\s+immutable\s+when\s+.immutable.\s+is\s+set`),
					},
					// The refused write changed nothing live.
					{
						PreConfig: func() {
							if err := testAccCheckKubernetesSecretV1DataByName("default", name, live)(nil); err != nil {
								t.Fatal(err)
							}
						},
						Config: tc.config(name, 3, tc.other),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
							},
						},
						ConfigStateChecks: []statecheck.StateCheck{
							sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
						},
						Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
					},
				},
			})
		})
	}
}

// TestAccKubernetesSecretV1_immutableEmptyMaps: on an immutable Secret, going from an omitted
// data or binary_data to {} and back does not replace the Secret, leaves its resource_version
// unchanged and keeps the live data. (An unchanged resource_version does not show that no
// request was sent; the parity recording counts writes.)
// For data (Optional+Computed) this plans no change at all, as in SDKv2. binary_data is
// Optional only, so Terraform requires the plan to hold the configured value: going between
// null and {} shows an in-place update of binary_data alone that only changes state.
// SDKv2 planned no change here because its type system treats null and {} as the same value.
// Framework only: SDKv2 cannot pass it. The binary_data update is the maintainer's decision
// for sequence immutable-binary_data-null-vs-empty (a state-only update of binary_data, null
// against {}, as configured); everything else in the test is SDKv2's behaviour.
func TestAccKubernetesSecretV1_immutableEmptyMaps(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	dataAddress := "kubernetes_secret_v1.data"
	binaryAddress := "kubernetes_secret_v1.binary"
	sameDataVersion := statecheck.CompareValue(compare.ValuesSame())
	sameBinaryVersion := statecheck.CompareValue(compare.ValuesSame())
	stateOnlyUpdate := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(dataAddress, plancheck.ResourceActionNoop),
		plancheck.ExpectResourceAction(binaryAddress, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(binaryAddress, "binary_data"),
	}
	// A function: each step needs its own AddStateValue.
	unchanged := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameDataVersion.AddStateValue(dataAddress, secretV1ResourceVersionPath),
			sameBinaryVersion.AddStateValue(binaryAddress, secretV1ResourceVersionPath),
		}
	}
	live := resource.ComposeAggregateTestCheckFunc(
		testAccCheckKubernetesSecretV1Data(dataAddress, map[string]string{"greeting.bin": "hello world"}),
		testAccCheckKubernetesSecretV1Data(binaryAddress, map[string]string{"username": "admin", "password": "s3cr3t"}),
	)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesSecretV1Config_immutableMapsOmitted(name),
				ConfigStateChecks: unchanged(),
				Check:             live,
			},
			{
				Config:            testAccKubernetesSecretV1Config_immutableMapsEmpty(name),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: stateOnlyUpdate},
				ConfigStateChecks: unchanged(),
				Check:             live,
			},
			{
				Config:            testAccKubernetesSecretV1Config_immutableMapsOmitted(name),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: stateOnlyUpdate},
				ConfigStateChecks: unchanged(),
				Check:             live,
			},
		},
	})
}

// TestAccKubernetesSecretV1_nullDataValueAccepted: a null value inside data or binary_data is
// accepted, as in SDKv2: the key is left out of the Secret and the create succeeds. (A null
// inside labels or annotations is rejected; see _nullMapValueRejected.)
func TestAccKubernetesSecretV1_nullDataValueAccepted(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_nullDataValue(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("kubernetes_secret_v1.data", "data.username", "admin"),
					testAccCheckKubernetesSecretV1Data("kubernetes_secret_v1.data", map[string]string{"username": "admin"}),
					resource.TestCheckResourceAttr("kubernetes_secret_v1.binary", "binary_data.greeting.bin", "aGVsbG8="),
					testAccCheckKubernetesSecretV1Data("kubernetes_secret_v1.binary", map[string]string{"greeting.bin": "hello"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_writeOnlyIndependentRevisions: data_wo and binary_data_wo each
// have their own revision. Changing one revision writes the whole data of the Secret from
// that write-only map alone, so the keys from the other write-only map are dropped from the
// live object. That is what SDKv2 does (Update replaces /data, and neither write-only map is
// in state); the test keeps it for parity.
func TestAccKubernetesSecretV1_writeOnlyIndependentRevisions(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// A function: each step needs its own sameUID.AddStateValue.
	writeOnlyNull := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesSecretV1Config_dualWriteOnly(name, 1, "one", 1, "AAEC"),
				ConfigStateChecks: writeOnlyNull(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"text": "one", "frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dualWriteOnly(name, 2, "two", 1, "AAEC"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "data_wo_revision"),
					},
				},
				ConfigStateChecks: writeOnlyNull(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"text": "two"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dualWriteOnly(name, 2, "two", 2, "AQID"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data_wo_revision"),
					},
				},
				ConfigStateChecks: writeOnlyNull(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x01\x02\x03"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_data_woRotationWithBinaryData: data_wo next to a readable
// binary_data. A data_wo change without a new revision writes nothing; a label change writes
// the label only (the stale data_wo value is not sent); a new revision writes data_wo and
// keeps binary_data. binary_data stays in state, data_wo never reaches it.
func TestAccKubernetesSecretV1_data_woRotationWithBinaryData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	// A function: each step needs its own sameUID.AddStateValue.
	stateShape := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.MapExact(map[string]knownvalue.Check{
				"frame": knownvalue.StringExact("AAEC"),
			})),
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoWithBinaryData(name, "initial", 1, "one"),
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				}, stateShape()...),
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"marker": "one", "frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoWithBinaryData(name, "initial", 1, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: append([]statecheck.StateCheck{
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				}, stateShape()...),
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"marker": "one", "frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoWithBinaryData(name, "updated", 1, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "metadata.0.labels.phase"),
					},
				},
				ConfigStateChecks: stateShape(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.phase", "updated"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"marker": "one", "frame": "\x00\x01\x02"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoWithBinaryData(name, "updated", 2, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "data_wo_revision"),
					},
				},
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"marker": "two", "frame": "\x00\x01\x02"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryData_woRotationWithData: binary_data_wo next to a readable
// data map. While binary_data_wo_revision is set SDKv2 ignores data completely: it is not
// written on create, a change to it plans nothing, and drift on the live key is not read. A
// new revision writes binary_data_wo alone. This is SDKv2's behaviour, kept for parity.
// One difference: SDKv2 stored data as null. A framework provider must store the data
// configured at create (Terraform requires the plan to equal a non-null configuration when
// there is no prior state), so state holds data = { endpoint = "local" } in every step,
// including after the configuration changes to "remote" (the prior value is kept, which is
// SDKv2's no-op plan). The live checks still require that data is never written.
// Framework only: SDKv2 cannot pass it. The data value in state is the maintainer's decision
// for sequence binary-data-wo-rotate-with-data (state, path data); everything else in the
// test is SDKv2's behaviour.
func TestAccKubernetesSecretV1_binaryData_woRotationWithData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// A function: each step needs its own sameUID.AddStateValue.
	stateShape := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
			statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
				"endpoint": knownvalue.StringExact("local"),
			})),
		}
	}
	noop := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "local", 1, "AAEC"),
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x00\x01\x02"}),
			},
			{
				Config:            testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "local", 1, "AQID"),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: noop},
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "local", 2, "AQID"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data_wo_revision"),
					},
				},
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x01\x02\x03"}),
			},
			{
				Config:            testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "remote", 2, "AQID"),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: noop},
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x01\x02\x03"}),
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectData(t, "default", name, map[string]string{"endpoint": "drifted"})
				},
				Config:            testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "remote", 2, "AQID"),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: noop},
				ConfigStateChecks: stateShape(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x01\x02\x03", "endpoint": "drifted"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryData_woUnknownRevisionWithData: a binary_data_wo_revision
// known only at apply, next to a data that changes. Terraform plans twice, once with the
// revision unknown and once at apply with it known, and a provider may not change a known
// planned value between the two ("Provider produced inconsistent final plan"). At apply the
// revision is 2, so data is suppressed (prior value kept, as in
// TestAccKubernetesSecretV1_binaryData_woRotationWithData); the first plan must keep it too.
// SDKv2's own first plan showed the configured data, but it applied the suppressed plan.
func TestAccKubernetesSecretV1_binaryData_woUnknownRevisionWithData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	priorData := knownvalue.MapExact(map[string]knownvalue.Check{"endpoint": knownvalue.StringExact("local")})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoWithData(name, "local", 1, "AAEC"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), priorData),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoUnknownRevisionWithData(name, "remote", "AQID"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1Address, tfjsonpath.New("binary_data_wo_revision")),
						plancheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), priorData),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), priorData),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo_revision"), knownvalue.Int64Exact(2)),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame": "\x01\x02\x03"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_data_woUnknownRevisionRemoved: data omitted, and a data_wo_revision
// that is unknown at plan time and null at apply, on a Secret whose stored revision is 1. At
// apply the revision is removed, so Update writes data_wo again (SDKv2's HasChange on the
// revision) and data is read back from the Secret: the first plan must plan data unknown, not
// its prior value ("Provider produced inconsistent final plan").
func TestAccKubernetesSecretV1_data_woUnknownRevisionRemoved(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoRevision(name, "first", 1),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "first"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoUnknownRevisionRemoved(name, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretV1Address, tfjsonpath.New("data_wo_revision")),
						plancheck.ExpectUnknownValue(secretV1Address, tfjsonpath.New("data")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(0)),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"password": knownvalue.StringExact("second"),
					})),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "second"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_writeOnlyWithoutRevision: a write-only map without its revision
// is accepted and never written: the Secret is created empty, and nothing reaches state.
func TestAccKubernetesSecretV1_writeOnlyWithoutRevision(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	dataAddress := "kubernetes_secret_v1.data"
	binaryAddress := "kubernetes_secret_v1.binary"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_writeOnlyWithoutRevision(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(dataAddress, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(dataAddress, tfjsonpath.New("data_wo_revision"), knownvalue.Null()),
					statecheck.ExpectKnownValue(dataAddress, tfjsonpath.New("data"), secretV1EmptyMap),
					statecheck.ExpectKnownValue(binaryAddress, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(binaryAddress, tfjsonpath.New("binary_data_wo_revision"), knownvalue.Null()),
					statecheck.ExpectKnownValue(binaryAddress, tfjsonpath.New("binary_data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(binaryAddress, tfjsonpath.New("data"), secretV1EmptyMap),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesSecretV1Data(dataAddress, map[string]string{}),
					testAccCheckKubernetesSecretV1Data(binaryAddress, map[string]string{}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dataToDataWo: data replaced by data_wo with a revision is one
// in-place update that writes the data of the Secret from data_wo alone (keys only in the old
// data are dropped). data in state keeps the old value: while a revision is set it is neither
// planned nor read.
func TestAccKubernetesSecretV1_dataToDataWo(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWithLabels(name, "s3cr3t"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin", "password": "s3cr3t"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWoRevision(name, "n3w-s3cr3t", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "data_wo_revision"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data_wo_revision", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "2"),
					resource.TestCheckResourceAttr(secretV1Address, "data.password", "s3cr3t"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "n3w-s3cr3t"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_dataWoToData: data_wo replaced by data. The first apply removes
// the revision and writes /data from the old data in state, which is null, so the Secret is
// emptied and the next plan shows data again. The second apply writes data. This is SDKv2's
// behaviour (two applies to converge), kept for parity.
func TestAccKubernetesSecretV1_dataWoToData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoRevision(name, "s3cr3t", 1),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"), knownvalue.Null()),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "s3cr3t"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWithLabels(name, "plain"),
				// The refreshed plan after the apply shows the change again. State holds the
				// configured data, so the plan without refresh is empty and is not checked.
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectNonEmptyPlan: true,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{}),
			},
			{
				Config: testAccKubernetesSecretV1Config_dataWithLabels(name, "plain"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "2"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin", "password": "plain"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataToBinaryDataWoAndBack: binary_data replaced by
// binary_data_wo writes the new bytes and keeps data. Going back to binary_data takes two
// applies, as in SDKv2: the first removes the binary key (the old binary_data in state is
// empty) and the next plan shows it again; the second writes it.
func TestAccKubernetesSecretV1_binaryDataToBinaryDataWoAndBack(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryModeSwitch(name, "AAEC"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"endpoint": "local", "frame": "\x00\x01\x02"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryModeSwitchWo(name, 1, "AQID"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data.endpoint", "local"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"endpoint": "local", "frame": "\x01\x02\x03"}),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryModeSwitch(name, "AgME"),
				// The refreshed plan after the apply shows the change again. State holds the
				// configured binary_data, so the plan without refresh is empty and is not checked.
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectNonEmptyPlan: true,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"endpoint": "local"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryModeSwitch(name, "AgME"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "binary_data.frame", "AgME"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"endpoint": "local", "frame": "\x02\x03\x04"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_importBinaryData: a Secret created outside Terraform with a text
// key and a binary key is imported with an import block. An import cannot tell binary keys
// from text keys, so every live key lands in data; the import plan then moves the binary key
// to binary_data (an in-place change; the bytes stay as they are), and the object is the one
// created outside Terraform.
func TestAccKubernetesSecretV1_importBinaryData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var uid string
	live := map[string]string{"username": "admin", "raw.bin": "hello"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					uid = testAccKubernetesSecretV1CreateOutOfBand(t, "default", name, live)
				},
				Config: testAccKubernetesSecretV1Config_importBinaryData(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						// What the import stored: raw.bin in data, no binary_data, and
						// wait_for_service_account_token unset.
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data", "data.raw.bin", "wait_for_service_account_token"),
						// The imported values themselves, before this plan changes them: the
						// binary key's bytes are in data as text, and binary_data is null.
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "raw.bin"}, "hello"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "username"}, "admin"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data"}, nil),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "data.username", "admin"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "binary_data.raw.bin", "aGVsbG8="),
					testAccCheckKubernetesSecretV1Data(secretV1Address, live),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_importBinaryDataWithLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.app", "mig"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, live),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_importBinaryDataImmutable: importing an immutable Secret into a
// configuration that has its binary key under binary_data. The import puts every key in data
// (binary_data null), so the configuration differs in binary_data and data, and with the
// imported immutable = true that is a replacement (destroy before create), as SDKv2 planned
// (sequence force-new-immutable-binary_data, import-then-plan). The steps are PlanOnly: the
// replacement is checked, not applied. The fallback cleanup deletes the Secret.
func TestAccKubernetesSecretV1_importBinaryDataImmutable(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	live := map[string]string{"username": "admin", "raw.bin": "hello"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					testAccKubernetesSecretV1CreateOutOfBandImmutable(t, "default", name, live)
				},
				Config:             testAccKubernetesSecretV1Config_importBinaryDataImmutable(name),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "raw.bin"}, "hello"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data"}, nil),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"immutable"}, true),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "raw.bin"}, "hello"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data"}, nil),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"immutable"}, true),
					},
				},
			},
			// The plan changed nothing in the cluster.
			{
				PreConfig: func() {
					if err := testAccCheckKubernetesSecretV1DataByName("default", name, live)(nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccKubernetesSecretV1Config_none(),
			},
		},
	})
}

// TestAccKubernetesSecretV1_importDataWo: a Secret created outside Terraform is imported with
// an import block into a configuration that sets its key through data_wo with
// data_wo_revision = 1, and the configured bytes differ from the live ones. The import reads
// the live key into data (no revision is stored yet), so the plan is an in-place update of
// data_wo_revision (and wait_for_service_account_token, unset by an import). The apply
// writes the configured bytes to the same object. State keeps the imported data map: SDKv2's
// Read returns before the payload once a revision is set, and data is Optional+Computed, so
// the stale map stays (a quirk kept for parity) and no later plan shows it.
func TestAccKubernetesSecretV1_importDataWo(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var uid string
	config := testAccKubernetesSecretV1Config_importDataWo(name)
	importedData := statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"),
		knownvalue.MapExact(map[string]knownvalue.Check{"password": knownvalue.StringExact("old")}))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0), // write-only arguments
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					uid = testAccKubernetesSecretV1CreateOutOfBand(t, "default", name, map[string]string{"password": "old"})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "data_wo_revision", "wait_for_service_account_token"),
						// What the import stored: the live key in data, no revision.
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "password"}, "old"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data"}, nil),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data_wo_revision"}, nil),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data_wo_revision"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
					// SDKv2 keeps what the import stored in data: Read skips the payload once a
					// revision is set, and data is computed. The live bytes are the new ones.
					importedData,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "new"}),
				),
			},
			// The same configuration again plans nothing, and the live bytes stay.
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{importedData},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "new"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_importBinaryDataWo is _importDataWo for binary_data_wo with
// binary_data_wo_revision = 1: the import reads the live key into data, the plan is an
// in-place update of binary_data_wo_revision (and wait_for_service_account_token), and the
// apply writes the configured bytes to the same object (they replace the imported data key of
// the same name, which SDKv2 resends). State keeps the imported data map, as in _importDataWo.
func TestAccKubernetesSecretV1_importBinaryDataWo(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	var uid string
	config := testAccKubernetesSecretV1Config_importBinaryDataWo(name)
	importedData := statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("data"),
		knownvalue.MapExact(map[string]knownvalue.Check{"frame.bin": knownvalue.StringExact("old-frame")}))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0), // write-only arguments
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					uid = testAccKubernetesSecretV1CreateOutOfBand(t, "default", name, map[string]string{"frame.bin": "old-frame"})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data_wo_revision", "wait_for_service_account_token"),
						// What the import stored: the live key in data, no revision.
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"data", "frame.bin"}, "old-frame"),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data"}, nil),
						testAccExpectSecretV1PriorValue(secretV1Address, []string{"binary_data_wo_revision"}, nil),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data_wo_revision"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.Null()),
					// SDKv2 keeps what the import stored in data: Read skips the payload once a
					// revision is set, and data is computed. The live bytes are the new ones.
					importedData,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame.bin": "new-frame"}),
				),
			},
			// The same configuration again plans nothing, and the live bytes stay.
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{importedData},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(secretV1Address, "metadata.0.uid", &uid),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"frame.bin": "new-frame"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataDrift: binary keys changed or deleted outside Terraform
// show as drift and are restored in place; a key added outside Terraform lands in data and is
// kept.
func TestAccKubernetesSecretV1_binaryDataDrift(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryDataDrift(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"a.bin": "hello", "b.bin": "world"}),
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1UpdateOutOfBand(t, "default", name, func(secret *k8sv1.Secret) {
						secret.Data["a.bin"] = []byte("drifted")
						delete(secret.Data, "b.bin")
						secret.Data["outside.bin"] = []byte("x")
					})
				},
				Config: testAccKubernetesSecretV1Config_binaryDataDrift(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.a.bin", "binary_data.b.bin"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "data.%", "1"),
					resource.TestCheckResourceAttr(secretV1Address, "data.outside.bin", "x"),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"a.bin": "hello", "b.bin": "world", "outside.bin": "x"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataDriftWithDataWo: while data_wo_revision is set, Read
// does not refresh data or binary_data, so a binary key changed outside Terraform is not seen:
// no change is planned, nothing is written, and the write-only key stays live.
func TestAccKubernetesSecretV1_binaryDataDriftWithDataWo(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_dataWoBinaryDataDrift(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "wo-s3cr3t", "blob.bin": "binary-v1"}),
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1InjectData(t, "default", name, map[string]string{"blob.bin": "drifted"})
				},
				Config: testAccKubernetesSecretV1Config_dataWoBinaryDataDrift(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, tfjsonpath.New("binary_data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"blob.bin": knownvalue.StringExact("YmluYXJ5LXYx"),
					})),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"password": "wo-s3cr3t", "blob.bin": "drifted"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_immutableDrift: immutable set to true outside Terraform is read
// back, so the configured false is a change away from an immutable Secret, which replaces it
// (the API would refuse the patch).
func TestAccKubernetesSecretV1_immutableDrift(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_immutableFalse(name),
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
			},
			{
				PreConfig: func() {
					testAccKubernetesSecretV1UpdateOutOfBand(t, "default", name, func(secret *k8sv1.Secret) {
						immutable := true
						secret.Immutable = &immutable
					})
				},
				Config: testAccKubernetesSecretV1Config_immutableFalse(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "immutable", "false"),
					testAccCheckKubernetesSecretV1Immutable(secretV1Address, false),
					testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_namespaced: the lifecycle in a namespace other than "default":
// create, import by "<namespace>/<name>", an in-place update, and a rename that replaces the
// Secret in that namespace and deletes the old one there.
func TestAccKubernetesSecretV1_namespaced(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	namespace := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccKubernetesSecretV1Namespace(t, namespace) },
				Config:    testAccKubernetesSecretV1Config_namespaced(name, namespace),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "id", namespace+"/"+name),
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.namespace", namespace),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
					testAccCheckKubernetesSecretV1DataByName(namespace, name, map[string]string{"username": "admin"}),
				),
			},
			{
				ResourceName:            secretV1Address,
				ImportState:             true,
				ImportStateId:           namespace + "/" + name,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_service_account_token"}, // never set by Read
			},
			{
				Config: testAccKubernetesSecretV1Config_namespacedWithLabel(name, namespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "metadata.0.labels.app", "mig"),
					testAccCheckKubernetesSecretV1StateMatchesLive(secretV1Address),
				),
			},
			{
				Config: testAccKubernetesSecretV1Config_namespaced(name+"-renamed", namespace),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					newUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretV1Address, "id", namespace+"/"+name+"-renamed"),
					testAccCheckKubernetesSecretV1DataByName(namespace, name+"-renamed", map[string]string{"username": "admin"}),
					testAccCheckKubernetesSecretV1Gone(namespace, name),
				),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataInvalidOnUpdate: a binary_data value that is not base64,
// set on update, is sent to the API, which refuses the patch. The live bytes stay as they
// were, and going back to the valid value plans nothing.
func TestAccKubernetesSecretV1_binaryDataInvalidOnUpdate(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	live := map[string]string{"username": "admin", "blob.bin": "hello"}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryDataValueWithData(name, "aGVsbG8="),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
			// The plan updates the binary key only; the API refuses the value in the PATCH
			// (SDKv2 sends it as it is), which names the patch as invalid.
			{
				Config: testAccKubernetesSecretV1Config_binaryDataValueWithData(name, "not base64!"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "binary_data.blob.bin"),
					},
				},
				ExpectError: regexp.MustCompile(`(?is)Failed\s+to\s+update\s+secret.*is\s+invalid:\s+patch:\s+Invalid\s+value`),
			},
			{
				PreConfig: func() {
					if err := testAccCheckKubernetesSecretV1DataByName("default", name, live)(nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccKubernetesSecretV1Config_binaryDataValueWithData(name, "aGVsbG8="),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, live),
			},
		},
	})
}

// TestAccKubernetesSecretV1_binaryDataWoInvalidBase64: binary_data_wo values are not
// validated. A value that is not base64 is skipped and the others are written, on create and
// on rotation; the rotation replaces the data of the Secret, so a key whose new value is
// skipped is removed. This is SDKv2's behaviour, kept for parity.
func TestAccKubernetesSecretV1_binaryDataWoInvalidBase64(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 1, `"good.bin" = "Z29vZC12MQ==", "frame.bin" = "ZnJhbWUtdjE=", "bad.bin" = "not base64!"`),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"good.bin": "good-v1", "frame.bin": "frame-v1"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_binaryDataWoMap(name, 2, `"good.bin" = "Z29vZC12Mg==", "frame.bin" = "not base64!"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"good.bin": "good-v2"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_timeoutsEmptyBlock: a present but empty timeouts block is
// accepted and stored with create unset; setting create inside it and removing it again are
// in-place updates of the same object.
func TestAccKubernetesSecretV1_timeoutsEmptyBlock(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	timeoutsPath := tfjsonpath.New("timeouts")
	createUnset := knownvalue.ObjectExact(map[string]knownvalue.Check{"create": knownvalue.Null()})
	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
		testAccExpectSecretV1ChangedPaths(secretV1Address, "timeouts.create"),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_timeoutsEmptyBlock(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, timeoutsPath, createUnset),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
			},
			{
				Config: testAccKubernetesSecretV1Config_timeoutsCreate(name, "2m"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, timeoutsPath, knownvalue.ObjectExact(map[string]knownvalue.Check{
						"create": knownvalue.StringExact("2m"),
					})),
				},
			},
			{
				Config: testAccKubernetesSecretV1Config_timeoutsEmptyBlock(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
					statecheck.ExpectKnownValue(secretV1Address, timeoutsPath, createUnset),
				},
				Check: testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_emptyMapsSendNoWrite: changing labels, annotations and
// binary_data from omitted to {} and back changes nothing in the Secret, and no write may be
// sent for it. SDKv2 plans no change there and sends nothing (recording:
// immutable-binary_data-null-vs-empty, "no changes", no writes); the framework plans a
// state-only update (accepted difference A3-state-empty-map) that must not send a PATCH
// either. An empty PATCH leaves resource_version as it was, so after the create a
// ValidatingAdmissionPolicy refuses every update of this Secret: a PATCH fails the apply.
func TestAccKubernetesSecretV1_emptyMapsSendNoWrite(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	unchanged := func() []statecheck.StateCheck {
		return []statecheck.StateCheck{
			sameUID.AddStateValue(secretV1Address, secretV1UIDPath),
			sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccSecretV1RequireAdmissionPolicy(t)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesSecretV1Config_mapsOmittedOrEmpty(name, false),
				ConfigStateChecks: unchanged(),
				Check:             testAccSecretV1DenyUpdates(t, "default", name),
			},
			{
				Config:            testAccKubernetesSecretV1Config_mapsOmittedOrEmpty(name, true),
				ConfigStateChecks: unchanged(),
			},
			{
				Config:            testAccKubernetesSecretV1Config_mapsOmittedOrEmpty(name, false),
				ConfigStateChecks: unchanged(),
				Check:             testAccCheckKubernetesSecretV1Data(secretV1Address, map[string]string{"username": "admin"}),
			},
		},
	})
}

// TestAccKubernetesSecretV1_timeoutsUpdateSendsNoWrite: a change of timeouts alone is a
// state-only update that sends no write. Framework only: SDKv2 cannot pass it. SDKv2 runs its
// Update and sends a PATCH with no operations (recording: timeouts-empty-block, one PATCH);
// the accepted difference timeouts-sdk-noop-patch allows the framework to send nothing and
// fails any framework write. As in TestAccKubernetesSecretV1_emptyMapsSendNoWrite, a
// ValidatingAdmissionPolicy refuses every update of this Secret after the create.
func TestAccKubernetesSecretV1_timeoutsUpdateSendsNoWrite(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccSecretV1RequireAdmissionPolicy(t)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesSecretV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesSecretV1Config_timeoutsEmptyBlock(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
				Check: testAccSecretV1DenyUpdates(t, "default", name),
			},
			{
				Config: testAccKubernetesSecretV1Config_timeoutsCreate(name, "2m"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretV1Address, plancheck.ResourceActionUpdate),
						testAccExpectSecretV1ChangedPaths(secretV1Address, "timeouts.create"),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameResourceVersion.AddStateValue(secretV1Address, secretV1ResourceVersionPath),
				},
			},
		},
	})
}

// TestSecretV1ReadMissingWithoutIdentity covers the Read path no acceptance test reaches:
// Terraform before 1.12 sends no identity, so the framework hands Read a null one. Read of a
// Secret that is gone must then remove it from state without an error (SDKv2's Read cleared
// the id), and set the identity the framework requires even for a removed resource. Framework
// only: SDKv2 has no identity to handle here.
func TestSecretV1ReadMissingWithoutIdentity(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/api/v1/namespaces/team/secrets/creds" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		if err := json.NewEncoder(w).Encode(metav1.Status{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
			Status:   metav1.StatusFailure, Code: http.StatusNotFound, Reason: metav1.StatusReasonNotFound,
			Message: `secrets "creds" not found`,
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	conn, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	r := &corev1.SecretV1{SDKv2Meta: func() any { return namespaceUpdateClientsets{client: conn} }}
	var schema fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schema)
	if schema.Diagnostics.HasError() {
		t.Fatal(schema.Diagnostics)
	}
	raw := tfprotov6.RawState{JSON: []byte(`{
		"id": "team/creds",
		"metadata": [{"name": "creds", "namespace": "team", "uid": "uid-1", "resource_version": "10",
			"generation": 0, "labels": null, "annotations": null, "generate_name": null}],
		"data": {"username": "admin"},
		"binary_data": null,
		"data_wo_revision": null,
		"binary_data_wo_revision": null,
		"immutable": false,
		"type": "Opaque",
		"wait_for_service_account_token": true
	}`)}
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

	if response.Diagnostics.HasError() {
		t.Fatalf("Read of a missing Secret returned an error: %v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("a missing Secret must be removed from state")
	}
	var got common.NamespacedResourceIdentity
	if diags := response.Identity.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	want := common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			Name: types.StringValue("creds"), Kind: types.StringValue("Secret"), APIVersion: types.StringValue("v1"),
		},
		Namespace: types.StringValue("team"),
	}
	if got != want {
		t.Fatalf("identity = %#v, want %#v", got, want)
	}
}

// Helpers

// testAccCheckKubernetesSecretV1Destroy matches both type names: upgrade and move tests start
// under the SDKv2 types, and a failure before the framework step leaves state there.
func testAccCheckKubernetesSecretV1Destroy(s *terraform.State) error {
	conn, err := mainClientset()
	if err != nil {
		return err
	}

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_secret_v1" && rs.Type != "kubernetes_secret" {
			continue
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		_, err = conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("Secret still exists: %s", rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// testAccCheckKubernetesSecretV1Exists replaces the SDKv2 helper of the same name, which
// copied the object into a variable; here the checks that need the live object read it
// themselves.
func testAccCheckKubernetesSecretV1Exists(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_, err := testAccKubernetesSecretV1Live(s, n)
		return err
	}
}

// testAccCheckKubernetesSecretV1Data compares the live Secret's data, decoded, with expected.
func testAccCheckKubernetesSecretV1Data(n string, expected map[string]string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		secret, err := testAccKubernetesSecretV1Live(s, n)
		if err != nil {
			return err
		}
		return testAccSecretV1CompareData(secret, expected)
	}
}

// testAccCheckKubernetesSecretV1DataByName is testAccCheckKubernetesSecretV1Data for a Secret
// that is not (or no longer) in state, found by namespace and name.
func testAccCheckKubernetesSecretV1DataByName(namespace, name string, expected map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		return testAccSecretV1CompareData(secret, expected)
	}
}

// testAccSecretV1CompareData names the keys that are missing, unexpected or hold another
// value, and never prints a value: Secret payloads (a service account token, for one) must
// not reach the test log.
func testAccSecretV1CompareData(secret *k8sv1.Secret, expected map[string]string) error {
	var missing, unexpected, different []string
	for k, want := range expected {
		got, ok := secret.Data[k]
		switch {
		case !ok:
			missing = append(missing, k)
		case string(got) != want:
			different = append(different, k)
		}
	}
	for k := range secret.Data {
		if _, ok := expected[k]; !ok {
			unexpected = append(unexpected, k)
		}
	}
	if len(missing)+len(unexpected)+len(different) == 0 {
		return nil
	}
	sort.Strings(missing)
	sort.Strings(unexpected)
	sort.Strings(different)
	return fmt.Errorf("%s: live data does not match: missing keys %q, unexpected keys %q, keys with another value %q",
		secret.Name, missing, unexpected, different)
}

// testAccCheckKubernetesSecretV1Immutable compares the live Secret's immutable field.
func testAccCheckKubernetesSecretV1Immutable(n string, expected bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		secret, err := testAccKubernetesSecretV1Live(s, n)
		if err != nil {
			return err
		}
		got := secret.Immutable != nil && *secret.Immutable
		if got != expected {
			return fmt.Errorf("%s: live immutable = %t, want %t", secret.Name, got, expected)
		}
		return nil
	}
}

// testAccCheckKubernetesSecretV1Type checks the type of the live Secret, by name.
func testAccCheckKubernetesSecretV1Type(namespace, name string, want k8sv1.SecretType) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		secret, err := testAccKubernetesSecretV1GetByName(namespace, name)
		if err != nil {
			return err
		}
		if secret.Type != want {
			return fmt.Errorf("Secret %s/%s has type %q, want %q", namespace, name, secret.Type, want)
		}
		return nil
	}
}

// testAccCheckKubernetesSecretV1LiveMetadata checks that the live Secret still holds every
// given label and annotation. State and plan say nothing about keys Terraform does not manage.
func testAccCheckKubernetesSecretV1LiveMetadata(namespace, name string, labels, annotations map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		secret, err := conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for k, v := range labels {
			if secret.Labels[k] != v {
				return fmt.Errorf("%s: live label %q = %q, want %q", name, k, secret.Labels[k], v)
			}
		}
		for k, v := range annotations {
			if secret.Annotations[k] != v {
				return fmt.Errorf("%s: live annotation %q = %q, want %q", name, k, secret.Annotations[k], v)
			}
		}
		return nil
	}
}

// testAccCheckKubernetesSecretV1LiveMetadataExact checks that the live Secret holds exactly
// the given labels and annotations: no key missing, none extra.
func testAccCheckKubernetesSecretV1LiveMetadataExact(namespace, name string, labels, annotations map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		secret, err := testAccKubernetesSecretV1GetByName(namespace, name)
		if err != nil {
			return err
		}
		got := secret.Labels
		if got == nil {
			got = map[string]string{}
		}
		if !reflect.DeepEqual(got, labels) {
			return fmt.Errorf("%s: live labels = %q, want %q", name, got, labels)
		}
		got = secret.Annotations
		if got == nil {
			got = map[string]string{}
		}
		if !reflect.DeepEqual(got, annotations) {
			return fmt.Errorf("%s: live annotations = %q, want %q", name, got, annotations)
		}
		return nil
	}
}

// testAccCheckKubernetesSecretV1StateMatchesLive compares state with the live Secret: the
// server-set metadata (uid, resource_version, generation), name, namespace, type and
// immutable must be equal, and every label, annotation, data and binary_data entry in state
// must hold the live value. State may hold fewer keys than the object (filtered metadata,
// binary_data keys are not in data), not different ones.
func testAccCheckKubernetesSecretV1StateMatchesLive(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		secret, err := testAccKubernetesSecretV1Live(s, n)
		if err != nil {
			return err
		}
		attrs := s.RootModule().Resources[n].Primary.Attributes
		want := map[string]string{
			"metadata.0.uid":              string(secret.UID),
			"metadata.0.name":             secret.Name,
			"metadata.0.namespace":        secret.Namespace,
			"metadata.0.resource_version": secret.ResourceVersion,
			"metadata.0.generation":       strconv.FormatInt(secret.Generation, 10),
			"type":                        string(secret.Type),
			"immutable":                   strconv.FormatBool(secret.Immutable != nil && *secret.Immutable),
		}
		for k, v := range want {
			if attrs[k] != v {
				return fmt.Errorf("%s: state %s = %q, live %q", n, k, attrs[k], v)
			}
		}
		for path, value := range attrs {
			var live string
			var found, payload bool
			switch {
			case strings.HasSuffix(path, ".%"):
				continue
			case strings.HasPrefix(path, "metadata.0.labels."):
				live, found = secret.Labels[strings.TrimPrefix(path, "metadata.0.labels.")]
			case strings.HasPrefix(path, "metadata.0.annotations."):
				live, found = secret.Annotations[strings.TrimPrefix(path, "metadata.0.annotations.")]
			case strings.HasPrefix(path, "data."):
				var b []byte
				b, found = secret.Data[strings.TrimPrefix(path, "data.")]
				live, payload = string(b), true
			case strings.HasPrefix(path, "binary_data."):
				var b []byte
				b, found = secret.Data[strings.TrimPrefix(path, "binary_data.")]
				live, payload = base64.StdEncoding.EncodeToString(b), true
			default:
				continue
			}
			if found && live == value {
				continue
			}
			// Payload values (data, binary_data) are never printed.
			if payload {
				return fmt.Errorf("%s: state %s differs from the live value (present: %t)", n, path, found)
			}
			return fmt.Errorf("%s: state %s = %q, live %q (present: %t)", n, path, value, live, found)
		}
		return nil
	}
}

// testAccCheckKubernetesSecretV1Gone checks that the Secret no longer exists, for example the
// old object after a replacement under another name.
func testAccCheckKubernetesSecretV1Gone(namespace, name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		_, err = conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("Secret %s/%s still exists", namespace, name)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
		return nil
	}
}

func testAccKubernetesSecretV1GetByName(namespace, name string) (*k8sv1.Secret, error) {
	conn, err := mainClientset()
	if err != nil {
		return nil, err
	}
	return conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
}

func testAccKubernetesSecretV1Live(s *terraform.State, n string) (*k8sv1.Secret, error) {
	rs, ok := s.RootModule().Resources[n]
	if !ok {
		return nil, fmt.Errorf("not found in state: %s", n)
	}
	namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
	if err != nil {
		return nil, err
	}
	conn, err := mainClientset()
	if err != nil {
		return nil, err
	}
	return conn.CoreV1().Secrets(namespace).Get(context.Background(), name, metav1.GetOptions{})
}

func testAccKubernetesSecretV1DeleteOutOfBand(namespace, name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		return conn.CoreV1().Secrets(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	}
}

// testAccKubernetesSecretV1UpdateOutOfBand reads the live Secret, lets change edit it and
// writes it back outside Terraform.
func testAccKubernetesSecretV1UpdateOutOfBand(t *testing.T, namespace, name string, change func(*k8sv1.Secret)) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	secret, err := conn.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Secret %s/%s: %v", namespace, name, err)
	}
	change(secret)
	if _, err := conn.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update Secret %s/%s: %v", namespace, name, err)
	}
}

// testAccKubernetesSecretV1InjectMetadata adds labels and annotations outside Terraform.
func testAccKubernetesSecretV1InjectMetadata(t *testing.T, namespace, name string, labels, annotations map[string]string) {
	t.Helper()
	testAccKubernetesSecretV1UpdateOutOfBand(t, namespace, name, func(secret *k8sv1.Secret) {
		if secret.Labels == nil {
			secret.Labels = map[string]string{}
		}
		if secret.Annotations == nil {
			secret.Annotations = map[string]string{}
		}
		for k, v := range labels {
			secret.Labels[k] = v
		}
		for k, v := range annotations {
			secret.Annotations[k] = v
		}
	})
}

// testAccKubernetesSecretV1InjectData sets data keys outside Terraform.
func testAccKubernetesSecretV1InjectData(t *testing.T, namespace, name string, data map[string]string) {
	t.Helper()
	testAccKubernetesSecretV1UpdateOutOfBand(t, namespace, name, func(secret *k8sv1.Secret) {
		if secret.Data == nil {
			secret.Data = map[string][]byte{}
		}
		for k, v := range data {
			secret.Data[k] = []byte(v)
		}
	})
}

// testAccKubernetesSecretV1CleanupOutOfBand deletes the Secret when the test ends, for tests
// whose failing apply can leave an object in the cluster that is not in state. A Secret that
// is already gone is fine.
func testAccKubernetesSecretV1CleanupOutOfBand(t *testing.T, namespace, name string) {
	t.Helper()
	t.Cleanup(func() {
		conn, err := mainClientset()
		if err != nil {
			t.Error(err)
			return
		}
		err = conn.CoreV1().Secrets(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete Secret %s/%s: %v", namespace, name, err)
		}
	})
}

// testAccKubernetesSecretV1CleanupUID deletes the Secret when the test ends, but only if it is
// still the object with that uid, so a fallback for a fixture can never remove another object.
// It runs after CheckDestroy, so it cannot hide a Secret that Terraform failed to delete.
func testAccKubernetesSecretV1CleanupUID(t *testing.T, namespace, name, uid string) {
	t.Helper()
	t.Cleanup(func() {
		conn, err := mainClientset()
		if err != nil {
			t.Error(err)
			return
		}
		opts := metav1.DeleteOptions{Preconditions: metav1.NewUIDPreconditions(uid)}
		err = conn.CoreV1().Secrets(namespace).Delete(context.Background(), name, opts)
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			t.Errorf("delete Secret %s/%s: %v", namespace, name, err)
		}
	})
}

// testAccKubernetesSecretV1CleanupFromState is a Check for a step that created a Secret: it
// registers testAccKubernetesSecretV1CleanupUID for the object at address (its actual name,
// also when generated, and its uid), for tests whose later steps can fail and leave it behind.
func testAccKubernetesSecretV1CleanupFromState(t *testing.T, address string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("not found in state: %s", address)
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		testAccKubernetesSecretV1CleanupUID(t, namespace, name, rs.Primary.Attributes["metadata.0.uid"])
		return nil
	}
}

// testAccKubernetesSecretV1Namespace creates a namespace outside Terraform for tests that use
// a namespace other than "default", and deletes it when the test ends.
func testAccKubernetesSecretV1Namespace(t *testing.T, namespace string) {
	t.Helper()
	createTestNamespace(t, namespace)
	t.Cleanup(func() { deleteTestNamespace(t, namespace) })
}

// testAccSecretV1RequireAdmissionPolicy fails the test on clusters without
// ValidatingAdmissionPolicy in admissionregistration.k8s.io/v1 (Kubernetes before 1.30).
// It fails rather than skips, so a cluster that cannot run the check never looks like a pass.
func testAccSecretV1RequireAdmissionPolicy(t *testing.T) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	resources, err := conn.Discovery().ServerResourcesForGroupVersion(admissionv1.SchemeGroupVersion.String())
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	if resources != nil {
		for _, r := range resources.APIResources {
			if r.Name == "validatingadmissionpolicies" {
				return
			}
		}
	}
	t.Fatal("the cluster does not serve admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy (Kubernetes 1.30 or later is required)")
}

// testAccSecretV1DenyUpdates is a Check for the step that created the Secret namespace/name.
// It installs a ValidatingAdmissionPolicy that refuses every UPDATE of that Secret (a PATCH
// too, even one that changes nothing), removed when the test ends, and waits until the API
// server applies it: a server-side dry run of an empty JSON patch must be refused. Later
// steps then fail if the provider sends any write; reads and the final DELETE still work.
func testAccSecretV1DenyUpdates(t *testing.T, namespace, name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		ctx := context.Background()
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		policyName := "tf-acc-deny-update-" + name
		failurePolicy := admissionv1.Fail
		policy := &admissionv1.ValidatingAdmissionPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: policyName},
			Spec: admissionv1.ValidatingAdmissionPolicySpec{
				FailurePolicy: &failurePolicy,
				MatchConstraints: &admissionv1.MatchResources{
					ResourceRules: []admissionv1.NamedRuleWithOperations{{
						RuleWithOperations: admissionv1.RuleWithOperations{
							Operations: []admissionv1.OperationType{admissionv1.Update},
							Rule: admissionv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"secrets"},
							},
						},
					}},
				},
				MatchConditions: []admissionv1.MatchCondition{{
					Name:       "this-secret",
					Expression: fmt.Sprintf("request.namespace == %q && request.name == %q", namespace, name),
				}},
				Validations: []admissionv1.Validation{{
					Expression: "false",
					Message:    "the test expects no update of this Secret",
				}},
			},
		}
		binding := &admissionv1.ValidatingAdmissionPolicyBinding{
			ObjectMeta: metav1.ObjectMeta{Name: policyName},
			Spec: admissionv1.ValidatingAdmissionPolicyBindingSpec{
				PolicyName:        policyName,
				ValidationActions: []admissionv1.ValidationAction{admissionv1.Deny},
			},
		}
		admission := conn.AdmissionregistrationV1()
		t.Cleanup(func() {
			for _, err := range []error{
				admission.ValidatingAdmissionPolicyBindings().Delete(context.Background(), policyName, metav1.DeleteOptions{}),
				admission.ValidatingAdmissionPolicies().Delete(context.Background(), policyName, metav1.DeleteOptions{}),
			} {
				if err != nil && !apierrors.IsNotFound(err) {
					t.Errorf("delete ValidatingAdmissionPolicy %s: %v", policyName, err)
				}
			}
		})
		if _, err := admission.ValidatingAdmissionPolicies().Create(ctx, policy, metav1.CreateOptions{}); err != nil {
			return err
		}
		if _, err := admission.ValidatingAdmissionPolicyBindings().Create(ctx, binding, metav1.CreateOptions{}); err != nil {
			return err
		}

		dryRun := metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}}
		deadline := time.Now().Add(time.Minute)
		for {
			_, err := conn.CoreV1().Secrets(namespace).Patch(ctx, name, k8stypes.JSONPatchType, []byte("[]"), dryRun)
			if err != nil && strings.Contains(err.Error(), policyName) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("dry-run PATCH of Secret %s/%s: %w", namespace, name, err)
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("ValidatingAdmissionPolicy %s did not refuse an update of Secret %s/%s within a minute", policyName, namespace, name)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
}

// testAccExpectSecretV1ChangedPaths checks which attributes a planned change touches: exactly
// the given paths (flatmap style, such as "metadata.0.generate_name" or "data.raw.bin"), and
// no others. metadata.0.resource_version and metadata.0.generation may be unknown in an
// update and are not counted. With no paths, nothing may change. The check names paths only,
// never values, so a failure does not print Secret data.
func testAccExpectSecretV1ChangedPaths(address string, paths ...string) plancheck.PlanCheck {
	return secretV1ChangedPathsCheck{address: address, paths: paths}
}

type secretV1ChangedPathsCheck struct {
	address string
	paths   []string
}

func (c secretV1ChangedPathsCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		var got []string
		testAccSecretV1DiffPaths("", rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, &got)
		changed := []string{}
		for _, p := range got {
			if p == "metadata.0.resource_version (unknown)" || p == "metadata.0.generation (unknown)" {
				continue
			}
			changed = append(changed, p)
		}
		want := append([]string{}, c.paths...)
		sort.Strings(changed)
		sort.Strings(want)
		if !reflect.DeepEqual(changed, want) {
			resp.Error = fmt.Errorf("%s: planned changes at %q, want exactly %q", c.address, changed, want)
		}
		return
	}
	resp.Error = fmt.Errorf("%s: not in the plan", c.address)
}

// testAccExpectSecretV1Unchanged checks that a planned change leaves the given top-level
// attributes (and everything under them) as they are and known: no changed or unknown path
// starts with one of them. It names paths only, never values.
func testAccExpectSecretV1Unchanged(address string, attributes ...string) plancheck.PlanCheck {
	return secretV1UnchangedCheck{address: address, attributes: attributes}
}

type secretV1UnchangedCheck struct {
	address    string
	attributes []string
}

func (c secretV1UnchangedCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		var got []string
		testAccSecretV1DiffPaths("", rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, &got)
		var bad []string
		for _, p := range got {
			for _, a := range c.attributes {
				if p == a || strings.HasPrefix(p, a+".") || strings.HasPrefix(p, a+" ") {
					bad = append(bad, p)
				}
			}
		}
		if len(bad) > 0 {
			sort.Strings(bad)
			resp.Error = fmt.Errorf("%s: planned changes at %q, want none under %q", c.address, bad, c.attributes)
		}
		return
	}
	resp.Error = fmt.Errorf("%s: not in the plan", c.address)
}

// testAccExpectSecretV1PriorValue checks the value a planned change starts from (the prior
// state, or what an import stored) at path, a list of attribute names, map keys and list
// indexes (such as "metadata", "0", "labels"); want nil means null. A failure names the path
// only, never the value, so it does not print Secret data.
func testAccExpectSecretV1PriorValue(address string, path []string, want any) plancheck.PlanCheck {
	return secretV1PriorValueCheck{address: address, path: path, want: want}
}

type secretV1PriorValueCheck struct {
	address string
	path    []string
	want    any
}

func (c secretV1PriorValueCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		var got any = rc.Change.Before
		for _, k := range c.path {
			switch v := got.(type) {
			case nil:
				// Below a null value everything is null.
			case map[string]any:
				got = v[k]
			case []any:
				i, err := strconv.Atoi(k)
				if err != nil || i < 0 || i >= len(v) {
					resp.Error = fmt.Errorf("%s: no prior value at %s", c.address, strings.Join(c.path, "."))
					return
				}
				got = v[i]
			default:
				resp.Error = fmt.Errorf("%s: no prior value at %s", c.address, strings.Join(c.path, "."))
				return
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			if c.want == nil {
				resp.Error = fmt.Errorf("%s: prior value at %s is not null", c.address, strings.Join(c.path, "."))
			} else {
				resp.Error = fmt.Errorf("%s: prior value at %s is not the expected one", c.address, strings.Join(c.path, "."))
			}
		}
		return
	}
	resp.Error = fmt.Errorf("%s: not in the plan", c.address)
}

// testAccSecretV1DiffPaths appends the path of every value that differs between before and
// after, descending into maps and equally long lists; unknown values get " (unknown)".
func testAccSecretV1DiffPaths(path string, before, after, unknown any, out *[]string) {
	if u, ok := unknown.(bool); ok && u {
		*out = append(*out, path+" (unknown)")
		return
	}
	join := func(k string) string {
		if path == "" {
			return k
		}
		return path + "." + k
	}
	beforeMap, okBefore := before.(map[string]any)
	afterMap, okAfter := after.(map[string]any)
	if okBefore && okAfter {
		unknownMap, _ := unknown.(map[string]any)
		keys := map[string]bool{}
		for k := range beforeMap {
			keys[k] = true
		}
		for k := range afterMap {
			keys[k] = true
		}
		// A key that is unknown in the plan is in after_unknown only, not in after.
		for k := range unknownMap {
			keys[k] = true
		}
		for k := range keys {
			testAccSecretV1DiffPaths(join(k), beforeMap[k], afterMap[k], unknownMap[k], out)
		}
		return
	}
	beforeList, okBefore := before.([]any)
	afterList, okAfter := after.([]any)
	if okBefore && okAfter && len(beforeList) == len(afterList) {
		unknownList, _ := unknown.([]any)
		for i := range beforeList {
			var u any
			if i < len(unknownList) {
				u = unknownList[i]
			}
			testAccSecretV1DiffPaths(join(strconv.Itoa(i)), beforeList[i], afterList[i], u, out)
		}
		return
	}
	if !reflect.DeepEqual(before, after) {
		*out = append(*out, path)
	}
}

// testAccSecretV1SDKv2PackageDir is the absolute path of the SDKv2 package, whose
// test-fixtures directory holds the binary files the SDKv2 tests use. Terraform runs in a
// temporary directory, so the configurations need an absolute path.
func testAccSecretV1SDKv2PackageDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "kubernetes"))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(dir)
}

func testAccSecretV1Fixture(t *testing.T, baseDir, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(baseDir, "test-fixtures", file))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// HCL configurations

func testAccKubernetesSecretV1Config_dotInSecretName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_dotInSecretNameWithData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_emptyData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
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

  data = {}
}
`, name)
}

func testAccKubernetesSecretV1Config_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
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

  data = {
    one = "first"
    two = "second"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_identity(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }
  data                           = {}
  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_identityImport(name, kind, apiVersion string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    username = "admin"
  }

  wait_for_service_account_token = false
}

import {
  to = kubernetes_secret_v1.test
  identity = {
    namespace   = "default"
    name        = %[1]q
    kind        = %[2]q
    api_version = %[3]q
  }
}
`, name, kind, apiVersion)
}

func testAccKubernetesSecretV1Config_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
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

  data = {
    one  = "first"
    two  = "second"
    nine = "ninth"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_noData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {}
}
`, name)
}

func testAccKubernetesSecretV1Config_typeSpecified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    username = "admin"
    password = "password"
  }

  type = "kubernetes.io/basic-auth"
}
`, name)
}

func testAccKubernetesSecretV1Config_typeOmitted(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
    password = "password"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_customType(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  type = "example.com/fixture"
}
`, name)
}

func testAccKubernetesSecretV1Config_customTypeWithLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      app = "mig"
    }
  }

  data = {
    username = "admin"
  }

  type = "example.com/fixture"
}
`, name)
}

func testAccKubernetesSecretV1Config_generatedName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  data = {
    one = "first"
    two = "second"
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_generatedNameWithLabel(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q

    labels = {
      app = "mig"
    }
  }

  data = {
    one = "first"
    two = "second"
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_binaryData(prefix string, bd string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  binary_data = {
    one = filebase64("%s/test-fixtures/binary.data")
  }
}
`, prefix, bd)
}

func testAccKubernetesSecretV1Config_binaryData2(prefix string, bd string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  binary_data = {
    one = filebase64("%s/test-fixtures/binary.data")
    two = filebase64("%s/test-fixtures/binary2.data")
  }
}
`, prefix, bd, bd)
}

func testAccKubernetesSecretV1Config_binaryDataCombined(prefix string, bd string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  data = {
    "HOST" = "127.0.0.1"
    "PORT" = "80"
  }

  binary_data = {
    one = filebase64("%s/test-fixtures/binary.data")
    two = filebase64("%s/test-fixtures/binary2.data")
  }
}
`, prefix, bd, bd)
}

func testAccKubernetesSecretV1Config_binaryDataEmptied(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q
  }

  data = {
    one   = "now text"
    empty = ""
  }

  binary_data = {}
}
`, prefix)
}

func testAccKubernetesSecretV1Config_data_wo(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      test = "writeonly"
    }
    labels = {
      test = "writeonly"
    }
  }

  data_wo_revision = 1
  data_wo = {
    one = "one"
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_data_wo2(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      test = "writeonly"
    }
    labels = {
      test = "writeonly"
    }
  }

  data_wo_revision = 2
  data_wo = {
    one = "one"
    two = "two"
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_binaryData_wo(prefix string, bd string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      test = "writeonly"
    }
    labels = {
      test = "writeonly"
    }
  }

  binary_data_wo_revision = 1
  binary_data_wo = {
    one = filebase64("%s/test-fixtures/binary.data")
  }
}
`, prefix, bd)
}

func testAccKubernetesSecretV1Config_binaryData_wo2(prefix string, bd string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = "%s"
    annotations = {
      test = "writeonly"
    }
    labels = {
      test = "writeonly"
    }
  }

  binary_data_wo_revision = 2
  binary_data_wo = {
    one = filebase64("%s/test-fixtures/binary.data")
    two = filebase64("%s/test-fixtures/binary2.data")
  }
}
`, prefix, bd, bd)
}

// testAccKubernetesSecretV1Config_dataWoRevision sets a label and an annotation: without them
// SDKv2 plans `{}` for both maps in the non-refresh plan right after a Create that uses
// data_wo, which is not what this configuration is about.
func testAccKubernetesSecretV1Config_dataWoRevision(name, password string, revision int) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = %d
  data_wo = {
    password = %q
  }
}
`, name, revision, password)
}

// testAccKubernetesSecretV1Config_dataWoMap writes entries (HCL map entries, possibly none)
// into data_wo. The label and annotation are there for the reason given above.
func testAccKubernetesSecretV1Config_dataWoMap(name string, revision int, entries string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = %d
  data_wo          = { %s }
}
`, name, revision, entries)
}

// testAccKubernetesSecretV1Config_binaryDataWoMap is testAccKubernetesSecretV1Config_dataWoMap
// for binary_data_wo (base64 values).
func testAccKubernetesSecretV1Config_binaryDataWoMap(name string, revision int, entries string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  binary_data_wo_revision = %d
  binary_data_wo          = { %s }
}
`, name, revision, entries)
}

func testAccKubernetesSecretV1Config_binaryDataWoRevision(name string, revision int) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data_wo_revision = %d
  binary_data_wo = {
    "raw.bin" = "3q2+7w=="
  }
}
`, name, revision)
}

func testAccKubernetesSecretV1Config_dataWoRevisionOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data_wo_revision = 1
  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataWoRevisionOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data_wo_revision = 1
  binary_data = {
    "raw.bin" = "3q2+7w=="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_dataAndDataWo(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  data_wo_revision = 1
  data_wo = {
    password = "s3cr3t"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataAndBinaryDataWo(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }

  binary_data_wo_revision = 1
  binary_data_wo = {
    "other.bin" = "AQID"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_immutable(name string, immutable bool, data string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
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

  immutable = %t

  data = {
    SECRET = %q
  }
}
`, name, immutable, data)
}

func testAccKubernetesSecretV1Config_immutableBinaryData(name, greeting string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "greeting.bin" = %q
  }

  immutable = true
}
`, name, greeting)
}

func testAccKubernetesSecretV1Config_immutableRemoved(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "greeting.bin" = "Z29vZGJ5ZQ=="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableWithData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableDataOmitted(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableDataOmittedWithMetadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      app = "mig"
    }

    annotations = {
      note = "first"
    }
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_service_account_token(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = "%s"
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%s-token"
  }
  type = "kubernetes.io/service-account-token"
}
`, name, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenDataWo(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    labels = {
      app = "mig"
    }
    name = "%[1]s-token"
  }

  type = "kubernetes.io/service-account-token"

  data_wo_revision = 1
  data_wo = {
    note = "configured"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenNoWait(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%[1]s-token"
  }

  type                           = "kubernetes.io/service-account-token"
  immutable                      = true
  wait_for_service_account_token = false

  timeouts {
    create = "10s"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenNoWaitWithLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%[1]s-token"

    labels = {
      app = "mig"
    }
  }

  type                           = "kubernetes.io/service-account-token"
  immutable                      = true
  wait_for_service_account_token = false

  timeouts {
    create = "10s"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenWaitTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%[1]s-token"
  }

  type      = "kubernetes.io/service-account-token"
  immutable = true

  timeouts {
    create = "10s"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenDataWoWaitTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%[1]s-token"
  }

  type      = "kubernetes.io/service-account-token"
  immutable = true

  data_wo_revision = 1
  data_wo = {
    note = "configured"
  }

  timeouts {
    create = "10s"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountTokenWaitDefaultTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.test.metadata[0].name
    }
    name = "%[1]s-token"
  }

  type      = "kubernetes.io/service-account-token"
  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_serviceAccountOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_service_account_v1" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_typeEmpty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  type = ""
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataLineWrapped(name, username string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = %q
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8g\nd29ybGQ="
  }
}
`, name, username)
}

func testAccKubernetesSecretV1Config_dataBinaryDataSameKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    dup = "from-data"
  }

  binary_data = {
    dup = "ZnJvbS1iaW5hcnk="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_requiredOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_requiredOnlyWithLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      app = "mig"
    }
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_requiredOnlyGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_withData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"

    labels = {
      TestLabelOne       = "one"
      "example.com/team" = "a"
    }

    annotations = {
      TestAnnotationOne  = "one"
      "example.com/note" = "first"
    }
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = false

  timeouts {
    create = "2m"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_completeNameUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"

    labels = {
      TestLabelOne       = "updated"
      TestLabelTwo       = "two"
      "example.com/team" = "b"
      "example.com/tier" = "backend"
    }

    annotations = {
      TestAnnotationOne   = "updated"
      TestAnnotationTwo   = "two"
      "example.com/note"  = "second"
      "example.com/owner" = "platform"
    }
  }

  data = {
    username = "root"
    token    = "abc"
  }

  binary_data = {
    "raw.bin"   = "AQID"
    "extra.bin" = "aGVsbG8="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = true

  timeouts {
    create = "3m"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q
    namespace     = "default"

    labels = {
      TestLabelOne       = "one"
      "example.com/team" = "a"
    }

    annotations = {
      TestAnnotationOne  = "one"
      "example.com/note" = "first"
    }
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {
    "raw.bin" = "3q2+7w=="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = false

  timeouts {
    create = "2m"
  }
}
`, prefix)
}

func testAccKubernetesSecretV1Config_completeGenerateNameUpdated(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q
    namespace     = "default"

    labels = {
      TestLabelOne       = "updated"
      TestLabelTwo       = "two"
      "example.com/team" = "b"
      "example.com/tier" = "backend"
    }

    annotations = {
      TestAnnotationOne   = "updated"
      TestAnnotationTwo   = "two"
      "example.com/note"  = "second"
      "example.com/owner" = "platform"
    }
  }

  data = {
    username = "root"
    token    = "abc"
  }

  binary_data = {
    "raw.bin"   = "AQID"
    "extra.bin" = "aGVsbG8="
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = true

  timeouts {
    create = "3m"
  }
}
`, prefix)
}

// testAccKubernetesSecretV1Config_singleArgumentName sets every argument except the
// write-only ones, with name.
func testAccKubernetesSecretV1Config_singleArgumentName(name, note, createTimeout string, wait bool) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"

    labels = {
      label = "one"
    }

    annotations = {
      note = %q
    }
  }

  data = {
    text = "value"
  }

  binary_data = {
    blob = "AP8="
  }

  type                           = "example.com/fixture"
  immutable                      = false
  wait_for_service_account_token = %t

  timeouts {
    create = %q
  }
}
`, name, note, wait, createTimeout)
}

// testAccKubernetesSecretV1Config_singleArgumentGenerateName is
// testAccKubernetesSecretV1Config_singleArgumentName with generate_name.
func testAccKubernetesSecretV1Config_singleArgumentGenerateName(prefix, note, createTimeout string, wait bool) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    generate_name = %q
    namespace     = "default"

    labels = {
      label = "one"
    }

    annotations = {
      note = %q
    }
  }

  data = {
    text = "value"
  }

  binary_data = {
    blob = "AP8="
  }

  type                           = "example.com/fixture"
  immutable                      = false
  wait_for_service_account_token = %t

  timeouts {
    create = %q
  }
}
`, prefix, note, wait, createTimeout)
}

func testAccKubernetesSecretV1Config_importBlock(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_importBlockNoWait(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_emptyMetadataMapsNoWait(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name        = %q
    labels      = {}
    annotations = {}
  }

  data = {
    username = "admin"
  }

  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_emptyDataMapsNoWait(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data        = {}
  binary_data = {}

  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_defaultsExplicit(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  immutable                      = false
  type                           = "Opaque"
  wait_for_service_account_token = true
}
`, name)
}

func testAccKubernetesSecretV1Config_namespaced(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = %q
  }

  data = {
    username = "admin"
  }
}
`, name, namespace)
}

// testAccKubernetesSecretV1Config_ignoreMetadata configures keys that match the provider's
// ignore patterns next to ordinary ones; testAccKubernetesSecretV1InjectMetadata adds
// external keys that match the same patterns.
func testAccKubernetesSecretV1Config_ignoreMetadata(name, managed, configured string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^skip\\.example/"]
  ignore_labels      = ["^ignored\\.example/"]
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q

    labels = {
      managed                      = %[2]q
      "ignored.example/configured" = %[3]q
    }

    annotations = {
      note                      = %[2]q
      "skip.example/configured" = %[3]q
    }
  }

  data = {
    username = "admin"
  }
}
`, name, managed, configured)
}

func testAccKubernetesSecretV1Config_label(name, key, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      %q = %q
    }
  }
}
`, name, key, value)
}

func testAccKubernetesSecretV1Config_annotation(name, key string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    annotations = {
      %q = "value"
    }
  }
}
`, name, key)
}

func testAccKubernetesSecretV1Config_nullLabelValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      a = null
    }
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_nullAnnotationValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    annotations = {
      a = null
    }
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_nameAndGenerateName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name          = %[1]q
    generate_name = "%[1]s-"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_missingMetadata() string {
	return `resource "kubernetes_secret_v1" "test" {
  data = {
    username = "admin"
  }
}
`
}

func testAccKubernetesSecretV1Config_twoMetadataBlocks(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  metadata {
    name = "%[1]s-two"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_metadataGeneration(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name       = %q
    generation = 1
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_metadataResourceVersion(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name             = %q
    resource_version = "1"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_configuredID(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  id = "default/%s"

  metadata {
    name = %q
  }
}
`, name, name)
}

func testAccKubernetesSecretV1Config_metadataUID(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
    uid  = "00000000-0000-0000-0000-000000000000"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_invalidCreateTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  timeouts {
    create = "soon"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_updateTimeout(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  timeouts {
    update = "1m"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataValue(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    "blob.bin" = %q
  }
}
`, name, value)
}

// testAccKubernetesSecretV1Config_none declares no resources.
func testAccKubernetesSecretV1Config_binaryDataKey(name, key string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    %q = "AA=="
  }
}
`, name, key)
}

func testAccKubernetesSecretV1Config_basicAuthWithoutCredentials(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    token = "abc"
  }

  type = "kubernetes.io/basic-auth"
}
`, name)
}

func testAccKubernetesSecretV1Config_none() string {
	return `# no resources
`
}

func testAccKubernetesSecretV1Config_dataKey(name, key string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    %q = "value"
  }
}
`, name, key)
}

// testAccKubernetesSecretV1Config_metadataMapsAsConfigured declares one Secret with empty
// labels and annotations and one without them; value changes data in both.
func testAccKubernetesSecretV1Config_metadataMapsAsConfigured(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name        = %[1]q
    labels      = {}
    annotations = {}
  }

  data = {
    value = %[2]q
  }
}

resource "kubernetes_secret_v1" "omitted" {
  metadata {
    name = "%[1]s-omitted"
  }

  data = {
    value = %[2]q
  }
}
`, name, value)
}

func testAccKubernetesSecretV1Config_externalMetadataUnmanaged(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^skip\\.example/"]
  ignore_labels      = ["^ignored\\.example/"]
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_externalMetadataFirstKeys(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^skip\\.example/"]
  ignore_labels      = ["^ignored\\.example/"]
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      app = "mig"
    }

    annotations = {
      note = "first"
    }
  }

  data = {
    username = "admin"
  }
}
`, name)
}

// testAccKubernetesSecretV1Config_immutableDataWo sets data_wo to { value = <value> } with its
// revision on an immutable Secret. The label and annotation are there for the reason given at
// testAccKubernetesSecretV1Config_dataWoRevision.
func testAccKubernetesSecretV1Config_immutableDataWo(name string, revision int, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = %[2]d
  data_wo = {
    value = %[3]q
  }

  immutable = true
}
`, name, revision, value)
}

// testAccKubernetesSecretV1Config_immutableBinaryDataWo is
// testAccKubernetesSecretV1Config_immutableDataWo with binary_data_wo.
func testAccKubernetesSecretV1Config_immutableBinaryDataWo(name string, revision int, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  binary_data_wo_revision = %[2]d
  binary_data_wo = {
    value = %[3]q
  }

  immutable = true
}
`, name, revision, value)
}

func testAccKubernetesSecretV1Config_immutableMapsOmitted(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "data" {
  metadata {
    name = "%[1]s-data"
  }

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}

resource "kubernetes_secret_v1" "binary" {
  metadata {
    name = "%[1]s-binary"
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableMapsEmpty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "data" {
  metadata {
    name = "%[1]s-data"
  }

  data = {}

  binary_data = {
    "greeting.bin" = "aGVsbG8gd29ybGQ="
  }

  immutable = true
}

resource "kubernetes_secret_v1" "binary" {
  metadata {
    name = "%[1]s-binary"
  }

  data = {
    username = "admin"
    password = "s3cr3t"
  }

  binary_data = {}

  immutable = true
}
`, name)
}

func testAccKubernetesSecretV1Config_nullDataValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "data" {
  metadata {
    name = "%[1]s-data"
  }

  data = {
    a        = null
    username = "admin"
  }
}

resource "kubernetes_secret_v1" "binary" {
  metadata {
    name = "%[1]s-binary"
  }

  binary_data = {
    "a.bin"        = null
    "greeting.bin" = "aGVsbG8="
  }
}
`, name)
}

// testAccKubernetesSecretV1Config_dualWriteOnly sets both write-only maps, each with its own
// revision (see testAccKubernetesSecretV1Config_dataWoRevision for the label and annotation).
func testAccKubernetesSecretV1Config_dualWriteOnly(name string, dataRevision int, text string, binaryRevision int, frame string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = %d
  data_wo = {
    text = %q
  }

  binary_data_wo_revision = %d
  binary_data_wo = {
    frame = %q
  }
}
`, name, dataRevision, text, binaryRevision, frame)
}

func testAccKubernetesSecretV1Config_dataWoWithBinaryData(name, phase string, revision int, marker string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      phase = %q
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = %d
  data_wo = {
    marker = %q
  }

  binary_data = {
    frame = "AAEC"
  }
}
`, name, phase, revision, marker)
}

func testAccKubernetesSecretV1Config_binaryDataWoWithData(name, endpoint string, revision int, frame string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data = {
    endpoint = %q
  }

  binary_data_wo_revision = %d
  binary_data_wo = {
    frame = %q
  }
}
`, name, endpoint, revision, frame)
}

// testAccKubernetesSecretV1Config_binaryDataWoUnknownRevisionWithData is
// testAccKubernetesSecretV1Config_binaryDataWoWithData with binary_data_wo_revision taken from
// a terraform_data created in the same apply: unknown at plan time, 2 at apply.
func testAccKubernetesSecretV1Config_binaryDataWoUnknownRevisionWithData(name, endpoint, frame string) string {
	return fmt.Sprintf(`resource "terraform_data" "revision" {
  input = 2
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data = {
    endpoint = %q
  }

  binary_data_wo_revision = terraform_data.revision.output
  binary_data_wo = {
    frame = %q
  }
}
`, name, endpoint, frame)
}

// testAccKubernetesSecretV1Config_dataWoUnknownRevisionRemoved is
// testAccKubernetesSecretV1Config_dataWoRevision with a data_wo_revision that is unknown at
// plan time (it depends on a terraform_data created in the same apply) and null at apply.
func testAccKubernetesSecretV1Config_dataWoUnknownRevisionRemoved(name, password string) string {
	return fmt.Sprintf(`resource "terraform_data" "revision" {
  input = 2
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = terraform_data.revision.output > 100 ? 1 : null
  data_wo = {
    password = %q
  }
}
`, name, password)
}

// testAccKubernetesSecretV1Config_writeOnlyWithoutRevision: see
// testAccKubernetesSecretV1Config_dataWoRevision for the label and annotation.
func testAccKubernetesSecretV1Config_writeOnlyWithoutRevision(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "data" {
  metadata {
    name = "%[1]s-data"

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo = {
    password = "s3cr3t"
  }
}

resource "kubernetes_secret_v1" "binary" {
  metadata {
    name = "%[1]s-binary"

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  binary_data_wo = {
    frame = "AAEC"
  }
}
`, name)
}

// testAccKubernetesSecretV1Config_dataWithLabels is the readable counterpart of
// testAccKubernetesSecretV1Config_dataWoRevision, with the same label and annotation.
func testAccKubernetesSecretV1Config_dataWithLabels(name, password string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data = {
    username = "admin"
    password = %q
  }
}
`, name, password)
}

func testAccKubernetesSecretV1Config_binaryModeSwitch(name, frame string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data = {
    endpoint = "local"
  }

  binary_data = {
    frame = %q
  }
}
`, name, frame)
}

func testAccKubernetesSecretV1Config_binaryModeSwitchWo(name string, revision int, frame string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data = {
    endpoint = "local"
  }

  binary_data_wo_revision = %d
  binary_data_wo = {
    frame = %q
  }
}
`, name, revision, frame)
}

func testAccKubernetesSecretV1Config_importBinaryData(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "raw.bin" = "aGVsbG8="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_importDataWo(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data_wo_revision = 1
  data_wo = {
    password = "new"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_importBinaryDataWo(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  binary_data_wo_revision = 1
  binary_data_wo = {
    "frame.bin" = "bmV3LWZyYW1l"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_importBinaryDataImmutable(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_secret_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %[1]q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "raw.bin" = "aGVsbG8="
  }

  immutable                      = true
  wait_for_service_account_token = false
}
`, name)
}

func testAccKubernetesSecretV1Config_importBinaryDataWithLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      app = "mig"
    }
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "raw.bin" = "aGVsbG8="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_binaryDataDrift(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  binary_data = {
    "a.bin" = "aGVsbG8="
    "b.bin" = "d29ybGQ="
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_dataWoBinaryDataDrift(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q

    labels = {
      test = "writeonly"
    }

    annotations = {
      test = "writeonly"
    }
  }

  data_wo_revision = 1
  data_wo = {
    password = "wo-s3cr3t"
  }

  binary_data = {
    "blob.bin" = "YmluYXJ5LXYx"
  }
}
`, name)
}

func testAccKubernetesSecretV1Config_immutableFalse(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  immutable = false
}
`, name)
}

func testAccKubernetesSecretV1Config_namespacedWithLabel(name, namespace string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name      = %q
    namespace = %q

    labels = {
      app = "mig"
    }
  }

  data = {
    username = "admin"
  }
}
`, name, namespace)
}

func testAccKubernetesSecretV1Config_binaryDataValueWithData(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  binary_data = {
    "blob.bin" = %q
  }
}
`, name, value)
}

func testAccKubernetesSecretV1Config_timeoutsEmptyBlock(name string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  timeouts {}
}
`, name)
}

func testAccKubernetesSecretV1Config_timeoutsCreate(name, create string) string {
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }

  timeouts {
    create = %q
  }
}
`, name, create)
}

// testAccKubernetesSecretV1Config_mapsOmittedOrEmpty omits labels, annotations and
// binary_data, or sets each of them to {}.
func testAccKubernetesSecretV1Config_mapsOmittedOrEmpty(name string, empty bool) string {
	if !empty {
		return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name = %q
  }

  data = {
    username = "admin"
  }
}
`, name)
	}
	return fmt.Sprintf(`resource "kubernetes_secret_v1" "test" {
  metadata {
    name        = %q
    labels      = {}
    annotations = {}
  }

  data = {
    username = "admin"
  }

  binary_data = {}
}
`, name)
}
