// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/apiregistrationv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// TestAPIServiceMoveState exercises the StateMover with SDKv2-shaped raw JSON, without a
// running cluster. Matching sources are moved field by field, other sources are skipped,
// and absent or malformed source state returns an error with no target state or identity.
func TestAPIServiceMoveState(t *testing.T) {
	ctx := context.Background()
	r := &apiregistrationv1.APIServiceV1{}
	var schema frameworkresource.SchemaResponse
	r.Schema(ctx, frameworkresource.SchemaRequest{}, &schema)
	identitySchema := common.IdentitySchema()

	// SDKv2 state as written by kubernetes_api_service at schema version 0.
	valid := `{"id":"v1.example.com","metadata":[{"name":"v1.example.com","uid":"retained","resource_version":"7","generation":0,` +
		`"labels":{},"annotations":null,"generate_name":""}],` +
		`"spec":[{"ca_bundle":"","group":"example.com","group_priority_minimum":1,"insecure_skip_tls_verify":true,` +
		`"service":[{"name":"metrics-server","namespace":"kube-system","port":443}],"version":"v1","version_priority":1}]}`
	if !json.Valid([]byte(valid)) {
		t.Fatal("invalid fixture")
	}

	for _, tc := range []struct {
		name, sourceType, provider, raw string
		version                         int64
		wantError, wantSkip, noIdentity bool
		wantDetail                      string
		nullLabels, emptyAnnotations    bool
		noService, nullPort             bool
		caBundle, generateName          string
	}{
		{name: "valid", raw: valid},
		{name: "localService", raw: strings.Replace(valid, `[{"name":"metrics-server","namespace":"kube-system","port":443}]`, `[]`, 1), noService: true},
		{name: "omittedService", raw: strings.Replace(valid, `"service":[{"name":"metrics-server","namespace":"kube-system","port":443}],`, ``, 1), noService: true},
		{name: "nullPort", raw: strings.Replace(valid, `"port":443`, `"port":null`, 1), nullPort: true},
		{name: "caBundle", raw: strings.Replace(valid, `"ca_bundle":""`, `"ca_bundle":"data"`, 1), caBundle: "data"},
		{name: "nullMaps", raw: strings.Replace(valid, `"labels":{}`, `"labels":null`, 1), nullLabels: true},
		{name: "emptyMaps", raw: strings.Replace(valid, `"annotations":null`, `"annotations":{}`, 1), emptyAnnotations: true},
		{name: "generatedName", raw: strings.Replace(valid, `"generate_name":""`, `"generate_name":"v1-"`, 1), generateName: "v1-"},
		{name: "withoutTargetIdentity", raw: valid, noIdentity: true},
		{name: "privateRegistry", provider: "registry.example.com/hashicorp/kubernetes", raw: valid},
		{name: "wrongType", sourceType: "kubernetes_service", raw: valid, wantSkip: true},
		{name: "v1Type", sourceType: "kubernetes_api_service_v1", raw: valid, wantSkip: true},
		{name: "prefixedType", sourceType: "other_kubernetes_api_service", raw: valid, wantSkip: true},
		{name: "wrongProvider", provider: "registry.terraform.io/example/kubernetes", raw: valid, wantSkip: true},
		{name: "lookalikeProvider", provider: "registry.example.com/nothashicorp/kubernetes", raw: valid, wantSkip: true},
		{name: "emptyProvider", provider: "-", raw: valid, wantSkip: true},
		{name: "wrongVersion", version: 1, raw: valid, wantSkip: true},
		{name: "missingJSON", wantError: true, wantDetail: "The source state has no JSON data. Flatmap state is not supported."},
		{name: "malformedJSON", raw: "{", wantError: true},
		{name: "emptyID", raw: `{"metadata":[{}],"spec":[{}]}`, wantError: true, wantDetail: "The source state must have a non-empty id."},
		{name: "missingMetadata", raw: `{"id":"x","spec":[{}]}`, wantError: true, wantDetail: "Expected exactly 1 metadata element in the source state, got 0."},
		{name: "multipleMetadata", raw: `{"id":"x","metadata":[{},{}],"spec":[{}]}`, wantError: true, wantDetail: "Expected exactly 1 metadata element in the source state, got 2."},
		{name: "missingSpec", raw: `{"id":"x","metadata":[{}]}`, wantError: true, wantDetail: "Expected exactly 1 spec element in the source state, got 0."},
		{name: "multipleServices", raw: `{"id":"x","metadata":[{}],"spec":[{"service":[{},{}]}]}`, wantError: true, wantDetail: "Expected at most 1 spec.service element in the source state, got 2."},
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
			if tc.provider == "-" {
				req.SourceProviderAddress = ""
			} else if tc.provider != "" {
				req.SourceProviderAddress = tc.provider
			}
			if tc.raw != "" {
				req.SourceRawState = &tfprotov6.RawState{JSON: []byte(tc.raw)}
			}
			resp := frameworkresource.MoveStateResponse{
				TargetState: tfsdk.State{Schema: schema.Schema, Raw: tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil)},
			}
			if !tc.noIdentity {
				resp.TargetIdentity = &tfsdk.ResourceIdentity{Schema: identitySchema, Raw: tftypes.NewValue(identitySchema.Type().TerraformType(ctx), nil)}
			}

			movers := r.MoveState(ctx)
			if len(movers) != 1 || movers[0].SourceSchema != nil {
				t.Fatal("expected exactly one mover decoding raw state")
			}
			movers[0].StateMover(ctx, req, &resp)

			if resp.Diagnostics.HasError() != tc.wantError {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			if tc.wantDetail != "" && (len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Detail() != tc.wantDetail) {
				t.Fatalf("expected diagnostic detail %q, got %v", tc.wantDetail, resp.Diagnostics)
			}
			if tc.wantError || tc.wantSkip {
				if !resp.TargetState.Raw.IsNull() {
					t.Fatal("unexpected target state")
				}
				if resp.TargetIdentity != nil && !resp.TargetIdentity.Raw.IsNull() {
					t.Fatal("unexpected target identity")
				}
				return
			}

			var state apiregistrationv1.APIServiceV1Model
			if diags := resp.TargetState.Get(ctx, &state); diags.HasError() {
				t.Fatal(diags)
			}
			m := state.Metadata[0]
			if state.ID.ValueString() != "v1.example.com" || m.Name.ValueString() != "v1.example.com" ||
				m.UID.ValueString() != "retained" || m.ResourceVersion.ValueString() != "7" ||
				m.Annotations.IsNull() == tc.emptyAnnotations || m.Labels.IsNull() != tc.nullLabels {
				t.Fatalf("incorrect metadata: %#v", m)
			}
			if tc.generateName != "" {
				if m.GenerateName.ValueString() != tc.generateName {
					t.Fatal("lost generate_name")
				}
			} else if !m.GenerateName.IsNull() {
				t.Fatal("an unset generate_name must normalize to null")
			}

			if len(state.Spec) != 1 {
				t.Fatalf("expected one spec, got %d", len(state.Spec))
			}
			spec := state.Spec[0]
			if !spec.CABundle.Equal(types.StringValue(tc.caBundle)) || spec.Group.ValueString() != "example.com" ||
				spec.GroupPriorityMinimum.ValueInt64() != 1 || !spec.InsecureSkipTLSVerify.ValueBool() ||
				spec.Version.ValueString() != "v1" || spec.VersionPriority.ValueInt64() != 1 {
				t.Fatalf("incorrect spec: %#v", spec)
			}

			// The moved state must hold [] for an absent service, as SDKv2 did; null would
			// make the first plan replace the APIService.
			var service types.List
			if diags := resp.TargetState.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName("service"), &service); diags.HasError() {
				t.Fatal(diags)
			}
			if service.IsNull() {
				t.Fatal("spec.0.service must not be null")
			}
			if tc.noService {
				if len(service.Elements()) != 0 {
					t.Fatalf("expected no service, got %s", service)
				}
			} else {
				svc := spec.Service[0]
				if svc.Name.ValueString() != "metrics-server" || svc.Namespace.ValueString() != "kube-system" ||
					svc.Port.IsNull() != tc.nullPort || (!tc.nullPort && svc.Port.ValueInt64() != 443) {
					t.Fatalf("incorrect service: %#v", svc)
				}
			}

			if resp.TargetIdentity != nil {
				var identity common.ResourceIdentity
				if diags := resp.TargetIdentity.Get(ctx, &identity); diags.HasError() {
					t.Fatal(diags)
				}
				if identity != apiServiceIdentityValue("v1.example.com") {
					t.Fatalf("identity: %#v", identity)
				}
			}
		})
	}
}
