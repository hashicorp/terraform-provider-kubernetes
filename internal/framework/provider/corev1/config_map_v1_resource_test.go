// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"sync"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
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
	k8sv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	client "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// configMapFakeMeta satisfies both interfaces the resource asserts on SDKv2 meta, backed by
// a clientset pointed at a test server.
type configMapFakeMeta struct {
	kubernetes.KubeClientsets
	client *client.Clientset
}

func (m configMapFakeMeta) MainClientset() (*client.Clientset, error) { return m.client, nil }
func (configMapFakeMeta) GetIgnoreAnnotations() []string              { return nil }
func (configMapFakeMeta) GetIgnoreLabels() []string                   { return nil }

type configMapRecordedRequest struct {
	Method, Path, ContentType, Body string
}

// configMapServer answers every request with the given status and body and records them.
func configMapServer(t *testing.T, status int, body any) (*corev1.ConfigMapV1, func() []configMapRecordedRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []configMapRecordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		mu.Lock()
		seen = append(seen, configMapRecordedRequest{req.Method, req.URL.Path, req.Header.Get("Content-Type"), string(b)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(server.Close)
	conn, err := client.NewForConfig(&rest.Config{Host: server.URL, ContentConfig: rest.ContentConfig{ContentType: "application/json"}})
	if err != nil {
		t.Fatal(err)
	}
	r := &corev1.ConfigMapV1{SDKv2Meta: func() any { return configMapFakeMeta{client: conn} }}
	return r, func() []configMapRecordedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]configMapRecordedRequest(nil), seen...)
	}
}

func configMapStatusBody(code int) metav1.Status {
	return metav1.Status{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   "Failure", Code: int32(code), Message: http.StatusText(code),
	}
}

func configMapSchema(t *testing.T) frameworkresource.SchemaResponse {
	t.Helper()
	var resp frameworkresource.SchemaResponse
	(&corev1.ConfigMapV1{}).Schema(context.Background(), frameworkresource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp
}

// configMapState builds a tfsdk.State from SDKv2-shaped JSON so the test exercises real
// decoding, not hand-populated models.
func configMapState(t *testing.T, raw string) tfsdk.State {
	t.Helper()
	s := configMapSchema(t)
	v, err := (&tfprotov6.RawState{JSON: []byte(raw)}).Unmarshal(s.Schema.Type().TerraformType(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	return tfsdk.State{Schema: s.Schema, Raw: v}
}

func configMapNullIdentity(t *testing.T) tfsdk.ResourceIdentity {
	t.Helper()
	s := common.NamespacedIdentitySchema()
	return tfsdk.ResourceIdentity{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
}

const storedConfigMap = `{
	"id":"team/cfg",
	"metadata":[{"name":"cfg","namespace":"team","uid":"uid-1","resource_version":"10","generation":0,
		"labels":null,"annotations":null,"generate_name":null}],
	"data":{"one":"first"},
	"binary_data":null,
	"immutable":false
}`

// upgradedPreIdentity returns the identity the framework holds for state written before
// ConfigMap had identity (provider 2.36.0 and older), produced by the resource's own
// UpgradeIdentity. It is a known object whose attributes are all null, so Raw.IsNull() is
// false while Raw.IsFullyNull() is true.
func upgradedPreIdentity(t *testing.T) tfsdk.ResourceIdentity {
	t.Helper()
	ctx := context.Background()
	upgrader, ok := (&corev1.ConfigMapV1{}).UpgradeIdentity(ctx)[0]
	if !ok {
		t.Fatal("missing version 0 upgrader")
	}
	identity := configMapNullIdentity(t)
	resp := frameworkresource.UpgradeIdentityResponse{Identity: &identity}
	upgrader.IdentityUpgrader(ctx, frameworkresource.UpgradeIdentityRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if resp.Identity.Raw.IsNull() || !resp.Identity.Raw.IsFullyNull() {
		t.Fatalf("test setup: upgraded pre-identity must be a known object with null attributes, got %s", resp.Identity.Raw)
	}
	return *resp.Identity
}

// Read on a missing ConfigMap removes it from state, and the framework then rejects a
// fully null identity. So Read must build one both when Terraform sent none (before 1.12)
// and when state was upgraded from a pre-identity SDKv2 release, and must keep an identity
// that is already set. Any other API error must leave state and identity untouched.
//
// This is a unit test because a null identity is only sent by Terraform before 1.12, which
// the acceptance tests on current Terraform cannot reach. The upgraded pre-identity case is
// also covered end to end by TestAccConfigMapV1_UpgradeFromSDKV2PreIdentity_disappears.
func TestConfigMapReadMissingAndErrors(t *testing.T) {
	ctx := context.Background()
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError} {
		for _, stored := range []string{"null", "upgradedPreIdentity", "set"} {
			t.Run(fmt.Sprintf("%s/identity=%s", http.StatusText(status), stored), func(t *testing.T) {
				r, reqs := configMapServer(t, status, configMapStatusBody(status))
				state := configMapState(t, storedConfigMap)

				identity := configMapNullIdentity(t)
				wantIdentity := configMapIdentityValue("team", "cfg", "v1", "ConfigMap")
				switch stored {
				case "upgradedPreIdentity":
					identity = upgradedPreIdentity(t)
				case "set":
					// A name differing from the ID proves an existing identity is not rebuilt.
					wantIdentity = configMapIdentityValue("team", "existing", "v1", "ConfigMap")
					if d := identity.Set(ctx, wantIdentity); d.HasError() {
						t.Fatal(d)
					}
				}

				respIdentity := identity
				resp := frameworkresource.ReadResponse{State: state, Identity: &respIdentity}
				r.Read(ctx, frameworkresource.ReadRequest{State: state, Identity: &identity}, &resp)

				got := reqs()
				if len(got) != 1 || got[0].Method != http.MethodGet || got[0].Path != "/api/v1/namespaces/team/configmaps/cfg" {
					t.Fatalf("unexpected requests: %+v", got)
				}
				if status != http.StatusNotFound {
					if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) || !resp.Identity.Raw.Equal(identity.Raw) {
						t.Fatalf("API failure must be an error that preserves state and identity: %v", resp.Diagnostics)
					}
					return
				}
				if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
					t.Fatalf("a missing ConfigMap must be removed from state: %v", resp.Diagnostics)
				}
				// The framework's own post-Read check: a fully null identity is rejected.
				if resp.Identity.Raw.IsFullyNull() {
					t.Fatal("identity is fully null after removing the resource; the framework rejects this with \"Missing Resource Identity After Read\"")
				}
				var gotIdentity common.NamespacedResourceIdentity
				if d := resp.Identity.Get(ctx, &gotIdentity); d.HasError() {
					t.Fatal(d)
				}
				if !reflect.DeepEqual(gotIdentity, wantIdentity) {
					t.Fatalf("identity = %#v, want %#v", gotIdentity, wantIdentity)
				}
			})
		}
	}
}

func configMapIdentityValue(namespace, name, apiVersion, kind string) common.NamespacedResourceIdentity {
	ns := types.StringValue(namespace)
	if namespace == "" {
		ns = types.StringNull()
	}
	return common.NamespacedResourceIdentity{
		ResourceIdentity: common.ResourceIdentity{
			Name: types.StringValue(name), Kind: types.StringValue(kind), APIVersion: types.StringValue(apiVersion),
		},
		Namespace: ns,
	}
}

const configMapResourceName = "kubernetes_config_map_v1.test"

// Acceptance tests for the Framework kubernetes_config_map_v1. They port the SDKv2 tests in
// kubernetes/resource_kubernetes_config_map_v1_test.go (basic, binaryData, generatedName,
// immutable, identity) and add the cases only the Framework can express: null versus empty
// maps, drift, and a ConfigMap deleted behind Terraform's back.

func testAccCheckConfigMapV1Data(m *k8sv1.ConfigMap, expected map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if len(expected) == 0 && len(m.Data) == 0 {
			return nil
		}
		if !reflect.DeepEqual(m.Data, expected) {
			return fmt.Errorf("%s data don't match.\nExpected: %q\nGiven: %q", m.Name, expected, m.Data)
		}
		return nil
	}
}

func testAccCheckKubernetesConfigMapV1Destroy(s *terraform.State) error {
	conn, err := mainClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, rs := range s.RootModule().Resources {
		// Both type names: a MoveState test that fails partway leaves state under the
		// deprecated address, and matching only one would let a leak pass silently.
		if rs.Type != "kubernetes_config_map_v1" && rs.Type != "kubernetes_config_map" {
			continue
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		_, err = conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking config map %q destruction: %w", rs.Primary.ID, err)
		}
		return fmt.Errorf("config map still exists: %s", rs.Primary.ID)
	}
	return nil
}

func testAccCheckKubernetesConfigMapV1Exists(n string, obj *k8sv1.ConfigMap) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		namespace, name, err := kubernetes.IdParts(rs.Primary.ID)
		if err != nil {
			return err
		}
		out, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		*obj = *out
		return nil
	}
}

// testAccConfigMapFixtureDir is the absolute path of kubernetes/test-fixtures. Absolute
// because Terraform resolves filebase64 against its own working directory, not the
// package under test.
func testAccConfigMapFixtureDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../kubernetes/test-fixtures")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestAccConfigMapV1_basic starts from the required fields only, moves to every field except
// generate_name, and then changes the mutable fields in later steps. Every update is in place
// (same uid), and an import after each step shows the API holds what state says. It carries
// the steps and assertions of the SDKv2 TestAccKubernetesConfigMapV1_basic it replaces
// (_emptyData, _basic, _modified, _noData).
func TestAccConfigMapV1_basic(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	expectUpdate := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
		},
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			// Required fields only: omitted maps are null, not {}.
			{
				Config: testAccConfigMapV1Config_noData(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "id", "default/"+name),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
					testAccCheckConfigMapV1Data(&conf, map[string]string{}),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// SDKv2 step 1: metadata maps and an explicit empty data map.
			{
				Config:           testAccConfigMapV1Config_emptyData(name),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// SDKv2 step 3: data added.
			{
				Config:           testAccConfigMapV1Config_basic(name),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.TestAnnotationTwo", "two"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelTwo", "two"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "second"),
					testAccCheckConfigMapV1Data(&conf, map[string]string{"one": "first", "two": "second"}),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Every field except generate_name.
			{
				Config:           testAccConfigMapV1Config_all(name),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "UmF3IGRhdGE="),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// SDKv2 step 4: a key added and a key removed in each map; binary_data removed.
			{
				Config:           testAccConfigMapV1Config_modified(name),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.TestAnnotationOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.Different", "1234"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelOne", "one"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelThree", "three"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "3"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "second"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.nine", "ninth"),
					testAccCheckConfigMapV1Data(&conf, map[string]string{"one": "first", "two": "second", "nine": "ninth"}),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// SDKv2 step 5: back to the required fields; every map returns to null.
			{
				Config:           testAccConfigMapV1Config_noData(name),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
					testAccCheckConfigMapV1Data(&conf, map[string]string{}),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccConfigMapV1_binaryData(t *testing.T) {
	var conf k8sv1.ConfigMap
	prefix := "tf-acc-test-gen-"
	dir := testAccConfigMapFixtureDir(t)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_binaryData(prefix, dir),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "second"),
				),
			},
			{
				Config: testAccConfigMapV1Config_binaryData2(prefix, dir),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.%", "3"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "UmF3IGRhdGEgc2hvdWxkIGNvbWUgYmFjayBhcyBpcyBpbiB0aGUgcG9k"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.three", "third"),
				),
			},
			// The API holds decoded bytes; Read must re-encode them to the planned base64
			// or this refresh-and-plan would be non-empty.
			{
				Config: testAccConfigMapV1Config_binaryData2(prefix, dir),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccConfigMapV1_invalidBinaryData(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccConfigMapV1Config_invalidBinaryData(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must be a base64-encoded string`),
			},
		},
	})
}

func TestAccConfigMapV1_generatedName(t *testing.T) {
	var conf k8sv1.ConfigMap
	prefix := "tf-acc-test-gen-"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_generatedName(prefix),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), knownvalue.Null()),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.generate_name", prefix),
					resource.TestMatchResourceAttr(configMapResourceName, "metadata.0.name", regexp.MustCompile("^"+prefix)),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(configMapResourceName, "metadata.0.uid"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// A server-assigned name must not make the next plan replace the object.
			{
				Config: testAccConfigMapV1Config_generatedName(prefix),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccConfigMapV1_nameAndGenerateName verifies that setting both name and generate_name
// is accepted. Namespaced metadata only warns about it (TestMetadataNameAndGenerateName
// covers the warning): Kubernetes creates the Config Map under name, ignores the prefix,
// and still returns it, so the next plan is empty.
func TestAccConfigMapV1_nameAndGenerateName(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_nameAndGenerateName(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					func(*terraform.State) error {
						if conf.Name != name || conf.GenerateName != name+"-" {
							return fmt.Errorf("API object has name %q and generateName %q, want %q and %q", conf.Name, conf.GenerateName, name, name+"-")
						}
						return nil
					},
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.generate_name", name+"-"),
				),
			},
			{
				Config: testAccConfigMapV1Config_nameAndGenerateName(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// The upgrade guide's fix: removing name and keeping generate_name clears the
			// warning without replacing the Config Map.
			{
				Config: testAccConfigMapV1Config_generateNameOnly(name + "-"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
			},
		},
	})
}

// TestAccConfigMapV1_immutable ports the SDKv2 TestAccKubernetesConfigMap_immutable steps
// and assertions, then adds the transitions SDKv2 never tested. Once the object is immutable
// in state, any change to data, binary_data or immutable replaces it, as in SDKv2's
// CustomizeDiff; turning immutable on is decided by the prior value, so it is an update.
func TestAccConfigMapV1_immutable(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	// Compared from step 2, after its replacement: steps 3 and 4 must keep that object.
	sameUIDAfterReplace := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			// SDKv2: create with immutable set to true.
			{
				Config: testAccConfigMapV1Config_immutable(name, true, "second"),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "second"),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
				),
			},
			// SDKv2: change immutable to false, which replaces the object.
			{
				Config: testAccConfigMapV1Config_immutable(name, false, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUIDAfterReplace.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "second"),
				),
			},
			// SDKv2: update data while immutable is false, in place.
			{
				Config: testAccConfigMapV1Config_immutable(name, false, "third"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUIDAfterReplace.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "third"),
				),
			},
			// Turning immutable back on: the prior value is false, so this is an update.
			{
				Config: testAccConfigMapV1Config_immutable(name, true, "third"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUIDAfterReplace.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
			},
			// A data change on an immutable object replaces it.
			{
				Config: testAccConfigMapV1Config_immutable(name, true, "fourth"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.two", "fourth"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// Turning immutable on is an ordinary update, because replacement is decided by the
// *prior* value. Only afterwards does the object become fixed.
func TestAccConfigMapV1_enableImmutable(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_immutable(name, false, "second"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
			{
				Config: testAccConfigMapV1Config_immutable(name, true, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
					func(*terraform.State) error {
						if conf.Immutable == nil || !*conf.Immutable {
							return fmt.Errorf("API object is not immutable")
						}
						return nil
					},
				),
			},
		},
	})
}

// Metadata is the one thing that stays mutable on an immutable ConfigMap.
func TestAccConfigMapV1_immutableMetadataUpdatesInPlace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_immutable(name, true, "second"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
			{
				Config: testAccConfigMapV1Config_immutableChangedLabel(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.TestLabelOne", "changed"),
			},
		},
	})
}

// A binary_data change on an immutable ConfigMap replaces it, like a data change.
func TestAccConfigMapV1_immutableBinaryDataRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutableBinaryData(name, "first")
	configUpdated := testAccConfigMapV1Config_immutableBinaryData(name, "second")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Removing immutable from the config after it was true plans false through the default,
// which replaces the object, as SDKv2's CustomizeDiff did for an unset Optional bool.
func TestAccConfigMapV1_immutableRemovedRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	configWithoutImmutable := testAccConfigMapV1Config_immutableOmitted(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
			},
			{
				Config: configWithoutImmutable,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
			},
		},
	})
}

// An immutable value that is unknown at plan time on an immutable ConfigMap counts as a change
// and replaces the object, as in SDKv2. Planning it in place would abort the apply with
// "Provider produced inconsistent final plan" once the value resolves to false.
func TestAccConfigMapV1_unknownImmutableRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	configApplyTime := testAccConfigMapV1Config_immutableApplyTime(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(configMapResourceName, "immutable", "true"),
			},
			{
				Config: configApplyTime,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(configMapResourceName, tfjsonpath.New("immutable")),
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
			},
		},
	})
}

// A dynamic metadata block whose for_each is unknown at plan time leaves the whole block
// unknown. SDKv2 planned an in-place update for it; ModifyPlan must not fail decoding it.
// immutable = true keeps ModifyPlan past its early return, and a metadata-only change on
// an immutable ConfigMap stays in place.
func TestAccConfigMapV1_unknownMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_dynamicMetadata(name, "first")
	configUpdated := testAccConfigMapV1Config_dynamicMetadata(name, "second")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.revision", "first"),
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(configMapResourceName, tfjsonpath.New("metadata")),
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.revision", "second"),
			},
		},
	})
}

// SDKv2 declared metadata Required with MaxItems 1. Omitting the block must fail at plan,
// not reach Create, which indexes the first element.
func TestAccConfigMapV1_missingMetadata(t *testing.T) {
	config := testAccConfigMapV1Config_missingMetadata()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`Invalid Block`),
			},
		},
	})
}

func TestAccConfigMapV1_multipleMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_multipleMetadata(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`must contain at most 1 elements`),
			},
		},
	})
}

// Removing data from an immutable ConfigMap replaces it, as SDKv2's CustomizeDiff did.
func TestAccConfigMapV1_immutableDataRemovedRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutable(name, true, "second")
	configWithoutData := testAccConfigMapV1Config_immutableNoData(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				Config: configWithoutData,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.Null()),
				},
			},
		},
	})
}

// Removing binary_data from an immutable ConfigMap replaces it, like data.
func TestAccConfigMapV1_immutableBinaryDataRemovedRequiresReplace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutableBinaryData(name, "first")
	configWithoutBinaryData := testAccConfigMapV1Config_immutableNoBinaryData(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				Config: configWithoutBinaryData,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
			},
		},
	})
}

// immutable switched on outside Terraform: Read records true, the config still says false,
// and an immutable object cannot be switched back, so the plan replaces it (as SDKv2 did).
func TestAccConfigMapV1_immutableEnabledOutsideTerraform(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutable(name, false, "second")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() { testAccConfigMapV1SetImmutableOutOfBand(t, name) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
					func(*terraform.State) error {
						if conf.Immutable != nil && *conf.Immutable {
							return fmt.Errorf("recreated API object is still immutable")
						}
						return nil
					},
				),
			},
		},
	})
}

// Enabling immutable together with a data change is decided by the prior value (false), so it
// is one in-place update that writes both.
func TestAccConfigMapV1_enableImmutableWithDataChange(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_immutable(name, false, "second")
	configUpdated := testAccConfigMapV1Config_immutable(name, true, "third")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1Data(&conf, map[string]string{"one": "first", "two": "third"}),
					func(*terraform.State) error {
						if conf.Immutable == nil || !*conf.Immutable {
							return fmt.Errorf("API object is not immutable")
						}
						return nil
					},
				),
			},
		},
	})
}

// On an immutable ConfigMap, switching data and binary_data between omitted and {} is not a
// content change: each switch is a state-only in-place update, never a replacement.
func TestAccConfigMapV1_immutableOmittedVersusEmptyMaps(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	configOmitted := testAccConfigMapV1Config_immutableMapsOmitted(name)
	configEmpty := testAccConfigMapV1Config_immutableMapsEmpty(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())
	resourceVersionPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
	expectUpdate := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
		},
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configOmitted,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, resourceVersionPath),
				},
			},
			{
				Config:           configEmpty,
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, resourceVersionPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{})),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
			{
				Config:           configOmitted,
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					sameResourceVersion.AddStateValue(configMapResourceName, resourceVersionPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), knownvalue.Null()),
				},
			},
		},
	})
}

// Created with all four maps set to {}: each is stored as a known empty map, and the next
// plan is empty.
func TestAccConfigMapV1_emptyMapsCreate(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_emptyMaps(name, false)
	emptyMap := knownvalue.MapExact(map[string]knownvalue.Check{})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels"), emptyMap),
					statecheck.ExpectKnownValue(configMapResourceName,
						tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations"), emptyMap),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), emptyMap),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("binary_data"), emptyMap),
				},
			},
		},
	})
}

// Moving a ConfigMap to another namespace replaces it: namespace is part of its identity.
func TestAccConfigMapV1_namespaceChangeRequiresReplace(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_namespaceDefault(name)
	configOtherNamespace := testAccConfigMapV1Config_namespace(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "default"),
			},
			{
				Config: configOtherNamespace,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "id", "kube-public/"+name),
				),
			},
		},
	})
}

// Plan-time validators ported from SDKv2: name, generate_name, label keys and annotation keys.
func TestAccConfigMapV1_invalidName(t *testing.T) {
	config := testAccConfigMapV1Config_invalidName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`RFC\s+1123\s+subdomain`),
			},
		},
	})
}

func TestAccConfigMapV1_invalidGenerateName(t *testing.T) {
	config := testAccConfigMapV1Config_invalidGenerateName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`RFC\s+1123\s+label`),
			},
		},
	})
}

func TestAccConfigMapV1_invalidLabelKey(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_invalidLabelKey(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`name\s+part\s+must\s+consist`),
			},
		},
	})
}

func TestAccConfigMapV1_invalidAnnotationKey(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_invalidAnnotationKey(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`name\s+part\s+must\s+consist`),
			},
		},
	})
}

// testAccConfigMapV1SetImmutableOutOfBand makes the ConfigMap immutable through the API.
func testAccConfigMapV1SetImmutableOutOfBand(t *testing.T, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := []byte(`[{"op":"add","path":"/immutable","value":true}]`)
	if _, err := conn.CoreV1().ConfigMaps("default").Patch(context.Background(), name, k8stypes.JSONPatchType, patch, metav1.PatchOptions{}); err != nil {
		t.Fatalf("make ConfigMap %q immutable: %v", name, err)
	}
}

func TestAccConfigMapV1_namespace(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_namespace(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "kube-public"),
					resource.TestCheckResourceAttr(configMapResourceName, "id", "kube-public/"+name),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccConfigMapV1_identity(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(configMapResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact("default"),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ConfigMap"),
					}),
				},
			},
			{
				ResourceName:    configMapResourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestAccConfigMapV1_importInvalidID(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{Config: testAccConfigMapV1Config_basic(name)},
			{
				ResourceName:  configMapResourceName,
				ImportState:   true,
				ImportStateId: "no-separator",
				ExpectError:   regexp.MustCompile(`Unexpected ID format`),
			},
			{
				ResourceName:  configMapResourceName,
				ImportState:   true,
				ImportStateId: "default/",
				ExpectError:   regexp.MustCompile(`Unexpected ID format`),
			},
		},
	})
}

// A ConfigMap that is already gone when Terraform refreshes is removed from state and
// recreated, not an error.
func TestAccConfigMapV1_disappears(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_basic(name),
				Check:  testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
			},
			{
				PreConfig: func() {
					conn, err := mainClientset()
					if err != nil {
						t.Fatal(err)
					}
					if err := conn.CoreV1().ConfigMaps("default").Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccConfigMapV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
			},
		},
	})
}

// Drift: data changed outside Terraform is detected on refresh and reverted by apply.
func TestAccConfigMapV1_drift(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1Config_basic(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
			},
			{
				PreConfig: func() {
					conn, err := mainClientset()
					if err != nil {
						t.Fatal(err)
					}
					cm, err := conn.CoreV1().ConfigMaps("default").Get(context.Background(), name, metav1.GetOptions{})
					if err != nil {
						t.Fatal(err)
					}
					cm.Data["one"] = "tampered"
					if _, err := conn.CoreV1().ConfigMaps("default").Update(context.Background(), cm, metav1.UpdateOptions{}); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccConfigMapV1Config_basic(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1Data(&conf, map[string]string{"one": "first", "two": "second"}),
				),
			},
		},
	})
}

// TestAccConfigMapV1_completeName sets every attribute with name, then updates every mutable
// one in place. The annotation key contains "/", so the update exercises JSON Pointer
// escaping in the per-key patch.
func TestAccConfigMapV1_completeName(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeName(name)
	configUpdated := testAccConfigMapV1Config_completeNameUpdated(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "id", "default/"+name),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.environment", "test"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.example.com/note", "complete"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "Y29tcGxldGU="),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.environment", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.example.com/note", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "dXBkYXRlZA=="),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccConfigMapV1_completeGenerateName sets every attribute with generate_name, then
// updates every mutable one. The server-assigned name must stay known in the update plan.
func TestAccConfigMapV1_completeGenerateName(t *testing.T) {
	prefix := fmt.Sprintf("tf-acc-test-%s-", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_completeGenerateName(prefix)
	configUpdated := testAccConfigMapV1Config_completeGenerateNameUpdated(prefix)
	namePattern := regexp.MustCompile("^" + prefix)
	nameMatchesPrefix := knownvalue.StringRegexp(namePattern)
	idMatchesPrefix := knownvalue.StringRegexp(regexp.MustCompile("^default/" + prefix))
	namePath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("name")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(configMapResourceName, "metadata.0.name", namePattern),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.generate_name", prefix),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.namespace", "default"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.environment", "test"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.example.com/note", "complete"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "first"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "Y29tcGxldGU="),
					resource.TestCheckResourceAttr(configMapResourceName, "immutable", "false"),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("id"), idMatchesPrefix),
						plancheck.ExpectKnownValue(configMapResourceName, namePath, nameMatchesPrefix),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.environment", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.example.com/note", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "data.one", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.raw", "dXBkYXRlZA=="),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccConfigMapV1_ignoreMetadata verifies the provider-level ignore_annotations and
// ignore_labels, which need the muxed server so the provider block is honoured:
//   - an annotation and a label added outside Terraform, whose keys match the patterns, do
//     not show as drift, and survive the next update on the live object; and
//   - an annotation and a label configured in Terraform stay managed even though their keys
//     match the same patterns.
func TestAccConfigMapV1_ignoreMetadata(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_ignoreMetadata(name)
	configUpdated := testAccConfigMapV1Config_ignoreMetadataUpdated(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccConfigMapMuxProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
			},
			{
				PreConfig: func() { testAccConfigMapV1InjectExternalMetadata(t, name) },
				Config:    config,
				PlanOnly:  true,
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.annotations.external.io/managed", "updated"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.%", "1"),
					resource.TestCheckResourceAttr(configMapResourceName, "metadata.0.labels.external.io/managed", "updated"),
					testAccCheckConfigMapV1ExternalMetadataKept(name),
				),
			},
		},
	})
}

// testAccConfigMapV1InjectExternalMetadata adds an annotation and a label outside Terraform,
// with keys that match the ignore patterns in the config.
func testAccConfigMapV1InjectExternalMetadata(t *testing.T, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obj, err := conn.CoreV1().ConfigMaps("default").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get ConfigMap %q: %v", name, err)
	}
	obj.Annotations["external.io/injected"] = "outside-terraform"
	obj.Labels["external.io/injected"] = "outside-terraform"
	if _, err := conn.CoreV1().ConfigMaps("default").Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update ConfigMap %q: %v", name, err)
	}
}

// testAccCheckConfigMapV1ExternalMetadataKept reads the live object: the ignored keys are in
// neither plan nor state, so only the API server can say whether they survived.
func testAccCheckConfigMapV1ExternalMetadataKept(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		conn, err := mainClientset()
		if err != nil {
			return err
		}
		obj, err := conn.CoreV1().ConfigMaps("default").Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if obj.Annotations["external.io/injected"] != "outside-terraform" {
			return fmt.Errorf("ignored annotation lost: %v", obj.Annotations)
		}
		if obj.Labels["external.io/injected"] != "outside-terraform" {
			return fmt.Errorf("ignored label lost: %v", obj.Labels)
		}
		return nil
	}
}

// TestAccConfigMapV1_importBlock adopts a ConfigMap created outside Terraform with an import
// block. ImportStateVerify drops empty and zero-length values before comparing, so it cannot
// see null versus {}; the first plan after the import is the check that can.
func TestAccConfigMapV1_importBlock(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_importBlock(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccCreateConfigMapV1OutOfBand(t, name, false) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccConfigMapV1_importBlockImmutable is TestAccConfigMapV1_importBlock for an immutable
// ConfigMap, where any planned data change would be a replacement.
func TestAccConfigMapV1_importBlockImmutable(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_importBlockImmutable(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []resource.TestStep{
			{
				PreConfig: func() { testAccCreateConfigMapV1OutOfBand(t, name, true) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// testAccCreateConfigMapV1OutOfBand creates, through the client, the object that the import
// block configs describe. immutable is left unset unless requested, as kubectl would.
func testAccCreateConfigMapV1OutOfBand(t *testing.T, name string, immutable bool) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	obj := &k8sv1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   "default",
			Labels:      map[string]string{"environment": "test"},
			Annotations: map[string]string{"example.com/note": "imported"},
		},
		Data:       map[string]string{"one": "first"},
		BinaryData: map[string][]byte{"raw": []byte("imported")},
	}
	if immutable {
		obj.Immutable = &immutable
	}
	if _, err := conn.CoreV1().ConfigMaps("default").Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create ConfigMap %q: %v", name, err)
	}
}

// TestAccConfigMapV1_identityImportDefaultNamespace imports by an identity without a
// namespace. The namespace defaults to "default", and the next plan is empty.
func TestAccConfigMapV1_identityImportDefaultNamespace(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_noData(name)
	importConfig := testAccConfigMapV1Config_identityImportDefaultNamespace(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			// Exact configuration, so the harness cannot reuse the stored namespace.
			{
				ResourceName:           configMapResourceName,
				ImportState:            true,
				ImportStateKind:        resource.ImportBlockWithResourceIdentity,
				ImportStateConfigExact: true,
				Config:                 importConfig,
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(configMapResourceName, map[string]knownvalue.Check{
						"namespace":   knownvalue.StringExact("default"),
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("v1"),
						"kind":        knownvalue.StringExact("ConfigMap"),
					}),
				},
				Check: resource.TestCheckResourceAttr(configMapResourceName, "id", "default/"+name),
			},
		},
	})
}

// TestAccConfigMapV1_importInvalidIdentity checks that identity import rejects an identity
// for another kind or API version, and an empty name.
func TestAccConfigMapV1_importInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kind       string
		apiVersion string
		emptyName  bool
		wantError  string
	}{
		{name: "wrongKind", kind: "Secret", apiVersion: "v1", wantError: "invalid identity import"},
		{name: "wrongAPIVersion", kind: "ConfigMap", apiVersion: "apps/v1", wantError: "invalid identity import"},
		{name: "emptyName", kind: "ConfigMap", apiVersion: "v1", emptyName: true, wantError: `Identity attribute "name" must not be empty`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
			importName := name
			if tc.emptyName {
				importName = ""
			}
			config := testAccConfigMapV1Config_noData(name)
			importConfig := testAccConfigMapV1Config_identityImport(name, importName, tc.kind, tc.apiVersion)

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_12_0),
				},
				Steps: []resource.TestStep{
					{
						Config: config,
					},
					{
						ResourceName:           configMapResourceName,
						ImportState:            true,
						ImportStateKind:        resource.ImportBlockWithResourceIdentity,
						ImportStateConfigExact: true,
						Config:                 importConfig,
						ExpectError:            regexp.MustCompile(tc.wantError),
					},
				},
			})
		})
	}
}

// TestAccConfigMapV1_nullDataValue: a null entry in data is dropped from the ConfigMap, as
// SDKv2 did, so `key = var.optional` with an unset variable keeps working. Terraform state
// keeps `missing = null` to match the config, while the API object never has the key.
// Setting and then unsetting it adds and removes the key in place.
func TestAccConfigMapV1_nullDataValue(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_nullDataValue(name)
	configWithValue := testAccConfigMapV1Config_nullDataValueSet(name)
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
					statecheck.ExpectKnownValue(configMapResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"one":     knownvalue.StringExact("first"),
						"missing": knownvalue.Null(),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1APIData(&conf, map[string]string{"one": "first"}),
				),
			},
			{
				Config: configWithValue,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1APIData(&conf, map[string]string{"one": "first", "missing": "now-set"}),
				),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1APIData(&conf, map[string]string{"one": "first"}),
				),
			},
		},
	})
}

// TestAccConfigMapV1_nullBinaryDataValue is TestAccConfigMapV1_nullDataValue for binary_data:
// the null entry is left out of the ConfigMap.
func TestAccConfigMapV1_nullBinaryDataValue(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_nullBinaryDataValue(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					func(*terraform.State) error {
						if _, ok := conf.BinaryData["missing"]; ok || len(conf.BinaryData) != 1 {
							return fmt.Errorf("API object binaryData has %d keys, want only \"one\"", len(conf.BinaryData))
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccConfigMapV1_nullLabelValue: labels and annotations still reject null entries at plan
// time (a deliberate tightening shared by every migrated resource); only data and
// binary_data drop them.
func TestAccConfigMapV1_nullLabelValue(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_nullLabelValue(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`value must be a string`),
			},
		},
	})
}

// TestAccConfigMapV1_unknownNullDataValue: a data entry that is unknown during plan and null at
// apply. No plan-time check can see it, so it must be dropped at apply rather than failing
// part-way through. Replacing the source keeps the ConfigMap in place.
func TestAccConfigMapV1_unknownNullDataValue(t *testing.T) {
	var conf k8sv1.ConfigMap
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_unknownNullDataValue(name, "first")
	configUpdated := testAccConfigMapV1Config_unknownNullDataValue(name, "second")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1APIData(&conf, map[string]string{"one": "first"}),
				),
			},
			{
				Config: configUpdated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(configMapResourceName, configMapUIDPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckKubernetesConfigMapV1Exists(configMapResourceName, &conf),
					testAccCheckConfigMapV1APIData(&conf, map[string]string{"one": "first"}),
				),
			},
		},
	})
}

// testAccCheckConfigMapV1APIData asserts the data of the API object fetched by
// testAccCheckKubernetesConfigMapV1Exists.
func testAccCheckConfigMapV1APIData(conf *k8sv1.ConfigMap, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if !reflect.DeepEqual(conf.Data, want) {
			return fmt.Errorf("API object data = %v, want %v", conf.Data, want)
		}
		return nil
	}
}

// TestAccConfigMapV1_emptyStringValues: an empty string is a value, not a null entry, so it is
// kept in data and binary_data and round-trips.
func TestAccConfigMapV1_emptyStringValues(t *testing.T) {
	name := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
	config := testAccConfigMapV1Config_emptyStringValues(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKubernetesConfigMapV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapResourceName, "data.empty", ""),
					resource.TestCheckResourceAttr(configMapResourceName, "binary_data.empty_binary", ""),
				),
			},
			{
				ResourceName:      configMapResourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func testAccConfigMapV1Metadata(name string) string {
	return fmt.Sprintf(`  metadata {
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
`, name)
}

func testAccConfigMapV1Config_emptyData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
%s
  data = {}
}
`, testAccConfigMapV1Metadata(name))
}

func testAccConfigMapV1Config_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
%s
  data = {
    one = "first"
    two = "second"
  }
}
`, testAccConfigMapV1Metadata(name))
}

func testAccConfigMapV1Config_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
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

func testAccConfigMapV1Config_noData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }
}
`, name)
}

func testAccConfigMapV1Config_generatedName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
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

func testAccConfigMapV1Config_binaryData(prefix, dir string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  binary_data = {
    one = filebase64("%s/binary.data")
  }

  data = {
    two = "second"
  }
}
`, prefix, dir)
}

func testAccConfigMapV1Config_binaryData2(prefix, dir string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    generate_name = "%s"
  }

  binary_data = {
    one = filebase64("%s/binary.data")
    two = filebase64("%s/binary2.data")
    raw = base64encode("Raw data should come back as is in the pod")
  }

  data = {
    three = "third"
  }
}
`, prefix, dir, dir)
}

func testAccConfigMapV1Config_invalidBinaryData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  binary_data = {
    bad = "not base64!"
  }
}
`, name)
}

func testAccConfigMapV1Config_nameAndGenerateName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name          = "%s"
    generate_name = "%s-"
  }
}
`, name, name)
}

// testAccConfigMapV1Config_generateNameOnly is testAccConfigMapV1Config_nameAndGenerateName
// without name.
func testAccConfigMapV1Config_generateNameOnly(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    generate_name = "%s"
  }
}
`, prefix)
}

func testAccConfigMapV1Config_immutable(name string, immutable bool, data string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
%s
  immutable = %t

  data = {
    one = "first"
    two = "%s"
  }
}
`, testAccConfigMapV1Metadata(name), immutable, data)
}

func testAccConfigMapV1Config_immutableChangedLabel(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }

    labels = {
      TestLabelOne   = "changed"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }

    name = "%s"
  }

  immutable = true

  data = {
    one = "first"
    two = "second"
  }
}
`, name)
}

func testAccConfigMapV1Config_namespace(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name      = "%s"
    namespace = "kube-public"
  }

  data = {
    one = "first"
  }
}
`, name)
}

// configMapUIDPath is metadata.0.uid, compared across steps to show an update was in place.
var configMapUIDPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

// testAccConfigMapMuxProviderFactories serves the full muxed provider, so a provider block in
// the test configuration (ignore_annotations, ignore_labels) reaches the SDKv2 meta the
// resource reads its filters from.
var testAccConfigMapMuxProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

// testAccConfigMapV1Config_all sets every attribute except generate_name.
func testAccConfigMapV1Config_all(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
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

    name      = "%s"
    namespace = "default"
  }

  binary_data = {
    raw = base64encode("Raw data")
  }

  data = {
    one = "first"
    two = "second"
  }

  immutable = false
}
`, name)
}

func testAccConfigMapV1Config_completeName(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "complete"
    }

    labels = {
      environment = "test"
    }

    name      = "%s"
    namespace = "default"
  }

  binary_data = {
    raw = base64encode("complete")
  }

  data = {
    one = "first"
  }

  immutable = false
}
`, name)
}

func testAccConfigMapV1Config_completeNameUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "updated"
    }

    labels = {
      environment = "updated"
    }

    name      = "%s"
    namespace = "default"
  }

  binary_data = {
    raw = base64encode("updated")
  }

  data = {
    one = "updated"
  }

  immutable = false
}
`, name)
}

func testAccConfigMapV1Config_completeGenerateName(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "complete"
    }

    labels = {
      environment = "test"
    }

    generate_name = "%s"
    namespace     = "default"
  }

  binary_data = {
    raw = base64encode("complete")
  }

  data = {
    one = "first"
  }

  immutable = false
}
`, prefix)
}

func testAccConfigMapV1Config_completeGenerateNameUpdated(prefix string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "updated"
    }

    labels = {
      environment = "updated"
    }

    generate_name = "%s"
    namespace     = "default"
  }

  binary_data = {
    raw = base64encode("updated")
  }

  data = {
    one = "updated"
  }

  immutable = false
}
`, prefix)
}

// testAccConfigMapV1Config_ignoreMetadata configures an annotation and a label whose keys
// match the provider's ignore patterns, which testAccConfigMapV1InjectExternalMetadata
// then complements with keys added outside Terraform.
func testAccConfigMapV1Config_ignoreMetadata(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "external.io/managed" = "true"
    }

    labels = {
      "external.io/managed" = "true"
    }

    name = "%s"
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_ignoreMetadataUpdated(name string) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "external.io/managed" = "updated"
    }

    labels = {
      "external.io/managed" = "updated"
    }

    name = "%s"
  }

  data = {
    one = "updated"
  }
}
`, name)
}

// testAccConfigMapV1Config_importBlock matches the object testAccCreateConfigMapV1OutOfBand
// creates, with immutable omitted.
func testAccConfigMapV1Config_importBlock(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_config_map_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "imported"
    }

    labels = {
      environment = "test"
    }

    name = "%[1]s"
  }

  binary_data = {
    raw = base64encode("imported")
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_importBlockImmutable(name string) string {
	return fmt.Sprintf(`import {
  to = kubernetes_config_map_v1.test
  id = "default/%[1]s"
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "example.com/note" = "imported"
    }

    labels = {
      environment = "test"
    }

    name = "%[1]s"
  }

  binary_data = {
    raw = base64encode("imported")
  }

  data = {
    one = "first"
  }

  immutable = true
}
`, name)
}

func testAccConfigMapV1Config_identityImportDefaultNamespace(name string) string {
	return testAccConfigMapV1Config_noData(name) + fmt.Sprintf(`
import {
  to = kubernetes_config_map_v1.test
  identity = {
    name        = %q
    kind        = "ConfigMap"
    api_version = "v1"
  }
}
`, name)
}

func testAccConfigMapV1Config_identityImport(name, importName, kind, apiVersion string) string {
	return testAccConfigMapV1Config_noData(name) + fmt.Sprintf(`
import {
  to = kubernetes_config_map_v1.test
  identity = {
    namespace   = "default"
    name        = %q
    kind        = %q
    api_version = %q
  }
}
`, importName, kind, apiVersion)
}

func testAccConfigMapV1Config_nullDataValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one     = "first"
    missing = null
  }
}
`, name)
}

func testAccConfigMapV1Config_nullBinaryDataValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  binary_data = {
    one     = base64encode("first")
    missing = null
  }
}
`, name)
}

// testAccConfigMapV1Config_nullDataValueSet is testAccConfigMapV1Config_nullDataValue with the
// null entry given a value.
func testAccConfigMapV1Config_nullDataValueSet(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one     = "first"
    missing = "now-set"
  }
}
`, name)
}

// testAccConfigMapV1Config_nullDataValueImmutable is testAccConfigMapV1Config_nullDataValue on an
// immutable ConfigMap.
func testAccConfigMapV1Config_nullDataValueImmutable(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  immutable = true

  data = {
    one     = "first"
    missing = null
  }
}
`, name)
}

func testAccConfigMapV1Config_nullLabelValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    labels = {
      team    = "a"
      missing = null
    }

    name = "%s"
  }

  data = {
    one = "first"
  }
}
`, name)
}

// testAccConfigMapV1Config_unknownNullDataValue makes data.missing unknown during plan (the
// terraform_data is replaced whenever revision changes) and null once it is applied.
func testAccConfigMapV1Config_unknownNullDataValue(name, revision string) string {
	return fmt.Sprintf(`resource "terraform_data" "source" {
  triggers_replace = "%s"
}

resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one     = "first"
    missing = terraform_data.source.id == "never" ? "unreachable" : null
  }
}
`, revision, name)
}

func testAccConfigMapV1Config_emptyStringValues(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  binary_data = {
    empty_binary = ""
  }

  data = {
    empty = ""
  }
}
`, name)
}

// testAccConfigMapV1Config_immutableOmitted is testAccConfigMapV1Config_immutable(name, _, "second")
// with immutable left out of the configuration.
func testAccConfigMapV1Config_immutableOmitted(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
%s
  data = {
    one = "first"
    two = "second"
  }
}
`, testAccConfigMapV1Metadata(name))
}

// testAccConfigMapV1Config_dynamicMetadata derives the metadata block's for_each from
// terraform_data, so changing revision leaves the whole block unknown until apply.
func testAccConfigMapV1Config_dynamicMetadata(name, revision string) string {
	return fmt.Sprintf(`resource "terraform_data" "revision" {
  input = "%s"
}

resource "kubernetes_config_map_v1" "test" {
  dynamic "metadata" {
    for_each = terraform_data.revision.output != "" ? ["metadata"] : []

    content {
      labels = {
        revision = terraform_data.revision.output
      }

      name = "%s"
    }
  }

  immutable = true

  data = {
    one = "first"
  }
}
`, revision, name)
}

// testAccConfigMapV1Config_immutableApplyTime is testAccConfigMapV1Config_immutable(name, _, "second")
// with immutable unknown until apply (the terraform_data is new), resolving to false.
func testAccConfigMapV1Config_immutableApplyTime(name string) string {
	return fmt.Sprintf(`resource "terraform_data" "source" {}

resource "kubernetes_config_map_v1" "test" {
%s
  immutable = terraform_data.source.id == "never"

  data = {
    one = "first"
    two = "second"
  }
}
`, testAccConfigMapV1Metadata(name))
}

// testAccConfigMapV1Config_immutableNoData is testAccConfigMapV1Config_immutable with data
// removed.
func testAccConfigMapV1Config_immutableNoData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
%s
  immutable = true
}
`, testAccConfigMapV1Metadata(name))
}

// testAccConfigMapV1Config_immutableNoBinaryData is testAccConfigMapV1Config_immutableBinaryData
// with binary_data removed.
func testAccConfigMapV1Config_immutableNoBinaryData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  immutable = true
}
`, name)
}

func testAccConfigMapV1Config_immutableMapsOmitted(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  immutable = true
}
`, name)
}

func testAccConfigMapV1Config_immutableMapsEmpty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  immutable   = true
  data        = {}
  binary_data = {}
}
`, name)
}

// testAccConfigMapV1Config_namespaceDefault is testAccConfigMapV1Config_namespace in the
// default namespace.
func testAccConfigMapV1Config_namespaceDefault(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_invalidName() string {
	return `resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "Invalid_Name"
  }
}
`
}

func testAccConfigMapV1Config_invalidGenerateName() string {
	return `resource "kubernetes_config_map_v1" "test" {
  metadata {
    generate_name = "Invalid_Prefix-"
  }
}
`
}

func testAccConfigMapV1Config_invalidLabelKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    labels = {
      "bad key!" = "value"
    }

    name = "%s"
  }
}
`, name)
}

func testAccConfigMapV1Config_invalidAnnotationKey(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    annotations = {
      "bad key!" = "value"
    }

    name = "%s"
  }
}
`, name)
}

func testAccConfigMapV1Config_missingMetadata() string {
	return `resource "kubernetes_config_map_v1" "test" {
  data = {
    one = "first"
  }
}
`
}

func testAccConfigMapV1Config_multipleMetadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%[1]s-a"
  }

  metadata {
    name = "%[1]s-b"
  }

  data = {
    one = "first"
  }
}
`, name)
}

func testAccConfigMapV1Config_immutableBinaryData(name, value string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name = "%s"
  }

  binary_data = {
    raw = base64encode("%s")
  }

  immutable = true
}
`, name, value)
}
