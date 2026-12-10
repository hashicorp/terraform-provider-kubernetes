// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/apiregistrationv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	aggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
)

// Unit tests: none of these need a cluster.

// TestAPIServiceV1MuxSchema builds the production mux and checks that it serves both type
// names (a duplicate registration fails here) and that kubernetes_api_service_v1 has the
// same state type as kubernetes_api_service. The alias is still built by the SDKv2
// constructor that kubernetes_api_service_v1 used until this migration, so an equal type
// proves the state shape is unchanged.
func TestAPIServiceV1MuxSchema(t *testing.T) {
	ctx := context.Background()
	server, err := mux.MuxServer(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("GetProviderSchema: %s: %s", d.Summary, d.Detail)
		}
	}

	v1, ok := resp.ResourceSchemas["kubernetes_api_service_v1"]
	if !ok {
		t.Fatal("kubernetes_api_service_v1 is not served")
	}
	alias, ok := resp.ResourceSchemas["kubernetes_api_service"]
	if !ok {
		t.Fatal("the deprecated kubernetes_api_service alias is not served")
	}
	if v1.Version != alias.Version {
		t.Fatalf("schema version = %d, SDKv2 = %d", v1.Version, alias.Version)
	}
	if !v1.ValueType().Equal(alias.ValueType()) {
		t.Fatalf("state type differs from SDKv2:\nframework: %s\nSDKv2:     %s", v1.ValueType(), alias.ValueType())
	}

	// Defaults need Computed in the framework; SDKv2 id is Optional+Computed by convention.
	allowedFlagChanges := map[string]bool{
		"id":                            true,
		"spec.ca_bundle":                true,
		"spec.insecure_skip_tls_verify": true,
		"spec.service.port":             true,
	}
	compareSchemaBlocks(t, "", v1.Block, alias.Block, allowedFlagChanges)

	identities, err := server.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	identity, ok := identities.IdentitySchemas["kubernetes_api_service_v1"]
	if !ok || identity.Version != common.IdentitySchemaVersion {
		t.Fatalf("identity schema = %#v, want version %d", identity, common.IdentitySchemaVersion)
	}
}

func compareSchemaBlocks(t *testing.T, prefix string, got, want *tfprotov6.SchemaBlock, allowed map[string]bool) {
	t.Helper()
	wantAttrs := map[string]*tfprotov6.SchemaAttribute{}
	for _, a := range want.Attributes {
		wantAttrs[a.Name] = a
	}
	for _, a := range got.Attributes {
		key := prefix + a.Name
		w, ok := wantAttrs[a.Name]
		if !ok {
			t.Errorf("%s: attribute not in SDKv2 schema", key)
			continue
		}
		delete(wantAttrs, a.Name)
		if a.Sensitive != w.Sensitive {
			t.Errorf("%s: Sensitive = %t, SDKv2 = %t", key, a.Sensitive, w.Sensitive)
		}
		if allowed[key] {
			continue
		}
		if a.Required != w.Required || a.Optional != w.Optional || a.Computed != w.Computed {
			t.Errorf("%s: Required/Optional/Computed = %t/%t/%t, SDKv2 = %t/%t/%t",
				key, a.Required, a.Optional, a.Computed, w.Required, w.Optional, w.Computed)
		}
	}
	for name := range wantAttrs {
		t.Errorf("%s%s: SDKv2 attribute missing", prefix, name)
	}

	wantBlocks := map[string]*tfprotov6.SchemaNestedBlock{}
	for _, b := range want.BlockTypes {
		wantBlocks[b.TypeName] = b
	}
	for _, b := range got.BlockTypes {
		key := prefix + b.TypeName
		w, ok := wantBlocks[b.TypeName]
		if !ok {
			t.Errorf("%s: block not in SDKv2 schema", key)
			continue
		}
		delete(wantBlocks, b.TypeName)
		if b.Nesting != w.Nesting {
			t.Errorf("%s: nesting = %v, SDKv2 = %v", key, b.Nesting, w.Nesting)
		}
		compareSchemaBlocks(t, key+".", b.Block, w.Block, allowed)
	}
	for name := range wantBlocks {
		t.Errorf("%s%s: SDKv2 block missing", prefix, name)
	}
}

// apiServiceFakeClientsets serves an aggregator client pointed at an httptest server, with
// no ignore_annotations or ignore_labels configured.
type apiServiceFakeClientsets struct {
	kubernetes.KubeClientsets
	client *aggregator.Clientset
}

func (c apiServiceFakeClientsets) AggregatorClientset() (*aggregator.Clientset, error) {
	return c.client, nil
}

func (apiServiceFakeClientsets) GetIgnoreAnnotations() []string { return nil }
func (apiServiceFakeClientsets) GetIgnoreLabels() []string      { return nil }

func newAPIServiceForServer(t *testing.T, server *httptest.Server) (*apiregistrationv1.APIServiceV1, frameworkresource.SchemaResponse) {
	t.Helper()
	conn, err := aggregator.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	r := &apiregistrationv1.APIServiceV1{SDKv2Meta: func() any { return apiServiceFakeClientsets{client: conn} }}
	var schemaResp frameworkresource.SchemaResponse
	r.Schema(context.Background(), frameworkresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatal(schemaResp.Diagnostics)
	}
	return r, schemaResp
}

const apiServiceTestName = "v1.example.com"

// apiServiceStateJSON is state as SDKv2 leaves it: generate_name is "", maps are null and
// ca_bundle is "".
const apiServiceStateJSON = `{
	"id":"v1.example.com",
	"metadata":[{"annotations":null,"labels":null,"generate_name":"",
	"name":"v1.example.com","generation":0,"resource_version":"10","uid":"uid-1"}],
	"spec":[{"ca_bundle":"","group":"example.com","group_priority_minimum":1,"insecure_skip_tls_verify":true,
	"service":[{"name":"metrics-server","namespace":"kube-system","port":443}],"version":"v1","version_priority":1}]
}`

func stateFromJSON(t *testing.T, schemaResp frameworkresource.SchemaResponse, raw string) tfsdk.State {
	t.Helper()
	value, err := (&tfprotov6.RawState{JSON: []byte(raw)}).Unmarshal(schemaResp.Schema.Type().TerraformType(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	return tfsdk.State{Schema: schemaResp.Schema, Raw: value}
}

func nullIdentity(ctx context.Context) tfsdk.ResourceIdentity {
	s := common.IdentitySchema()
	return tfsdk.ResourceIdentity{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
}

func apiServiceIdentityValue(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		Name:       types.StringValue(name),
		Kind:       types.StringValue("APIService"),
		APIVersion: types.StringValue("apiregistration.k8s.io/v1"),
	}
}

func writeStatus(t *testing.T, w http.ResponseWriter, status int) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   "Failure", Code: int32(status), Message: http.StatusText(status),
	}); err != nil {
		t.Error(err)
	}
}

func writeAPIService(t *testing.T, w http.ResponseWriter, obj *apiregv1.APIService) {
	t.Helper()
	obj.TypeMeta = metav1.TypeMeta{APIVersion: "apiregistration.k8s.io/v1", Kind: "APIService"}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(obj); err != nil {
		t.Error(err)
	}
}

const apiServicePath = "/apis/apiregistration.k8s.io/v1/apiservices/" + apiServiceTestName

// TestAPIServiceReadMissingAndErrors covers Read when the object is gone. The framework
// rejects RemoveResource without an identity, so Read must build one when the prior
// identity is null (Terraform before 1.12) or all-null (state upgraded from SDKv2, see
// common.UpgradeIdentity), and must keep an identity that is already set. Any other API
// error must leave state and identity untouched.
func TestAPIServiceReadMissingAndErrors(t *testing.T) {
	ctx := context.Background()
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError} {
		for _, stored := range []string{"null", "allNull", "set"} {
			t.Run(fmt.Sprintf("%d/identity=%s", status, stored), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method != http.MethodGet || req.URL.Path != apiServicePath {
						t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
					}
					writeStatus(t, w, status)
				}))
				defer server.Close()
				r, schemaResp := newAPIServiceForServer(t, server)
				state := stateFromJSON(t, schemaResp, apiServiceStateJSON)

				identity := nullIdentity(ctx)
				wantIdentity := apiServiceIdentityValue(apiServiceTestName)
				switch stored {
				case "allNull":
					if diags := identity.Set(ctx, common.ResourceIdentity{
						Name: types.StringNull(), Kind: types.StringNull(), APIVersion: types.StringNull(),
					}); diags.HasError() {
						t.Fatal(diags)
					}
				case "set":
					// A distinct name proves an existing identity is not rebuilt.
					wantIdentity = apiServiceIdentityValue("existing")
					if diags := identity.Set(ctx, wantIdentity); diags.HasError() {
						t.Fatal(diags)
					}
				}

				responseIdentity := identity
				resp := frameworkresource.ReadResponse{State: state, Identity: &responseIdentity}
				r.Read(ctx, frameworkresource.ReadRequest{State: state, Identity: &identity}, &resp)

				if status != http.StatusNotFound {
					if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) || !resp.Identity.Raw.Equal(identity.Raw) {
						t.Fatalf("an API failure must preserve state and identity: %v", resp.Diagnostics)
					}
					return
				}
				if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
					t.Fatalf("a missing API service must be removed from state: %v", resp.Diagnostics)
				}
				var got common.ResourceIdentity
				if diags := resp.Identity.Get(ctx, &got); diags.HasError() {
					t.Fatal(diags)
				}
				if got != wantIdentity {
					t.Fatalf("identity = %#v, want %#v", got, wantIdentity)
				}
			})
		}
	}
}

// TestAPIServiceReadLocalService reads an APIService with no service and no caBundle, as
// import does, and checks the state matches what SDKv2 stored: service is [] (not null,
// which would trigger replacement), ca_bundle is "" and generate_name is null.
func TestAPIServiceReadLocalService(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != apiServicePath {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
		}
		writeAPIService(t, w, &apiregv1.APIService{
			ObjectMeta: metav1.ObjectMeta{Name: apiServiceTestName, UID: "uid-1", ResourceVersion: "11"},
			Spec:       apiregv1.APIServiceSpec{Group: "example.com", GroupPriorityMinimum: 100, Version: "v1", VersionPriority: 100},
		})
	}))
	defer server.Close()
	r, schemaResp := newAPIServiceForServer(t, server)

	// Import leaves only the id set.
	state := tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil)}
	if diags := state.SetAttribute(ctx, path.Root("id"), apiServiceTestName); diags.HasError() {
		t.Fatal(diags)
	}
	identity := nullIdentity(ctx)
	resp := frameworkresource.ReadResponse{State: state, Identity: &identity}
	r.Read(ctx, frameworkresource.ReadRequest{State: state, Identity: &identity}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	var service types.List
	if diags := resp.State.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName("service"), &service); diags.HasError() {
		t.Fatal(diags)
	}
	if service.IsNull() || len(service.Elements()) != 0 {
		t.Fatalf("spec.0.service = %s, want []", service)
	}
	var got apiregistrationv1.APIServiceV1Model
	if diags := resp.State.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	spec := got.Spec[0]
	if got.ID.ValueString() != apiServiceTestName || !spec.CABundle.Equal(types.StringValue("")) ||
		!spec.InsecureSkipTLSVerify.Equal(types.BoolValue(false)) || spec.GroupPriorityMinimum.ValueInt64() != 100 ||
		!got.Metadata[0].GenerateName.IsNull() || !got.Metadata[0].Labels.IsNull() {
		t.Fatalf("unexpected state: %#v", got)
	}
	var gotIdentity common.ResourceIdentity
	if diags := resp.Identity.Get(ctx, &gotIdentity); diags.HasError() {
		t.Fatal(diags)
	}
	if gotIdentity != apiServiceIdentityValue(apiServiceTestName) {
		t.Fatalf("identity = %#v", gotIdentity)
	}
}

// TestAPIServiceUpdatePatch checks Update sends the same JSON patch SDKv2 did: metadata
// changes as per-key operations, and the whole spec replaced only when it changed. With
// nothing to send it reads the object instead of sending an empty patch.
func TestAPIServiceUpdatePatch(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		mutate     func(m *apiregistrationv1.APIServiceV1Model)
		wantMethod string
		wantOps    []string
	}{
		{
			name:       "spec only",
			mutate:     func(m *apiregistrationv1.APIServiceV1Model) { m.Spec[0].Service[0].Port = types.Int64Value(8443) },
			wantMethod: http.MethodPatch,
			wantOps:    []string{"replace /spec"},
		},
		{
			name: "metadata only",
			mutate: func(m *apiregistrationv1.APIServiceV1Model) {
				m.Metadata[0].Labels = types.MapValueMust(types.StringType, map[string]attr.Value{"a": types.StringValue("b")})
			},
			wantMethod: http.MethodPatch,
			wantOps:    []string{"add /metadata/labels"},
		},
		{
			name:       "no API change",
			mutate:     func(m *apiregistrationv1.APIServiceV1Model) { m.Metadata[0].GenerateName = types.StringNull() },
			wantMethod: http.MethodGet,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotOps []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != tc.wantMethod || req.URL.Path != apiServicePath {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				if req.Method == http.MethodPatch {
					body, _ := io.ReadAll(req.Body)
					var ops []struct{ Op, Path string }
					if err := json.Unmarshal(body, &ops); err != nil {
						t.Errorf("patch body %s: %v", body, err)
					}
					for _, op := range ops {
						gotOps = append(gotOps, op.Op+" "+op.Path)
					}
				}
				writeAPIService(t, w, &apiregv1.APIService{
					ObjectMeta: metav1.ObjectMeta{Name: apiServiceTestName, UID: "uid-1", ResourceVersion: "12", Generation: 2},
				})
			}))
			defer server.Close()
			r, schemaResp := newAPIServiceForServer(t, server)
			state := stateFromJSON(t, schemaResp, apiServiceStateJSON)

			var model apiregistrationv1.APIServiceV1Model
			if diags := state.Get(ctx, &model); diags.HasError() {
				t.Fatal(diags)
			}
			tc.mutate(&model)
			plan := tfsdk.Plan{Schema: schemaResp.Schema, Raw: tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil)}
			if diags := plan.Set(ctx, &model); diags.HasError() {
				t.Fatal(diags)
			}

			identity := nullIdentity(ctx)
			resp := frameworkresource.UpdateResponse{State: state, Identity: &identity}
			r.Update(ctx, frameworkresource.UpdateRequest{Plan: plan, State: state}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if strings.Join(gotOps, ",") != strings.Join(tc.wantOps, ",") {
				t.Fatalf("patch operations = %v, want %v", gotOps, tc.wantOps)
			}

			var got apiregistrationv1.APIServiceV1Model
			if diags := resp.State.Get(ctx, &got); diags.HasError() {
				t.Fatal(diags)
			}
			// Configured values come from the plan; server-computed ones from the response.
			if !got.Spec[0].Service[0].Port.Equal(model.Spec[0].Service[0].Port) ||
				got.Metadata[0].ResourceVersion.ValueString() != "12" || got.Metadata[0].Generation.ValueInt64() != 2 {
				t.Fatalf("unexpected state: %#v", got)
			}
		})
	}
}

// Acceptance tests

// TestAccAPIServiceV1_basic follows SDKv2's TestAccKubernetesAPIServiceV1_basic step for
// step with the same assertions, plus an import after each step. Changing the service port
// updates in place (same uid); removing or adding the service block replaces the
// APIService, as SDKv2 ForceNew did.
func TestAccAPIServiceV1_basic(t *testing.T) {
	name, group, version := randomAPIService()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	importStep := resource.TestStep{
		ResourceName:            apiServiceV1Address,
		ImportState:             true,
		ImportStateVerify:       true,
		ImportStateVerifyIgnore: importVerifyIgnore,
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccAPIServiceV1Config_basic(name, group, version),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckAPIServiceV1Exists(name),
					resource.TestCheckResourceAttr(apiServiceV1Address, "id", name),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.uid"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.labels.%", "3"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.name", "metrics-server"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.namespace", "kube-system"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.port", "443"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group", group),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group_priority_minimum", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version", version),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version_priority", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", ""),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.insecure_skip_tls_verify", "true"),
				),
			},
			importStep,
			{
				Config: testAccAPIServiceV1Config_modified(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckAPIServiceV1Exists(name),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.uid"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.annotations.%", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.name", "metrics-server"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.namespace", "kube-system"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.port", "8443"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group", group),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group_priority_minimum", "100"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version", version),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version_priority", "100"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", "data"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.insecure_skip_tls_verify", "false"),
				),
			},
			importStep,
			{
				Config: testAccAPIServiceV1Config_localService(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckAPIServiceV1Exists(name),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.uid"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.#", "0"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group", group),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group_priority_minimum", "100"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version", version),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version_priority", "100"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", ""),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.insecure_skip_tls_verify", "false"),
				),
			},
			importStep,
			{
				Config: testAccAPIServiceV1Config_basic(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckAPIServiceV1Exists(name),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.name", name),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.generation"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.resource_version"),
					resource.TestCheckResourceAttrSet(apiServiceV1Address, "metadata.0.uid"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.#", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.name", "metrics-server"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.namespace", "kube-system"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.port", "443"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group", group),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.group_priority_minimum", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version", version),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.version_priority", "1"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", ""),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.insecure_skip_tls_verify", "true"),
				),
			},
			importStep,
		},
	})
}

// TestAccAPIServiceV1_defaultsRemoval sets each defaulted argument to a non-default value
// and then removes it: the plan must reset it to its default in place, as SDKv2 did.
func TestAccAPIServiceV1_defaultsRemoval(t *testing.T) {
	name, group, version := randomAPIService()
	sameUID := statecheck.CompareValue(compare.ValuesSame())
	// _modified with port, ca_bundle and insecure_skip_tls_verify removed, so each falls
	// back to its default.
	defaultsConfig := testAccAPIServiceV1Config_serviceRef(name, group, version, "metrics-server", "kube-system")
	expectUpdate := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
		},
	}
	checkDefaults := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.port", "443"),
		resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.ca_bundle", ""),
		resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.insecure_skip_tls_verify", "false"),
		resource.TestCheckNoResourceAttr(apiServiceV1Address, "metadata.0.labels.%"),
		resource.TestCheckNoResourceAttr(apiServiceV1Address, "metadata.0.annotations.%"),
	)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				// insecure_skip_tls_verify = true
				Config: testAccAPIServiceV1Config_basic(name, group, version),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
			},
			{
				Config:           defaultsConfig,
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: checkDefaults,
			},
			{
				// port = 8443, ca_bundle = "data"
				Config:           testAccAPIServiceV1Config_modified(name, group, version),
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
			},
			{
				Config:           defaultsConfig,
				ConfigPlanChecks: expectUpdate,
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkDefaults,
					testAccCheckAPIServiceV1Remote(name, func(port int32, caBundle string, insecure bool) error {
						if port != 443 || caBundle != "" || insecure {
							return fmt.Errorf("API object: port=%d caBundle=%q insecureSkipTLSVerify=%t", port, caBundle, insecure)
						}
						return nil
					}),
				),
			},
		},
	})
}

// TestAccAPIServiceV1_serviceChangeInPlace changes the service name and namespace. SDKv2
// ForceNew on the service block applied to its count only, so this updates in place.
func TestAccAPIServiceV1_serviceChangeInPlace(t *testing.T) {
	name, group, version := randomAPIService()
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccAPIServiceV1Config_serviceRef(name, group, version, "metrics-server", "kube-system"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
			},
			{
				Config: testAccAPIServiceV1Config_serviceRef(name, group, version, "other-server", "default"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.name", "other-server"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "spec.0.service.0.namespace", "default"),
				),
			},
		},
	})
}

// TestAccAPIServiceV1_identity verifies the resource identity and import by identity
// (Terraform 1.12 or later).
func TestAccAPIServiceV1_identity(t *testing.T) {
	name, group, version := randomAPIService()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccAPIServiceV1Config_minimal(name, group, version),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(apiServiceV1Address, map[string]knownvalue.Check{
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("apiregistration.k8s.io/v1"),
						"kind":        knownvalue.StringExact("APIService"),
					}),
				},
			},
			{
				ResourceName:    apiServiceV1Address,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

// TestAccAPIServiceV1_importInvalidIdentity checks that identity import rejects an identity
// for another kind or API version, and an empty name.
func TestAccAPIServiceV1_importInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, kind, apiVersion string
		emptyName              bool
		wantError              string
	}{
		{name: "wrongKind", kind: "Service", apiVersion: "apiregistration.k8s.io/v1", wantError: "invalid identity import"},
		{name: "wrongAPIVersion", kind: "APIService", apiVersion: "apiregistration.k8s.io/v1beta1", wantError: "invalid identity import"},
		{name: "emptyName", kind: "APIService", apiVersion: "apiregistration.k8s.io/v1", emptyName: true, wantError: `"name" must not be empty`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, group, version := randomAPIService()
			importName := name
			if tc.emptyName {
				importName = ""
			}

			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckAPIServiceV1Destroy,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_12_0),
				},
				Steps: []resource.TestStep{
					{Config: testAccAPIServiceV1Config_minimal(name, group, version)},
					{
						ResourceName:           apiServiceV1Address,
						ImportState:            true,
						ImportStateKind:        resource.ImportBlockWithResourceIdentity,
						ImportStateConfigExact: true,
						Config:                 testAccAPIServiceV1Config_identityImport(name, group, version, importName, tc.kind, tc.apiVersion),
						ExpectError:            regexp.MustCompile(tc.wantError),
					},
				},
			})
		})
	}
}

// TestAccAPIServiceV1_disappears verifies that if the APIService is deleted outside
// Terraform, the next refresh removes it from state and the plan creates it again.
func TestAccAPIServiceV1_disappears(t *testing.T) {
	name, group, version := randomAPIService()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{Config: testAccAPIServiceV1Config_minimal(name, group, version)},
			{
				PreConfig: func() {
					if err := testAccAPIServiceV1DeleteOutOfBand(name); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccAPIServiceV1Config_minimal(name, group, version),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// TestAccAPIServiceV1_ignoreMetadata verifies the provider-level ignore_annotations and
// ignore_labels: keys matching the patterns that are added outside Terraform do not show as
// drift, and survive a spec update, while configured keys matching them stay managed.
func TestAccAPIServiceV1_ignoreMetadata(t *testing.T) {
	name, group, version := randomAPIService()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: testAccAPIServiceV1Config_ignoreMetadata(name, group, version, 100),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.annotations.external.io/managed", "true"),
					resource.TestCheckResourceAttr(apiServiceV1Address, "metadata.0.labels.external.io/managed", "true"),
				),
			},
			{
				PreConfig: func() { testAccAPIServiceV1InjectExternalMetadata(t, name) },
				Config:    testAccAPIServiceV1Config_ignoreMetadata(name, group, version, 100),
				PlanOnly:  true,
			},
			{
				Config: testAccAPIServiceV1Config_ignoreMetadata(name, group, version, 200),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(apiServiceV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckAPIServiceV1ExternalMetadata(name),
			},
		},
	})
}

// TestAccAPIServiceV1_validation checks that every SDKv2 ValidateFunc, and the block
// cardinality SDKv2 enforced, still fail during planning, before any API call.
func TestAccAPIServiceV1_validation(t *testing.T) {
	name, group, version := randomAPIService()
	spec := func(fields string) string {
		return fmt.Sprintf(`
resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    group   = %q
    version = %q
%s
  }
}
`, name, group, version, fields)
	}
	const priorities = "group_priority_minimum = 1\nversion_priority = 1\n"
	const svc = "service {\n name = \"s\"\n namespace = \"ns\"\n %s\n}\n"

	steps := []resource.TestStep{}
	for _, tc := range []struct{ config, wantError string }{
		{spec("group_priority_minimum = 20001\nversion_priority = 1"), "value must be between 0 and 20000"},
		{spec("group_priority_minimum = -1\nversion_priority = 1"), "value must be between 0 and 20000"},
		{spec("group_priority_minimum = 1\nversion_priority = 1001"), "value must be between 0 and 1000"},
		{spec("group_priority_minimum = 1\nversion_priority = -1"), "value must be between 0 and 1000"},
		{spec(priorities + fmt.Sprintf(svc, "port = 0")), "value must be between 1 and 65535"},
		{spec(priorities + fmt.Sprintf(svc, "port = 65536")), "value must be between 1 and 65535"},
		{spec(priorities + fmt.Sprintf(svc, "") + fmt.Sprintf(svc, "")), "list must contain at most 1 elements"},
		{spec("version_priority = 1"), `"group_priority_minimum" is required`},
		{testAccAPIServiceV1Config_noSpec(name), "must have a configuration value"},
		{testAccAPIServiceV1Config_twoSpecs(name, group, version), "list must contain at least 1 elements and at most 1 elements"},
		{testAccAPIServiceV1Config_noMetadata(group, version), "must have a configuration value"},
		{testAccAPIServiceV1Config_metadata(group, version, `name = "V1.Invalid_Name"`), "subdomain"},
		{testAccAPIServiceV1Config_metadata(group, version, fmt.Sprintf("name = %q\ngenerate_name = \"v1-\"", name)), "cannot be specified when"},
		{testAccAPIServiceV1Config_metadata(group, version, fmt.Sprintf("name = %q\nlabels = { x = null }", name)), "value must be a string"},
		{testAccAPIServiceV1Config_metadata(group, version, fmt.Sprintf("name = %q\nlabels = { x = \"invalid value\" }", name)), "valid label must be an empty string"},
		{testAccAPIServiceV1Config_metadata(group, version, fmt.Sprintf("name = %q\nannotations = { \"invalid/key/extra\" = \"v\" }", name)), "qualified name"},
	} {
		steps = append(steps, resource.TestStep{Config: tc.config, ExpectError: wrappedErrorRegexp(tc.wantError)})
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		Steps:                    steps,
	})
}

// wrappedErrorRegexp matches text that Terraform may have wrapped across lines.
func wrappedErrorRegexp(text string) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(text), " ", `\s+`))
}

func testAccCheckAPIServiceV1Exists(name string) resource.TestCheckFunc {
	return testAccCheckAPIServiceV1Remote(name, func(int32, string, bool) error { return nil })
}

// testAccCheckAPIServiceV1Remote reads the live APIService and passes its service port,
// caBundle and insecureSkipTLSVerify to check.
func testAccCheckAPIServiceV1Remote(name string, check func(port int32, caBundle string, insecure bool) error) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		meta, err := sdkv2providerMeta()
		if err != nil {
			return err
		}
		conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
		if err != nil {
			return err
		}
		obj, err := conn.ApiregistrationV1().APIServices().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		var port int32
		if obj.Spec.Service != nil && obj.Spec.Service.Port != nil {
			port = *obj.Spec.Service.Port
		}
		return check(port, string(obj.Spec.CABundle), obj.Spec.InsecureSkipTLSVerify)
	}
}

const (
	externalMetadataKey   = "external.io/injected"
	externalMetadataValue = "outside-terraform"
)

// testAccAPIServiceV1InjectExternalMetadata adds an annotation and a label outside
// Terraform, with keys that match the ignore patterns in the config.
func testAccAPIServiceV1InjectExternalMetadata(t *testing.T, name string) {
	t.Helper()
	meta, err := sdkv2providerMeta()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obj, err := conn.ApiregistrationV1().APIServices().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get API service %q: %v", name, err)
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	if obj.Labels == nil {
		obj.Labels = map[string]string{}
	}
	obj.Annotations[externalMetadataKey] = externalMetadataValue
	obj.Labels[externalMetadataKey] = externalMetadataValue
	if _, err := conn.ApiregistrationV1().APIServices().Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update API service %q: %v", name, err)
	}
}

func testAccCheckAPIServiceV1ExternalMetadata(name string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		meta, err := sdkv2providerMeta()
		if err != nil {
			return err
		}
		conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
		if err != nil {
			return err
		}
		obj, err := conn.ApiregistrationV1().APIServices().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got := obj.Annotations[externalMetadataKey]; got != externalMetadataValue {
			return fmt.Errorf("annotation %q = %q, want %q", externalMetadataKey, got, externalMetadataValue)
		}
		if got := obj.Labels[externalMetadataKey]; got != externalMetadataValue {
			return fmt.Errorf("label %q = %q, want %q", externalMetadataKey, got, externalMetadataValue)
		}
		return nil
	}
}

func testAccAPIServiceV1Config_identityImport(name, group, version, importName, kind, apiVersion string) string {
	return testAccAPIServiceV1Config_minimal(name, group, version) + fmt.Sprintf(`
import {
  to = kubernetes_api_service_v1.test
  identity = {
    name        = %q
    kind        = %q
    api_version = %q
  }
}
`, importName, kind, apiVersion)
}

func testAccAPIServiceV1Config_ignoreMetadata(name, group, version string, priority int) string {
	return fmt.Sprintf(`provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = %q
    annotations = {
      "external.io/managed" = "true"
    }
    labels = {
      "external.io/managed" = "true"
    }
  }

  spec {
    group                  = %q
    group_priority_minimum = %d

    version          = %q
    version_priority = 100
  }
}
`, name, group, priority, version)
}

func testAccAPIServiceV1Config_metadata(group, version, metadata string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    %s
  }

  spec {
    group                  = %q
    group_priority_minimum = 1
    version                = %q
    version_priority       = 1
  }
}
`, metadata, group, version)
}

func testAccAPIServiceV1Config_noSpec(name string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccAPIServiceV1Config_twoSpecs(name, group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  metadata {
    name = %[1]q
  }

  spec {
    group                  = %[2]q
    group_priority_minimum = 1
    version                = %[3]q
    version_priority       = 1
  }

  spec {
    group                  = %[2]q
    group_priority_minimum = 1
    version                = %[3]q
    version_priority       = 1
  }
}
`, name, group, version)
}

func testAccAPIServiceV1Config_noMetadata(group, version string) string {
	return fmt.Sprintf(`resource "kubernetes_api_service_v1" "test" {
  spec {
    group                  = %q
    group_priority_minimum = 1
    version                = %q
    version_priority       = 1
  }
}
`, group, version)
}
