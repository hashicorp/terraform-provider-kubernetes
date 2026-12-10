// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/apiregistrationv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// Move tests: state moves from the deprecated kubernetes_api_service alias, which stays on
// SDKv2, to this framework resource with a moved block. Distinct from the migration
// tests, which upgrade state in place under the same type name: here MoveState translates
// the SDKv2 state field by field. Cross-type moves need Terraform 1.8 or later.

func testAccAPIServiceMoveSource(config string) string {
	return strings.ReplaceAll(config, `"kubernetes_api_service_v1"`, `"kubernetes_api_service"`)
}

// testAccAPIServiceMoveTarget appends the moved block. Apart from that and the type name the
// two steps' configs are identical, so a non-empty plan can only come from the move.
func testAccAPIServiceMoveTarget(config string) string {
	return config + `
moved {
  from = kubernetes_api_service.test
  to   = kubernetes_api_service_v1.test
}
`
}

func testAccAPIServiceMoveState(t *testing.T, version, config string) {
	t.Helper()
	testAccAPIServiceMoveStateWithAction(t, version, config, plancheck.ResourceActionNoop)
}

// testAccAPIServiceMoveStateWithAction applies config as kubernetes_api_service under an
// SDKv2 release, plans the move without applying it (PlanOnly, with and without refresh),
// then applies it. The object keeps its uid (not replaced) and is not modified (see
// apiServiceSnapshot).
func testAccAPIServiceMoveStateWithAction(t *testing.T, version, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameUID := statecheck.CompareValue(compare.ValuesSame())
	unchanged := &apiServiceSnapshot{}
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(apiServiceV1Address, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(version),
				Config:            testAccAPIServiceMoveSource(config),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceAlias, uidPath),
				},
				Check: unchanged.check(apiServiceAlias),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: expectAction,
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(apiServiceV1Address, uidPath),
				},
				Check: unchanged.check(apiServiceV1Address),
			},
		},
	})
}

// Moved from SDKv2 (v3.6.0)

func TestAccAPIServiceV1_MoveStateFromUnversioned_basic(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversioned_modified(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_modified(randomAPIService()))
}

// No service block: the mover must write service = [], not null, or the move would plan a
// replacement.
func TestAccAPIServiceV1_MoveStateFromUnversioned_localService(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_localService(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversioned_minimal(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2ProviderVersion, testAccAPIServiceV1Config_minimal(randomAPIService()))
}

// labels = {} and annotations = {}: SDKv2 stored them as null, so the first plan after the
// move updates state to {}, the same one-off update the in-place upgrade makes.
func TestAccAPIServiceV1_MoveStateFromUnversioned_emptyMetadata(t *testing.T) {
	testAccAPIServiceMoveStateWithAction(t, sdkv2ProviderVersion,
		testAccAPIServiceV1Config_emptyMetadata(randomAPIService()), plancheck.ResourceActionUpdate)
}

// The SDKv2 alias never had an identity, so MoveState builds one. Identity is visible in
// state only from Terraform 1.12.
func TestAccAPIServiceV1_MoveStateFromUnversioned_identity(t *testing.T) {
	name, group, version := randomAPIService()
	config := testAccAPIServiceV1Config_basic(name, group, version)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: releasedProvider(sdkv2ProviderVersion),
				Config:            testAccAPIServiceMoveSource(config),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   testAccAPIServiceMoveTarget(config),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(apiServiceV1Address, map[string]knownvalue.Check{
						"name":        knownvalue.StringExact(name),
						"api_version": knownvalue.StringExact("apiregistration.k8s.io/v1"),
						"kind":        knownvalue.StringExact("APIService"),
					}),
				},
			},
		},
	})
}

// MoveState must accept only kubernetes_api_service. A move from any other type is skipped,
// and Terraform then fails the move rather than accepting state decoded with the wrong
// shape. The provider-address and schema-version guards cannot be reached from a
// configuration; TestAPIServiceMoveStateSource covers them.
func TestAccAPIServiceV1_MoveStateFromOtherTypeIsRejected(t *testing.T) {
	name, group, version := randomAPIService()
	configMapName := strings.ReplaceAll(group, ".", "-")
	sourceConfig := testAccAPIServiceV1Config_configMap(configMapName)
	targetConfig := testAccAPIServiceV1Config_minimal(name, group, version) + `
moved {
  from = kubernetes_config_map_v1.test
  to   = kubernetes_api_service_v1.test
}
`

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAPIServiceV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{Config: sourceConfig},
			{
				Config:      targetConfig,
				ExpectError: regexp.MustCompile(`Unable to Move Resource State`),
			},
			// Leave the config map under its own address so the test can destroy it.
			{Config: sourceConfig},
		},
	})
}

func testAccAPIServiceV1Config_configMap(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1" "test" {
  metadata {
    name      = %q
    namespace = "default"
  }
}
`, name)
}

// TestAPIServiceMoveStateSource runs the StateMover on SDKv2-shaped raw JSON without a
// cluster. It covers what a configuration cannot reach: the source guards (type, provider
// address, schema version) and malformed or absent source state.
func TestAPIServiceMoveStateSource(t *testing.T) {
	ctx := context.Background()
	r := &apiregistrationv1.APIServiceV1{}
	var schemaResp frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schemaResp)

	const service = `[{"name":"metrics-server","namespace":"kube-system","port":443}]`
	valid := `{"id":"v1.example.com","metadata":[{"name":"v1.example.com","uid":"retained","resource_version":"7","generation":0,` +
		`"labels":{},"annotations":null,"generate_name":""}],` +
		`"spec":[{"ca_bundle":"","group":"example.com","group_priority_minimum":1,"insecure_skip_tls_verify":true,` +
		`"service":` + service + `,"version":"v1","version_priority":1}]}`

	for _, tc := range []struct {
		name, sourceType, provider, raw string
		version                         int64
		wantSkip                        bool
		wantDetail                      string
		check                           func(*testing.T, apiregistrationv1.APIServiceV1Model)
	}{
		{name: "valid", raw: valid, check: func(t *testing.T, s apiregistrationv1.APIServiceV1Model) {
			m, spec := s.Metadata[0], s.Spec[0]
			if s.ID.ValueString() != "v1.example.com" || m.UID.ValueString() != "retained" || m.ResourceVersion.ValueString() != "7" ||
				m.Labels.IsNull() || !m.Annotations.IsNull() || !m.GenerateName.IsNull() {
				t.Errorf("incorrect metadata: %#v", m)
			}
			if spec.Group.ValueString() != "example.com" || !spec.InsecureSkipTLSVerify.ValueBool() || spec.CABundle.ValueString() != "" ||
				len(spec.Service) != 1 || spec.Service[0].Port.ValueInt64() != 443 {
				t.Errorf("incorrect spec: %#v", spec)
			}
		}},
		{name: "privateRegistry", provider: "registry.example.com/hashicorp/kubernetes", raw: valid},
		{name: "generatedName", raw: strings.Replace(valid, `"generate_name":""`, `"generate_name":"v1-"`, 1),
			check: func(t *testing.T, s apiregistrationv1.APIServiceV1Model) {
				if s.Metadata[0].GenerateName.ValueString() != "v1-" {
					t.Error("lost generate_name")
				}
			}},
		{name: "nullPort", raw: strings.Replace(valid, `"port":443`, `"port":null`, 1),
			check: func(t *testing.T, s apiregistrationv1.APIServiceV1Model) {
				if !s.Spec[0].Service[0].Port.IsNull() {
					t.Error("a stored null port must stay null")
				}
			}},
		// An absent service must be [] as SDKv2 stored it, not null.
		{name: "localService", raw: strings.Replace(valid, service, `[]`, 1),
			check: func(t *testing.T, s apiregistrationv1.APIServiceV1Model) {
				if s.Spec[0].Service == nil || len(s.Spec[0].Service) != 0 {
					t.Errorf("expected an empty, non-null service list, got %#v", s.Spec[0].Service)
				}
			}},
		{name: "wrongType", sourceType: "kubernetes_service", raw: valid, wantSkip: true},
		{name: "v1Type", sourceType: "kubernetes_api_service_v1", raw: valid, wantSkip: true},
		{name: "wrongProvider", provider: "registry.terraform.io/example/kubernetes", raw: valid, wantSkip: true},
		{name: "lookalikeProvider", provider: "registry.example.com/nothashicorp/kubernetes", raw: valid, wantSkip: true},
		{name: "wrongVersion", version: 1, raw: valid, wantSkip: true},
		{name: "missingJSON", wantDetail: "The source state has no JSON data. Flatmap state is not supported."},
		{name: "malformedJSON", raw: "{", wantDetail: "-"},
		{name: "emptyID", raw: `{"metadata":[{}],"spec":[{}]}`, wantDetail: "The source state must have a non-empty id."},
		{name: "missingMetadata", raw: `{"id":"x","spec":[{}]}`, wantDetail: "Expected exactly 1 metadata element in the source state, got 0."},
		{name: "missingSpec", raw: `{"id":"x","metadata":[{}]}`, wantDetail: "Expected exactly 1 spec element in the source state, got 0."},
		{name: "multipleServices", raw: `{"id":"x","metadata":[{}],"spec":[{"service":[{},{}]}]}`,
			wantDetail: "Expected at most 1 spec.service element in the source state, got 2."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := frameworkresource.MoveStateRequest{
				SourceTypeName:        "kubernetes_api_service",
				SourceProviderAddress: "registry.terraform.io/hashicorp/kubernetes",
				SourceSchemaVersion:   tc.version,
			}
			if tc.sourceType != "" {
				req.SourceTypeName = tc.sourceType
			}
			if tc.provider != "" {
				req.SourceProviderAddress = tc.provider
			}
			if tc.raw != "" {
				req.SourceRawState = &tfprotov6.RawState{JSON: []byte(tc.raw)}
			}
			id := nullIdentity(ctx)
			resp := frameworkresource.MoveStateResponse{
				TargetState:    tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil)},
				TargetIdentity: &id,
			}

			movers := r.MoveState(ctx)
			if len(movers) != 1 || movers[0].SourceSchema != nil {
				t.Fatal("expected exactly one mover decoding raw state")
			}
			movers[0].StateMover(ctx, req, &resp)

			wantError := tc.wantDetail != ""
			if resp.Diagnostics.HasError() != wantError {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			if wantError && tc.wantDetail != "-" && resp.Diagnostics[0].Detail() != tc.wantDetail {
				t.Fatalf("diagnostic detail = %q, want %q", resp.Diagnostics[0].Detail(), tc.wantDetail)
			}
			if wantError || tc.wantSkip {
				if !resp.TargetState.Raw.IsNull() || !resp.TargetIdentity.Raw.IsNull() {
					t.Fatal("a skipped or failed move must not set target state or identity")
				}
				return
			}

			var state apiregistrationv1.APIServiceV1Model
			if diags := resp.TargetState.Get(ctx, &state); diags.HasError() {
				t.Fatal(diags)
			}
			if tc.check != nil {
				tc.check(t, state)
			}
			var identity common.ResourceIdentity
			if diags := resp.TargetIdentity.Get(ctx, &identity); diags.HasError() {
				t.Fatal(diags)
			}
			if identity != apiServiceIdentityValue("v1.example.com") {
				t.Fatalf("identity: %#v", identity)
			}
		})
	}
}

// Moved from SDKv2 (v2.37.1)

func TestAccAPIServiceV1_MoveStateFromUnversionedPreIdentity_basic(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_basic(randomAPIService()))
}

func TestAccAPIServiceV1_MoveStateFromUnversionedPreIdentity_localService(t *testing.T) {
	testAccAPIServiceMoveState(t, sdkv2PreIdentityProviderVersion, testAccAPIServiceV1Config_localService(randomAPIService()))
}
