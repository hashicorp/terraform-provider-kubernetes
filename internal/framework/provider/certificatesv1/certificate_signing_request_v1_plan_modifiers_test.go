// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

var certificateSigningRequestV1SpecObjectType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"expiration_seconds": types.Int64Type,
	"request":            types.StringType,
	"signer_name":        types.StringType,
	"usages":             types.SetType{ElemType: types.StringType},
}}

var certificateSigningRequestV1MetadataObjectType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"annotations":      types.MapType{ElemType: types.StringType},
	"generate_name":    types.StringType,
	"generation":       types.Int64Type,
	"labels":           types.MapType{ElemType: types.StringType},
	"name":             types.StringType,
	"resource_version": types.StringType,
	"uid":              types.StringType,
}}

// certificateSigningRequestV1NonNullRaw stands in for an existing resource: the
// RequiresReplaceIf modifiers only look at whether the whole state and plan are null.
var certificateSigningRequestV1NonNullRaw = tftypes.NewValue(tftypes.String, "existing")

func certificateSigningRequestV1TestUsagesSet(t *testing.T, values ...attr.Value) types.Set {
	t.Helper()
	return types.SetValueMust(types.StringType, values)
}

func certificateSigningRequestV1TestSpecList(t *testing.T, usages types.Set, request types.String) types.List {
	t.Helper()
	v, diags := types.ListValueFrom(context.Background(), certificateSigningRequestV1SpecObjectType, []CertificateSigningRequestV1SpecModel{{
		ExpirationSeconds: types.Int64Value(0),
		Request:           request,
		SignerName:        types.StringValue("kubernetes.io/kube-apiserver-client"),
		Usages:            usages,
	}})
	if diags.HasError() {
		t.Fatalf("building spec list: %v", diags)
	}
	return v
}

func certificateSigningRequestV1TestSpecBlock(t *testing.T) schema.ListNestedBlock {
	t.Helper()
	block, ok := certificateSigningRequestV1Schema(context.Background()).Blocks["spec"].(schema.ListNestedBlock)
	if !ok {
		t.Fatal("spec is not a ListNestedBlock")
	}
	return block
}

func certificateSigningRequestV1TestMetadataBlock(t *testing.T) schema.ListNestedBlock {
	t.Helper()
	block, ok := certificateSigningRequestV1Schema(context.Background()).Blocks["metadata"].(schema.ListNestedBlock)
	if !ok {
		t.Fatal("metadata is not a ListNestedBlock")
	}
	return block
}

func certificateSigningRequestV1TestMetadataList(t *testing.T, labels types.Map) types.List {
	t.Helper()
	value, diags := types.ListValueFrom(context.Background(), certificateSigningRequestV1MetadataObjectType, []common.MetadataModel{{
		MetadataBase: common.MetadataBase{
			Labels:          labels,
			Annotations:     types.MapNull(types.StringType),
			Generation:      types.Int64Value(0),
			Name:            types.StringValue("csr-test"),
			ResourceVersion: types.StringValue(""),
			UID:             types.StringValue(""),
		},
		GenerateName: types.StringNull(),
	}})
	if diags.HasError() {
		t.Fatalf("building metadata list: %v", diags)
	}
	return value
}

func certificateSigningRequestV1TestUsagesAttribute(t *testing.T) schema.SetAttribute {
	t.Helper()
	usages, ok := certificateSigningRequestV1TestSpecBlock(t).NestedObject.Attributes["usages"].(schema.SetAttribute)
	if !ok {
		t.Fatal("spec.usages is not a SetAttribute")
	}
	return usages
}

// TestCertificateSigningRequestV1UsagesPlanModifier checks spec.usages replaces on every
// real change but not on null <-> an empty set, which SDKv2 planned as no change.
func TestCertificateSigningRequestV1UsagesPlanModifier(t *testing.T) {
	ctx := context.Background()
	null := types.SetNull(types.StringType)
	empty := certificateSigningRequestV1TestUsagesSet(t)
	client := certificateSigningRequestV1TestUsagesSet(t, types.StringValue("client auth"))
	both := certificateSigningRequestV1TestUsagesSet(t, types.StringValue("client auth"), types.StringValue("digital signature"))
	unknown := types.SetUnknown(types.StringType)

	cases := map[string]struct {
		state, plan types.Set
		want        bool
	}{
		"null to empty":   {null, empty, false},
		"empty to null":   {empty, null, false},
		"equal":           {client, client, false},
		"null to values":  {null, client, true},
		"values to null":  {client, null, true},
		"empty to values": {empty, client, true},
		"values to empty": {client, empty, true},
		"values changed":  {client, both, true},
		"plan unknown":    {client, unknown, true},
		"null to unknown": {null, unknown, true},
	}

	modifiers := certificateSigningRequestV1TestUsagesAttribute(t).PlanModifiers
	if len(modifiers) == 0 {
		t.Fatal("spec.usages has no plan modifiers")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.SetRequest{
				Path:       path.Root("spec").AtListIndex(0).AtName("usages"),
				StateValue: c.state,
				PlanValue:  c.plan,
				State:      tfsdk.State{Raw: certificateSigningRequestV1NonNullRaw},
				Plan:       tfsdk.Plan{Raw: certificateSigningRequestV1NonNullRaw},
			}
			got := false
			for _, m := range modifiers {
				resp := &planmodifier.SetResponse{PlanValue: c.plan}
				m.PlanModifySet(ctx, req, resp)
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
				}
				got = got || resp.RequiresReplace
			}
			if got != c.want {
				t.Fatalf("RequiresReplace = %t, want %t", got, c.want)
			}
		})
	}
}

// TestCertificateSigningRequestV1SpecPlanModifier checks the spec block replaces on every
// real change but not when only usages moves between null and an empty set.
func TestCertificateSigningRequestV1SpecPlanModifier(t *testing.T) {
	ctx := context.Background()
	null := types.SetNull(types.StringType)
	empty := certificateSigningRequestV1TestUsagesSet(t)
	client := certificateSigningRequestV1TestUsagesSet(t, types.StringValue("client auth"))
	req1 := types.StringValue("request-1")
	req2 := types.StringValue("request-2")
	emptyList := types.ListValueMust(certificateSigningRequestV1SpecObjectType, []attr.Value{})

	cases := map[string]struct {
		state, plan types.List
		want        bool
	}{
		"usages null to empty":   {certificateSigningRequestV1TestSpecList(t, null, req1), certificateSigningRequestV1TestSpecList(t, empty, req1), false},
		"usages empty to null":   {certificateSigningRequestV1TestSpecList(t, empty, req1), certificateSigningRequestV1TestSpecList(t, null, req1), false},
		"usages null to values":  {certificateSigningRequestV1TestSpecList(t, null, req1), certificateSigningRequestV1TestSpecList(t, client, req1), true},
		"request changed":        {certificateSigningRequestV1TestSpecList(t, client, req1), certificateSigningRequestV1TestSpecList(t, client, req2), true},
		"request unknown":        {certificateSigningRequestV1TestSpecList(t, client, req1), certificateSigningRequestV1TestSpecList(t, client, types.StringUnknown()), true},
		"usages unknown":         {certificateSigningRequestV1TestSpecList(t, null, req1), certificateSigningRequestV1TestSpecList(t, types.SetUnknown(types.StringType), req1), true},
		"element added (import)": {emptyList, certificateSigningRequestV1TestSpecList(t, client, req1), true},
		"element removed":        {certificateSigningRequestV1TestSpecList(t, client, req1), emptyList, true},
		"list unknown":           {certificateSigningRequestV1TestSpecList(t, client, req1), types.ListUnknown(certificateSigningRequestV1SpecObjectType), true},
	}

	modifiers := certificateSigningRequestV1TestSpecBlock(t).PlanModifiers
	if len(modifiers) == 0 {
		t.Fatal("spec has no plan modifiers")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.ListRequest{
				Path:       path.Root("spec"),
				StateValue: c.state,
				PlanValue:  c.plan,
				State:      tfsdk.State{Raw: certificateSigningRequestV1NonNullRaw},
				Plan:       tfsdk.Plan{Raw: certificateSigningRequestV1NonNullRaw},
			}
			got := false
			for _, m := range modifiers {
				resp := &planmodifier.ListResponse{PlanValue: c.plan}
				m.PlanModifyList(ctx, req, resp)
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
				}
				got = got || resp.RequiresReplace
			}
			if got != c.want {
				t.Fatalf("RequiresReplace = %t, want %t", got, c.want)
			}
		})
	}
}

// This pure plan-modifier test covers the SDKv2 block-level ForceNew behavior. HCL
// acceptance tests cover the same user-visible action separately.
func TestCertificateSigningRequestV1MetadataPlanModifier(t *testing.T) {
	ctx := context.Background()
	null := types.MapNull(types.StringType)
	empty := types.MapValueMust(types.StringType, map[string]attr.Value{})
	old := types.MapValueMust(types.StringType, map[string]attr.Value{"app": types.StringValue("old")})
	updated := types.MapValueMust(types.StringType, map[string]attr.Value{"app": types.StringValue("new")})
	unknownValue := types.MapValueMust(types.StringType, map[string]attr.Value{"app": types.StringUnknown()})

	cases := map[string]struct {
		state, plan types.List
		want        bool
	}{
		"label value unknown": {
			state: certificateSigningRequestV1TestMetadataList(t, old),
			plan:  certificateSigningRequestV1TestMetadataList(t, unknownValue),
			want:  true,
		},
		"label with unknown value added": {
			state: certificateSigningRequestV1TestMetadataList(t, null),
			plan:  certificateSigningRequestV1TestMetadataList(t, unknownValue),
			want:  true,
		},
		"null to empty is state only": {
			state: certificateSigningRequestV1TestMetadataList(t, null),
			plan:  certificateSigningRequestV1TestMetadataList(t, empty),
		},
		"label value changes": {
			state: certificateSigningRequestV1TestMetadataList(t, old),
			plan:  certificateSigningRequestV1TestMetadataList(t, updated),
			want:  true,
		},
		"label removed": {
			state: certificateSigningRequestV1TestMetadataList(t, old),
			plan:  certificateSigningRequestV1TestMetadataList(t, null),
			want:  true,
		},
		"block removed": {
			state: certificateSigningRequestV1TestMetadataList(t, old),
			plan:  types.ListValueMust(certificateSigningRequestV1MetadataObjectType, []attr.Value{}),
			want:  true,
		},
	}

	modifiers := certificateSigningRequestV1TestMetadataBlock(t).PlanModifiers
	if len(modifiers) == 0 {
		t.Fatal("metadata has no plan modifiers")
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.ListRequest{
				Path:       path.Root("metadata"),
				StateValue: tc.state,
				PlanValue:  tc.plan,
				State:      tfsdk.State{Raw: certificateSigningRequestV1NonNullRaw},
				Plan:       tfsdk.Plan{Raw: certificateSigningRequestV1NonNullRaw},
			}
			got := false
			for _, modifier := range modifiers {
				resp := &planmodifier.ListResponse{PlanValue: tc.plan}
				modifier.PlanModifyList(ctx, req, resp)
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
				}
				got = got || resp.RequiresReplace
			}
			if got != tc.want {
				t.Fatalf("RequiresReplace = %t, want %t", got, tc.want)
			}
		})
	}
}

func certificateSigningRequestV1TestExpirationSecondsAttribute(t *testing.T) schema.Int64Attribute {
	t.Helper()
	attr, ok := certificateSigningRequestV1TestSpecBlock(t).NestedObject.Attributes["expiration_seconds"].(schema.Int64Attribute)
	if !ok {
		t.Fatal("spec.expiration_seconds is not an Int64Attribute")
	}
	return attr
}

// TestCertificateSigningRequestV1ExpirationSecondsPlanModifier checks
// spec.expiration_seconds replaces on every real change but not on null <-> 0:
// SDKv2's legacy integer representation stored an omitted value as 0.
func TestCertificateSigningRequestV1ExpirationSecondsPlanModifier(t *testing.T) {
	ctx := context.Background()
	null := types.Int64Null()
	zero := types.Int64Value(0)
	day := types.Int64Value(86400)
	hour := types.Int64Value(3600)
	unknown := types.Int64Unknown()

	cases := map[string]struct {
		state, plan types.Int64
		want        bool
	}{
		"null to zero (pre-2.32 state)": {null, zero, false},
		"zero to null":                  {zero, null, false},
		"equal":                         {day, day, false},
		"zero to value":                 {zero, day, true},
		"value to zero (removed)":       {day, zero, true},
		"null to value":                 {null, day, true},
		"value changed":                 {day, hour, true},
		"plan unknown":                  {day, unknown, true},
		"null to unknown":               {null, unknown, true},
	}

	modifiers := certificateSigningRequestV1TestExpirationSecondsAttribute(t).PlanModifiers
	if len(modifiers) == 0 {
		t.Fatal("spec.expiration_seconds has no plan modifiers")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.Int64Request{
				Path:       path.Root("spec").AtListIndex(0).AtName("expiration_seconds"),
				StateValue: c.state,
				PlanValue:  c.plan,
				State:      tfsdk.State{Raw: certificateSigningRequestV1NonNullRaw},
				Plan:       tfsdk.Plan{Raw: certificateSigningRequestV1NonNullRaw},
			}
			got := false
			for _, m := range modifiers {
				resp := &planmodifier.Int64Response{PlanValue: c.plan}
				m.PlanModifyInt64(ctx, req, resp)
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
				}
				got = got || resp.RequiresReplace
			}
			if got != c.want {
				t.Fatalf("RequiresReplace = %t, want %t", got, c.want)
			}
		})
	}
}
