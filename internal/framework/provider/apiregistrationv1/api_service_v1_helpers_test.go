// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"k8s.io/utils/ptr"

	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
)

func TestFlattenAPIServiceV1Spec(t *testing.T) {
	t.Run("local service", func(t *testing.T) {
		got := flattenAPIServiceV1Spec(apiregv1.APIServiceSpec{
			Group: "example.com", GroupPriorityMinimum: 1, Version: "v1", VersionPriority: 1,
		})
		if len(got) != 1 {
			t.Fatalf("expected one spec, got %d", len(got))
		}
		// A nil slice would be stored as null and compared against SDKv2's [].
		if got[0].Service == nil || len(got[0].Service) != 0 {
			t.Fatalf("absent service must flatten to an empty, non-nil slice: %#v", got[0].Service)
		}
		// SDKv2 stored "" for an absent caBundle and false for insecureSkipTLSVerify.
		if !got[0].CABundle.Equal(types.StringValue("")) || !got[0].InsecureSkipTLSVerify.Equal(types.BoolValue(false)) {
			t.Fatalf("unexpected defaults: %#v", got[0])
		}
	})

	t.Run("service without port", func(t *testing.T) {
		got := flattenAPIServiceV1Spec(apiregv1.APIServiceSpec{
			Service: &apiregv1.ServiceReference{Name: "svc", Namespace: "ns"},
		})
		if len(got[0].Service) != 1 || !got[0].Service[0].Port.IsNull() {
			t.Fatalf("a nil port must flatten to null: %#v", got[0].Service)
		}
	})

	t.Run("round trip", func(t *testing.T) {
		in := apiregv1.APIServiceSpec{
			CABundle:              []byte("data"),
			Group:                 "example.com",
			GroupPriorityMinimum:  100,
			InsecureSkipTLSVerify: false,
			Service:               &apiregv1.ServiceReference{Name: "svc", Namespace: "ns", Port: ptr.To(int32(8443))},
			Version:               "v1",
			VersionPriority:       15,
		}
		if got := expandAPIServiceV1Spec(flattenAPIServiceV1Spec(in)); !reflect.DeepEqual(got, in) {
			t.Fatalf("round trip mismatch:\n got %#v\nwant %#v", got, in)
		}
	})
}

func TestExpandAPIServiceV1Spec(t *testing.T) {
	if got := expandAPIServiceV1Spec(nil); !reflect.DeepEqual(got, apiregv1.APIServiceSpec{}) {
		t.Fatalf("empty input: %#v", got)
	}

	spec := []APIServiceV1SpecModel{{
		CABundle:              types.StringValue(""),
		Group:                 types.StringValue("example.com"),
		GroupPriorityMinimum:  types.Int64Value(1),
		InsecureSkipTLSVerify: types.BoolValue(true),
		Service:               []APIServiceV1ServiceModel{},
		Version:               types.StringValue("v1"),
		VersionPriority:       types.Int64Value(1),
	}}
	got := expandAPIServiceV1Spec(spec)
	if got.Service != nil {
		t.Fatalf("no service block must expand to a nil service: %#v", got.Service)
	}
	if len(got.CABundle) != 0 || !got.InsecureSkipTLSVerify {
		t.Fatalf("unexpected spec: %#v", got)
	}

	// SDKv2 only sent a positive port; a null port leaves the API default to apply.
	spec[0].Service = []APIServiceV1ServiceModel{{
		Name: types.StringValue("svc"), Namespace: types.StringValue("ns"), Port: types.Int64Null(),
	}}
	if got := expandAPIServiceV1Spec(spec); got.Service == nil || got.Service.Port != nil {
		t.Fatalf("null port must not be sent: %#v", got.Service)
	}
}

func TestAPIServiceV1SpecEqual(t *testing.T) {
	base := func() []APIServiceV1SpecModel {
		return flattenAPIServiceV1Spec(apiregv1.APIServiceSpec{
			Group: "example.com", GroupPriorityMinimum: 1, Version: "v1", VersionPriority: 1,
			Service: &apiregv1.ServiceReference{Name: "svc", Namespace: "ns", Port: ptr.To(int32(443))},
		})
	}
	if !apiServiceV1SpecEqual(base(), base()) {
		t.Fatal("identical specs must be equal")
	}
	for name, mutate := range map[string]func(s []APIServiceV1SpecModel){
		"ca_bundle":      func(s []APIServiceV1SpecModel) { s[0].CABundle = types.StringValue("data") },
		"group":          func(s []APIServiceV1SpecModel) { s[0].Group = types.StringValue("other.com") },
		"group_priority": func(s []APIServiceV1SpecModel) { s[0].GroupPriorityMinimum = types.Int64Value(2) },
		"insecure":       func(s []APIServiceV1SpecModel) { s[0].InsecureSkipTLSVerify = types.BoolValue(true) },
		"version":        func(s []APIServiceV1SpecModel) { s[0].Version = types.StringValue("v2") },
		"version_prio":   func(s []APIServiceV1SpecModel) { s[0].VersionPriority = types.Int64Value(2) },
		"service_name":   func(s []APIServiceV1SpecModel) { s[0].Service[0].Name = types.StringValue("other") },
		"service_ns":     func(s []APIServiceV1SpecModel) { s[0].Service[0].Namespace = types.StringValue("other") },
		"service_port":   func(s []APIServiceV1SpecModel) { s[0].Service[0].Port = types.Int64Value(8443) },
		"no_service":     func(s []APIServiceV1SpecModel) { s[0].Service = []APIServiceV1ServiceModel{} },
	} {
		t.Run(name, func(t *testing.T) {
			changed := base()
			mutate(changed)
			if apiServiceV1SpecEqual(base(), changed) {
				t.Fatal("a changed spec must not be equal")
			}
		})
	}
}

// TestServiceRequiresReplaceOnPresenceChange pins SDKv2 ForceNew on spec.service, which
// only marks the element count as RequiresNew: adding or removing the block replaces the
// APIService, changing a nested field does not.
func TestServiceRequiresReplaceOnPresenceChange(t *testing.T) {
	ctx := context.Background()
	elemType := types.ObjectType{AttrTypes: map[string]attr.Type{
		"name": types.StringType, "namespace": types.StringType, "port": types.Int64Type,
	}}
	service := func(port int64) attr.Value {
		return types.ObjectValueMust(elemType.AttrTypes, map[string]attr.Value{
			"name": types.StringValue("svc"), "namespace": types.StringValue("ns"), "port": types.Int64Value(port),
		})
	}
	list := func(elems ...attr.Value) types.List { return types.ListValueMust(elemType, elems) }
	nonNull := tftypes.NewValue(tftypes.String, "present")

	for _, tc := range []struct {
		name        string
		state, plan types.List
		want        bool
	}{
		{"unchanged", list(service(443)), list(service(443)), false},
		{"port change", list(service(443)), list(service(8443)), false},
		{"added", list(), list(service(443)), true},
		{"removed", list(service(443)), list(), true},
		{"null and empty", types.ListNull(elemType), list(), false},
		{"unknown plan", list(service(443)), types.ListUnknown(elemType), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := planmodifier.ListRequest{
				State:      tfsdk.State{Raw: nonNull},
				Plan:       tfsdk.Plan{Raw: nonNull},
				StateValue: tc.state,
				PlanValue:  tc.plan,
			}
			resp := &planmodifier.ListResponse{PlanValue: tc.plan}
			serviceRequiresReplaceOnPresenceChange().PlanModifyList(ctx, req, resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if resp.RequiresReplace != tc.want {
				t.Fatalf("RequiresReplace = %t, want %t", resp.RequiresReplace, tc.want)
			}
		})
	}
}
