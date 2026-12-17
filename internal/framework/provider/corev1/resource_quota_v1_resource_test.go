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

	k8sv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Terraform before 1.12 sends no identity on refresh, and acceptance tests run on current
// Terraform, which always sends one. This is the one Read case they cannot reach: the
// framework still requires an identity when Read removes a missing resource, so Read has to
// build it. The all-null identity of state upgraded from a release without identity is covered
// by TestAccKubernetesResourceQuotaV1_UpgradeFromSDKV2_disappears.
func TestResourceQuotaReadMissingSetsIdentity(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(metav1.Status{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
			Status:   metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound,
		})
	}))
	defer server.Close()
	conn, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	r := &corev1.ResourceQuotaV1{SDKv2Meta: func() any { return namespaceUpdateClientsets{client: conn} }}
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	raw := tfprotov6.RawState{JSON: []byte(`{"id":"team/quota","timeouts":null,
		"metadata":[{"annotations":null,"labels":null,"generate_name":"","name":"quota","namespace":"team","generation":0,"resource_version":"1","uid":"u"}],
		"spec":[{"hard":{"pods":"4"},"scope_selector":[],"scopes":null}]}`)}
	value, err := raw.Unmarshal(schemaResp.Schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	state := tfsdk.State{Schema: schemaResp.Schema, Raw: value}
	identitySchema := common.NamespacedIdentitySchema()
	identity := tfsdk.ResourceIdentity{Schema: identitySchema, Raw: tftypes.NewValue(identitySchema.Type().TerraformType(ctx), nil)}

	resp := fwresource.ReadResponse{State: state, Identity: &identity}
	r.Read(ctx, fwresource.ReadRequest{State: state, Identity: &identity}, &resp)
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Fatalf("a missing quota must be removed from state: %v", resp.Diagnostics)
	}
	var got common.NamespacedResourceIdentity
	if diags := resp.Identity.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	if got.Name.ValueString() != "quota" || got.Namespace.ValueString() != "team" ||
		got.Kind.ValueString() != "ResourceQuota" || got.APIVersion.ValueString() != "v1" {
		t.Fatalf("identity = %#v", got)
	}
}

// Acceptance tests ported from kubernetes/resource_kubernetes_resource_quota_v1_test.go, which
// now covers the deprecated SDKv2 alias. Differences from that file are noted where they occur.

const resourceQuotaResourceName = "kubernetes_resource_quota_v1.test"

func testAccResourceQuotaName() string {
	return fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

func testAccCheckKubernetesResourceQuotaV1Destroy(s *terraform.State) error {
	conn, err := mainClientset()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		// Both type names: a move test that fails partway leaves state under the old
		// address, and matching only the versioned one would let that leak pass silently.
		if rs.Type != "kubernetes_resource_quota_v1" && rs.Type != "kubernetes_resource_quota" {
			continue
		}
		namespace, name, _ := strings.Cut(rs.Primary.ID, "/")
		_, err := conn.CoreV1().ResourceQuotas(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking resource quota %q destruction: %w", rs.Primary.ID, err)
		}
		return fmt.Errorf("resource quota still exists: %s", rs.Primary.ID)
	}
	return nil
}

func testAccCheckKubernetesResourceQuotaV1Exists(n string, obj *k8sv1.ResourceQuota) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		namespace, name, _ := strings.Cut(rs.Primary.ID, "/")
		out, err := conn.CoreV1().ResourceQuotas(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*obj = *out
		return nil
	}
}

// testAccCheckResourceQuotaLiveHard reads the live object: state keeps the user's spelling, so
// only the API server can say what was actually sent.
func testAccCheckResourceQuotaLiveHard(n, key, want string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		var live k8sv1.ResourceQuota
		if err := testAccCheckKubernetesResourceQuotaV1Exists(n, &live)(s); err != nil {
			return err
		}
		got, ok := live.Spec.Hard[k8sv1.ResourceName(key)]
		if !ok {
			return fmt.Errorf("live spec.hard has no %q: %v", key, live.Spec.Hard)
		}
		wantQ := k8sresource.MustParse(want)
		if got.Cmp(wantQ) != 0 {
			return fmt.Errorf("live spec.hard[%q] = %s, want %s", key, got.String(), want)
		}
		return nil
	}
}

func testAccResourceQuotaDeleteOutOfBand(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		namespace, name, _ := strings.Cut(rs.Primary.ID, "/")
		return conn.CoreV1().ResourceQuotas(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	}
}

func TestAccKubernetesResourceQuotaV1_basic(t *testing.T) {
	name := testAccResourceQuotaName()
	annotations := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations")
	labels := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")
	// Every step below updates in place: the quota keeps its uid throughout.
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				// Required fields only: the optional maps stay null, they are not empty maps.
				Config: testAccKubernetesResourceQuotaV1Config_noSpec(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceQuotaResourceName, annotations, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceQuotaResourceName, labels, knownvalue.Null()),
					sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				},
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// Adding every optional field updates the quota in place.
				Config: testAccKubernetesResourceQuotaV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "id", name+"/"+name),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelFour", "four"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "3"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "2"),
					// SDKv2 asserted "2Gi" here: it stored the API's spelling of the "2048Mi" in
					// the config. State now keeps the spelling the user wrote (the quantity type's
					// semantic equality), and the live object is checked for the value.
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "2048Mi"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "limits.memory", "2Gi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "4"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					// Import has no configuration to take a spelling from, so it reports the
					// API's "2Gi" for the "2048Mi" in state. Equivalent values: see above.
					"spec.0.hard.limits.memory",
				},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if got := states[0].Attributes["spec.0.hard.limits.memory"]; got != "2Gi" {
						return fmt.Errorf("imported spec.hard[limits.memory] = %q, want the API's 2Gi", got)
					}
					return nil
				},
			},
			{
				Config: testAccKubernetesResourceQuotaV1Config_metaModified(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "3"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "2"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "2Gi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "4"),
				),
			},
			{
				Config: testAccKubernetesResourceQuotaV1Config_specModified(name),
				// Removing the maps from the configuration leaves them null, not empty.
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceQuotaResourceName, annotations, knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceQuotaResourceName, labels, knownvalue.Null()),
					sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "4"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "4"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.cpu", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "4Gi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "10"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "limits.memory", "4Gi"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_completeName(t *testing.T) {
	name := testAccResourceQuotaName()
	testAccResourceQuotaComplete(t, testAccKubernetesResourceQuotaV1Config_completeName(name),
		resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name))
}

func TestAccKubernetesResourceQuotaV1_completeGenerateName(t *testing.T) {
	prefix := testAccResourceQuotaName() + "-"
	testAccResourceQuotaComplete(t, testAccKubernetesResourceQuotaV1Config_completeGeneratedName(prefix),
		resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.generate_name", prefix),
			resource.TestMatchResourceAttr(resourceQuotaResourceName, "metadata.0.name", regexp.MustCompile("^"+regexp.QuoteMeta(prefix)+".+$")),
		))
}

// testAccResourceQuotaComplete creates a quota with every argument set, checks state, and
// import-verifies it. The configs use two scopes, two match expressions with different
// operators, and different create and update timeouts, so a mix-up of any pair is caught.
func testAccResourceQuotaComplete(t *testing.T, config string, nameCheck resource.TestCheckFunc) {
	t.Helper()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					nameCheck,
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "2"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "4"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.cpu", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "2"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scopes.*", "NotBestEffort"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scopes.*", "NotTerminating"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.#", "2"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.scope_name", "PriorityClass"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.operator", "In"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.0", "medium"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.1.scope_name", "CrossNamespacePodAffinity"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.1.operator", "Exists"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.1.values.#", "0"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "timeouts.create", "2m"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "timeouts.update", "3m"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// timeouts are practitioner intent and never stored on the server.
				// generate_name is not stored for this kind (kubernetes/kubernetes#44539).
				ImportStateVerifyIgnore: []string{"timeouts.create", "timeouts.update", "metadata.0.generate_name"},
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_generatedName(t *testing.T) {
	var conf k8sv1.ResourceQuota
	prefix := "tf-acc-test-"
	ns := testAccResourceQuotaName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_generatedName(ns, prefix),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.generate_name", prefix),
					resource.TestMatchResourceAttr(resourceQuotaResourceName, "metadata.0.name", regexp.MustCompile("^"+prefix)),
					resource.TestCheckResourceAttrSet(resourceQuotaResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "10"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "0"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// generate_name is not stored by the API server for this kind, so an import
				// cannot recover it (kubernetes/kubernetes#44539). SDKv2 listed no such entry
				// because it reported the empty string both sides; here it is null on import.
				ImportStateVerifyIgnore: []string{"metadata.0.generate_name"},
			},
		},
	})
}

// With generate_name, metadata.name is server-assigned. An in-place change must not turn into a
// replacement because the planned name is unknown.
func TestAccKubernetesResourceQuotaV1_generatedNameUpdateInPlace(t *testing.T) {
	ns := testAccResourceQuotaName()
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesResourceQuotaV1Config_generatedName(ns, "tf-acc-test-"),
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
			},
			{
				Config: testAccKubernetesResourceQuotaV1Config_generatedNameLabelled(ns, "tf-acc-test-"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check:             resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.added", "yes"),
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_withScopes(t *testing.T) {
	name := testAccResourceQuotaName()
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesResourceQuotaV1Config_withScopes(name),
				ConfigStateChecks: []statecheck.StateCheck{newUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.pods", "10"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scopes.*", "BestEffort"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// scopes is ForceNew in SDKv2, so changing it replaces the quota.
				Config: testAccKubernetesResourceQuotaV1Config_withScopesModified(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{newUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scopes.*", "NotBestEffort"),
				),
			},
		},
	})
}

// TestAccKubernetesResourceQuotaV1_removeScopedSpecReplaces covers the case where the whole spec
// block is removed after scopes was set. The Kubernetes API rejects a patch that tries to clear
// immutable scopes, so the provider must replace the quota instead of trying to update it.
// The scopes attribute's RequiresReplaceIf cannot catch this: it is absent from the plan once
// the block is gone, so the guard lives at the spec block level.
func TestAccKubernetesResourceQuotaV1_removeScopedSpecReplaces(t *testing.T) {
	name := testAccResourceQuotaName()
	newUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:            testAccKubernetesResourceQuotaV1Config_withScopes(name),
				ConfigStateChecks: []statecheck.StateCheck{newUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "1"),
				),
			},
			{
				// Removing the spec block entirely while scopes was set must replace the quota,
				// not attempt an in-place patch that the API would reject as immutable.
				Config: testAccKubernetesResourceQuotaV1Config_noSpec(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{newUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.#", "0"),
				),
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_scopeSelector(t *testing.T) {
	var conf k8sv1.ResourceQuota
	name := testAccResourceQuotaName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1ConfigScopeSelector(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.scope_name", "PriorityClass"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.operator", "In"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.*", "medium"),
				),
			},
			{
				ResourceName:      resourceQuotaResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccKubernetesResourceQuotaV1ConfigScopeSelectorModified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.operator", "NotIn"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.*", "large"),
				),
			},
			{
				Config: testAccKubernetesResourceQuotaV1ConfigMultipleMatchExpression(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.#", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.#", "2"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.operator", "NotIn"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.*", "large"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.1.operator", "In"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.1.values.*", "low"),
				),
			},
		},
	})
}

// spec.hard is a map of quantities with semantic equality. State keeps the spelling the user
// wrote, and the API's canonical form ("1" for "1000m", "500m" for "0.5") must neither
// leak into state nor show up as a diff on refresh or plan. This is the end-to-end proof that
// the framework applies the equality to map elements inside a nested block.
func TestAccKubernetesResourceQuotaV1_quantitySpelling(t *testing.T) {
	name := testAccResourceQuotaName()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				// Create: the API answers "1", "2Gi" and "500m"; state must keep what was written.
				Config:            testAccKubernetesResourceQuotaV1Config_spelling(name, "1000m", "2048Mi", "0.5"),
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "1000m"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "2048Mi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.cpu", "0.5"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "limits.cpu", "1"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "limits.memory", "2Gi"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "requests.cpu", "500m"),
				),
			},
			{
				// Refresh: Read returns the canonical form; semantic equality must keep the prior one.
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "1000m"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "2048Mi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.cpu", "0.5"),
				),
			},
			{
				// Plan: the same config is a no-op.
				Config:           testAccKubernetesResourceQuotaV1Config_spelling(name, "1000m", "2048Mi", "0.5"),
				ConfigPlanChecks: empty,
			},
			{
				// Update that changes only the spelling: the value is the same, so the quota is
				// updated in place and the spec is untouched.
				Config: testAccKubernetesResourceQuotaV1Config_spelling(name, "1", "2Gi", "500m"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.cpu", "1"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "2Gi"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.cpu", "500m"),
				),
			},
			{
				// Update that changes a value, written in a non-canonical spelling.
				Config: testAccKubernetesResourceQuotaV1Config_spelling(name, "1", "3072Mi", "500m"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath)},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "3072Mi"),
					testAccCheckResourceQuotaLiveHard(resourceQuotaResourceName, "limits.memory", "3Gi"),
				),
			},
			{
				// Refresh after a real update.
				RefreshState: true,
				Check:        resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.limits.memory", "3072Mi"),
			},
			{
				Config:           testAccKubernetesResourceQuotaV1Config_spelling(name, "1", "3072Mi", "500m"),
				ConfigPlanChecks: empty,
			},
		},
	})
}

// SDKv2 stored an omitted spec as a spec with empty collections. The framework keeps it
// omitted, and an explicit empty block stays an empty block.
func TestAccKubernetesResourceQuotaV1_noSpec(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   func(name string) string
		wantSpec string
	}{
		{"omitted", testAccKubernetesResourceQuotaV1Config_noSpec, "0"},
		{"emptyBlock", testAccKubernetesResourceQuotaV1Config_emptySpec, "1"},
		{"emptyHard", testAccKubernetesResourceQuotaV1Config_emptyHard, "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.config(testAccResourceQuotaName())
			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
				Steps: []resource.TestStep{
					{
						Config: cfg,
						Check:  resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.#", tc.wantSpec),
					},
					{
						Config:           cfg,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					},
				},
			})
		})
	}
}

func TestAccKubernetesResourceQuotaV1_timeouts(t *testing.T) {
	name := testAccResourceQuotaName()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_timeouts(name, "2m"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "timeouts.create", "2m"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "timeouts.update", "2m"),
				),
			},
			{
				// A timeouts-only change is applied without touching the quota.
				Config: testAccKubernetesResourceQuotaV1Config_timeouts(name, "3m"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(resourceQuotaResourceName, "timeouts.update", "3m"),
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_identity(t *testing.T) {
	name := testAccResourceQuotaName()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_withScopes(name),
				// api_version and kind are literals because client-go's typed clients clear
				// TypeMeta on responses; the resource hardcodes them for the same reason.
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(resourceQuotaResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact(name),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ResourceQuota"),
					}),
				},
			},
			{
				// An import block asserts a no-op plan and an unchanged identity.
				ResourceName:    resourceQuotaResourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestAccKubernetesResourceQuotaV1_importInvalidID(t *testing.T) {
	for _, tc := range []struct{ name, id string }{
		{"missingSlash", "quota"},
		{"extraSlash", "team/quota/extra"},
		{"emptyNamespace", "/quota"},
		{"emptyName", "team/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
				Steps: []resource.TestStep{
					{Config: testAccKubernetesResourceQuotaV1Config_withScopes(testAccResourceQuotaName())},
					{
						ResourceName:  resourceQuotaResourceName,
						ImportState:   true,
						ImportStateId: tc.id,
						ExpectError:   regexp.MustCompile("(?i)invalid resource ID"),
					},
				},
			})
		})
	}
}

func TestAccKubernetesResourceQuotaV1_importInvalidIdentity(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"wrongKind", `kind        = "ResourceQuota"`, `kind        = "LimitRange"`},
		{"wrongAPIVersion", `api_version = "v1"`, `api_version = "v2"`},
		{"emptyName", `    name        = %q`, `    name        = ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := testAccResourceQuotaName()
			config := testAccKubernetesResourceQuotaV1Config_withScopes(name) + fmt.Sprintf(`
import {
  to = kubernetes_resource_quota_v1.test
  identity = {
    namespace   = %[1]q
    name        = %[1]q
    kind        = "ResourceQuota"
    api_version = "v1"
  }
}
`, name)
			old := strings.ReplaceAll(tc.old, "%q", fmt.Sprintf("%q", name))
			if !strings.Contains(config, old) {
				t.Fatalf("test bug: %q not in config", old)
			}
			config = strings.Replace(config, old, tc.replacement, 1)

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
				Steps: []resource.TestStep{
					{Config: testAccKubernetesResourceQuotaV1Config_withScopes(name)},
					{
						ResourceName:           resourceQuotaResourceName,
						ImportState:            true,
						ImportStateKind:        resource.ImportBlockWithResourceIdentity,
						ImportStateConfigExact: true,
						Config:                 config,
						ExpectError:            regexp.MustCompile("(?i)invalid identity import"),
					},
				},
			})
		})
	}
}

// An identity without a namespace imports from the default namespace, as in the other
// namespaced resources.
func TestAccKubernetesResourceQuotaV1_importIdentityDefaultNamespace(t *testing.T) {
	name := testAccResourceQuotaName()
	config := testAccKubernetesResourceQuotaV1Config_defaultNamespace(name)
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0.namespace", "default"),
			},
			{
				// The import plan must be import-only, with no change to the quota.
				ResourceName:           resourceQuotaResourceName,
				ImportState:            true,
				ImportStateKind:        resource.ImportBlockWithResourceIdentity,
				ImportStateConfigExact: true,
				Config: config + fmt.Sprintf(`
import {
  to = kubernetes_resource_quota_v1.test
  identity = {
    name        = %q
    kind        = "ResourceQuota"
    api_version = "v1"
  }
}
`, name),
			},
		},
	})
}

// CrossNamespacePodAffinity is a scope SDKv2 rejected, which the Kubernetes API accepts. It is
// also covered in a scope selector by the complete tests.
func TestAccKubernetesResourceQuotaV1_crossNamespacePodAffinityScope(t *testing.T) {
	name := testAccResourceQuotaName()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_crossNamespacePodAffinityScope(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scopes.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scopes.*", "CrossNamespacePodAffinity"),
				),
			},
		},
	})
}

// VolumeAttributesClass is a scope SDKv2 rejected. Kubernetes accepts it from 1.33.
func TestAccKubernetesResourceQuotaV1_volumeAttributesClassScope(t *testing.T) {
	name := testAccResourceQuotaName()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			skipIfClusterVersionLessThan(t, "1.33.0")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_volumeAttributesClassSelector(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.scope_name", "VolumeAttributesClass"),
					resource.TestCheckTypeSetElemAttr(resourceQuotaResourceName, "spec.0.scope_selector.0.match_expression.0.values.*", "gold"),
					resource.TestCheckResourceAttr(resourceQuotaResourceName, "spec.0.hard.requests.storage", "10Gi"),
				),
			},
		},
	})
}

// Deleted outside Terraform: the next plan recreates it instead of failing on a 404.
func TestAccKubernetesResourceQuotaV1_disappears(t *testing.T) {
	var conf k8sv1.ResourceQuota
	name := testAccResourceQuotaName()
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesResourceQuotaV1Config_withScopes(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
					testAccResourceQuotaDeleteOutOfBand(resourceQuotaResourceName),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccKubernetesResourceQuotaV1Config_withScopes(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionCreate),
				}},
				Check: testAccCheckKubernetesResourceQuotaV1Exists(resourceQuotaResourceName, &conf),
			},
			{
				Config:           testAccKubernetesResourceQuotaV1Config_withScopes(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

// Negative validators: each config is rejected during planning, before any API call. The null
// entries were accepted by SDKv2 and silently dropped.
func TestAccKubernetesResourceQuotaV1_invalidConfig(t *testing.T) {
	for _, tc := range []struct {
		name, config, want string
	}{
		{"nullLabel", testAccKubernetesResourceQuotaV1Config_nullLabel(), `(?s)Invalid Attribute Value.*value must be a string`},
		{"invalidQuantity", testAccKubernetesResourceQuotaV1Config_invalidPods(`"abc"`), `(?s)Invalid Attribute Value.*hard`},
		{"nullQuantity", testAccKubernetesResourceQuotaV1Config_invalidPods("null"), `(?s)Invalid Attribute Value.*quantity`},
		{"invalidScope", testAccKubernetesResourceQuotaV1Config_invalidScope(), `(?s)Invalid Attribute Value.*got:\s+"Bogus"`},
		{"invalidScopeName", testAccKubernetesResourceQuotaV1Config_invalidMatchExpression("Bogus", "Exists"), `(?s)Invalid Attribute Value.*got:\s+"Bogus"`},
		{"invalidOperator", testAccKubernetesResourceQuotaV1Config_invalidMatchExpression("PriorityClass", "Bogus"), `(?s)Invalid Attribute Value.*got:\s+"Bogus"`},
		{"twoSpecs", testAccKubernetesResourceQuotaV1Config_twoSpecs(), `(?s)spec.*at most 1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      tc.config,
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.want),
				}},
			})
		})
	}
}

func testAccKubernetesResourceQuotaV1Config_nullLabel() string {
	return `resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = "tf-acc-test-invalid"
    namespace = "default"

    labels = {
      keep     = "x"
      optional = null
    }
  }
}
`
}

// invalidPods takes the pods value as an HCL expression, such as "\"abc\"" or "null".
func testAccKubernetesResourceQuotaV1Config_invalidPods(pods string) string {
	return fmt.Sprintf(`resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = "tf-acc-test-invalid"
    namespace = "default"
  }

  spec {
    hard = {
      pods = %s
    }
  }
}
`, pods)
}

func testAccKubernetesResourceQuotaV1Config_invalidScope() string {
	return `resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = "tf-acc-test-invalid"
    namespace = "default"
  }

  spec {
    scopes = ["Bogus"]
  }
}
`
}

func testAccKubernetesResourceQuotaV1Config_invalidMatchExpression(scopeName, operator string) string {
	return fmt.Sprintf(`resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = "tf-acc-test-invalid"
    namespace = "default"
  }

  spec {
    scope_selector {
      match_expression {
        scope_name = %q
        operator   = %q
      }
    }
  }
}
`, scopeName, operator)
}

func testAccKubernetesResourceQuotaV1Config_twoSpecs() string {
	return `resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = "tf-acc-test-invalid"
    namespace = "default"
  }

  spec {}
  spec {}
}
`
}

func testAccKubernetesResourceQuotaV1Config_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 2
      "limits.memory" = "2048Mi"
      pods            = 4
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_metaModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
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

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 2
      "limits.memory" = "2Gi"
      pods            = 4
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_specModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 4
      "requests.cpu"  = 1
      "limits.memory" = "4Gi"
      pods            = 10
    }
  }
}
`, name)
}

// completeName and completeGeneratedName set every argument except the one that conflicts:
// metadata.name with metadata.generate_name.
func testAccKubernetesResourceQuotaV1Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name

    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne = "one"
    }
  }

  spec {
    hard = {
      pods           = 4
      "requests.cpu" = 1
    }

    scopes = ["NotBestEffort", "NotTerminating"]

    scope_selector {
      match_expression {
        scope_name = "PriorityClass"
        operator   = "In"
        values     = ["medium"]
      }

      match_expression {
        scope_name = "CrossNamespacePodAffinity"
        operator   = "Exists"
      }
    }
  }

  timeouts {
    create = "2m"
    update = "3m"
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_completeGeneratedName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = "%[1]sns"
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    generate_name = %[1]q
    namespace     = kubernetes_namespace_v1.test.metadata[0].name

    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne = "one"
    }
  }

  spec {
    hard = {
      pods           = 4
      "requests.cpu" = 1
    }

    scopes = ["NotBestEffort", "NotTerminating"]

    scope_selector {
      match_expression {
        scope_name = "PriorityClass"
        operator   = "In"
        values     = ["medium"]
      }

      match_expression {
        scope_name = "CrossNamespacePodAffinity"
        operator   = "Exists"
      }
    }
  }

  timeouts {
    create = "2m"
    update = "3m"
  }
}
`, prefix)
}

func testAccKubernetesResourceQuotaV1Config_generatedName(ns, prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    generate_name = %[2]q
    namespace     = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      pods = 10
    }
  }
}
`, ns, prefix)
}

func testAccKubernetesResourceQuotaV1Config_generatedNameLabelled(ns, prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    generate_name = %[2]q
    namespace     = kubernetes_namespace_v1.test.metadata[0].name

    labels = {
      added = "yes"
    }
  }

  spec {
    hard = {
      pods = 10
    }
  }
}
`, ns, prefix)
}

func testAccKubernetesResourceQuotaV1Config_withScopes(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      pods = 10
    }

    scopes = ["BestEffort"]
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_withScopesModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      pods = 10
    }

    scopes = ["NotBestEffort"]
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1ConfigScopeSelector(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 2
      "limits.memory" = "2Gi"
      pods            = 4
    }

    scope_selector {
      match_expression {
        scope_name = "PriorityClass"
        operator   = "In"
        values     = ["medium"]
      }
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1ConfigScopeSelectorModified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 2
      "limits.memory" = "2Gi"
      pods            = 4
    }

    scope_selector {
      match_expression {
        scope_name = "PriorityClass"
        operator   = "NotIn"
        values     = ["large"]
      }
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1ConfigMultipleMatchExpression(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
    }

    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
      TestLabelFour  = "four"
    }

    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = 2
      "limits.memory" = "2Gi"
      pods            = 4
    }

    scope_selector {
      match_expression {
        scope_name = "PriorityClass"
        operator   = "NotIn"
        values     = ["large"]
      }
      match_expression {
        scope_name = "PriorityClass"
        operator   = "In"
        values     = ["low"]
      }
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_spelling(name, cpu, memory, requests string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "limits.cpu"    = %[2]q
      "limits.memory" = %[3]q
      "requests.cpu"  = %[4]q
    }
  }
}
`, name, cpu, memory, requests)
}

// noSpec has only the required arguments: no spec block.
func testAccKubernetesResourceQuotaV1Config_noSpec(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_emptySpec(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {}
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_emptyHard(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {}
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_timeouts(name, timeout string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      pods = 10
    }
  }

  timeouts {
    create = "2m"
    update = %[2]q
  }
}
`, name, timeout)
}

// Another controller can own annotations or labels that Terraform does not manage. An update to
// one map must not remove keys from the other. Two routes keep a key out of state:
//
//   - internal keys, filtered by common.FlattenNamespacedMetadata for every resource; and
//   - keys matched by the provider's ignore_annotations / ignore_labels, which need the
//     muxed server so the HCL provider block is honoured.
//
// The assertions read the live object: the ignored key is in neither the plan nor state.
func TestAccKubernetesResourceQuotaV1_updateDoesNotAffectIgnoredMetadata(t *testing.T) {
	muxFactories := map[string]func() (tfprotov6.ProviderServer, error){
		"kubernetes": func() (tfprotov6.ProviderServer, error) {
			return mux.MuxServer(context.Background(), "test")
		},
	}

	for _, tc := range []struct {
		name          string
		ignored       string // the map Terraform does not manage
		managed       string // the map the update changes
		key           string
		providerBlock string
		factories     map[string]func() (tfprotov6.ProviderServer, error)
	}{
		{
			name: "internal annotation survives a label update", ignored: "annotations", managed: "labels",
			key: ignoredQuotaMetadataKey, factories: testAccProtoV6ProviderFactories,
		},
		{
			name: "internal label survives an annotation update", ignored: "labels", managed: "annotations",
			key: ignoredQuotaMetadataKey, factories: testAccProtoV6ProviderFactories,
		},
		{
			name: "ignore_annotations survives a label update", ignored: "annotations", managed: "labels",
			key:           "outside.example/keep",
			providerBlock: "provider \"kubernetes\" {\n  ignore_annotations = [\"^outside[.]example/keep$\"]\n}\n",
			factories:     muxFactories,
		},
		{
			name: "ignore_labels survives an annotation update", ignored: "labels", managed: "annotations",
			key:           "outside.example/keep",
			providerBlock: "provider \"kubernetes\" {\n  ignore_labels = [\"^outside[.]example/keep$\"]\n}\n",
			factories:     muxFactories,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := testAccResourceQuotaName()
			sameUID := statecheck.CompareValue(compare.ValuesSame())

			// config leaves the ignored map out; configEmptyIgnored declares it as {}.
			config := func(value string) string {
				return tc.providerBlock + testAccKubernetesResourceQuotaV1Config_managedMetadata(name, tc.managed, value)
			}
			configEmptyIgnored := func(value string) string {
				return tc.providerBlock + testAccKubernetesResourceQuotaV1Config_metadataEntryEmptyMap(name, tc.managed, "managed", value, tc.ignored)
			}

			// Every step re-plans after applying: an apply that leaves state disagreeing with
			// the API would show up here rather than in the next test run.
			settles := func(preApply ...plancheck.PlanCheck) resource.ConfigPlanChecks {
				return resource.ConfigPlanChecks{
					PreApply:             preApply,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				}
			}
			update := settles(plancheck.ExpectResourceAction(resourceQuotaResourceName, plancheck.ResourceActionUpdate))

			ignoredPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey(tc.ignored)
			// The ignored map is null in state whether it is omitted or declared empty: the
			// live key is filtered out either way.
			ignoredIsNull := []statecheck.StateCheck{
				statecheck.ExpectKnownValue(resourceQuotaResourceName, ignoredPath, knownvalue.Null()),
			}
			ignoredIsEmpty := []statecheck.StateCheck{
				statecheck.ExpectKnownValue(resourceQuotaResourceName, ignoredPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
			}

			// Each update keeps the uid: the quota is never replaced.
			keepsUID := func(checks ...statecheck.StateCheck) []statecheck.StateCheck {
				return append(checks, sameUID.AddStateValue(resourceQuotaResourceName, resourceQuotaUIDPath))
			}

			survived := resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0."+tc.managed+".managed", "after"),
				testAccCheckQuotaMetadataKey(name, tc.ignored, tc.key),
			)

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: tc.factories,
				CheckDestroy:             testAccCheckKubernetesResourceQuotaV1Destroy,
				Steps: []resource.TestStep{
					{
						Config:            config("before"),
						ConfigPlanChecks:  settles(),
						ConfigStateChecks: keepsUID(),
					},
					{
						// Another controller writes the key Terraform does not manage.
						PreConfig: func() { testAccInjectQuotaMetadataKey(t, name, tc.ignored, tc.key) },
						// Filtered out of state, so adopting it plans nothing.
						Config:            config("before"),
						ConfigPlanChecks:  settles(plancheck.ExpectEmptyPlan()),
						ConfigStateChecks: ignoredIsNull,
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(resourceQuotaResourceName, "metadata.0."+tc.managed+".managed", "before"),
							testAccCheckQuotaMetadataKey(name, tc.ignored, tc.key),
						),
					},
					{
						// The update the practitioner asked for must not touch the other map.
						Config:            config("after"),
						ConfigPlanChecks:  update,
						ConfigStateChecks: keepsUID(ignoredIsNull...),
						Check:             survived,
					},
					{
						// null -> {} on the ignored map: a state-only change, since neither
						// side names a key. The live key must still survive.
						Config:            configEmptyIgnored("after"),
						ConfigPlanChecks:  update,
						ConfigStateChecks: keepsUID(ignoredIsEmpty...),
						Check:             survived,
					},
					{
						// and back, {} -> null.
						Config:            config("after"),
						ConfigPlanChecks:  update,
						ConfigStateChecks: keepsUID(ignoredIsNull...),
						Check:             survived,
					},
				},
			})
		})
	}
}

// defaultNamespace omits metadata.namespace, so the quota goes into "default".
func testAccKubernetesResourceQuotaV1Config_defaultNamespace(name string) string {
	return fmt.Sprintf(`resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name = %q
  }

  spec {
    hard = {
      pods = 10
    }
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_crossNamespacePodAffinityScope(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      pods = 4
    }

    scopes = ["CrossNamespacePodAffinity"]
  }
}
`, name)
}

func testAccKubernetesResourceQuotaV1Config_volumeAttributesClassSelector(name string) string {
	return fmt.Sprintf(`resource "kubernetes_namespace_v1" "test" {
  metadata {
    name = %[1]q
  }
}

resource "kubernetes_resource_quota_v1" "test" {
  metadata {
    name      = %[1]q
    namespace = kubernetes_namespace_v1.test.metadata[0].name
  }

  spec {
    hard = {
      "requests.storage"     = "10Gi"
      persistentvolumeclaims = 5
    }

    scope_selector {
      match_expression {
        scope_name = "VolumeAttributesClass"
        operator   = "In"
        values     = ["gold"]
      }
    }
  }
}
`, name)
}
