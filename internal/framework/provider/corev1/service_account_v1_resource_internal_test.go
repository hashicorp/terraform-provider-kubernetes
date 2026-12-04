// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func serviceAccountTestSchema(ctx context.Context, defaultAccount bool) schema.Schema {
	var resp resource.SchemaResponse
	(&ServiceAccountV1{defaultAccount: defaultAccount}).Schema(ctx, resource.SchemaRequest{}, &resp)
	return resp.Schema
}

func TestServiceAccountInternalSecretsPreserveToken(t *testing.T) {
	token := corev1.ObjectReference{Name: "account-token-abc", UID: k8stypes.UID("token-uid"), Namespace: "ns"}
	got := serviceAccountSecrets([]string{"new"}, token.Name, []corev1.ObjectReference{token, {Name: "old"}})
	want := []corev1.ObjectReference{{Name: "new"}, token}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("references = %#v, want %#v", got, want)
	}
	got = serviceAccountSecrets([]string{token.Name}, token.Name, []corev1.ObjectReference{token})
	if len(got) != 1 || got[0] != token {
		t.Fatalf("token duplicated or changed: %#v", got)
	}
}

func TestServiceAccountInternalNoopPatch(t *testing.T) {
	ctx := context.Background()
	metadata := []common.NamespacedMetadataModel{{MetadataModel: common.MetadataModel{
		MetadataBase: common.MetadataBase{Labels: types.MapNull(types.StringType), Annotations: types.MapNull(types.StringType)},
	}}}
	state := ServiceAccountV1Model{
		Metadata: metadata, Secret: types.SetNull(serviceAccountReferenceType), ImagePullSecret: types.SetNull(serviceAccountReferenceType),
		AutomountServiceAccountToken: types.BoolValue(true),
	}
	plan := state
	plan.Secret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
	plan.ImagePullSecret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
	ops, diags := serviceAccountPatch(ctx, state, plan, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{ResourceVersion: "123"}})
	if diags.HasError() || len(ops) != 0 {
		t.Fatalf("empty representation change produced patch: %#v, %v", ops, diags)
	}
}

func TestServiceAccountInternalDefaultAdoptionPreservesReferences(t *testing.T) {
	ctx := context.Background()
	for _, empty := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty=%t", empty), func(t *testing.T) {
			current := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name: "default", Namespace: "ns", ResourceVersion: "100",
					Labels:      map[string]string{"controller": "keep"},
					Annotations: map[string]string{"controller": "keep"},
				},
				Secrets:          []corev1.ObjectReference{{Name: "pre-existing", Namespace: "ns", UID: k8stypes.UID("secret-uid")}},
				ImagePullSecrets: []corev1.LocalObjectReference{{Name: "pre-existing-pull"}},
			}
			before := current.DeepCopy()
			plan := ServiceAccountV1Model{
				Metadata:                     []common.NamespacedMetadataModel{{}},
				Secret:                       types.SetNull(serviceAccountReferenceType),
				ImagePullSecret:              types.SetNull(serviceAccountReferenceType),
				AutomountServiceAccountToken: types.BoolValue(true),
			}
			if empty {
				plan.Secret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
				plan.ImagePullSecret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
			}
			ops, diags := serviceAccountAdoptionPatch(ctx, plan, current)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if len(ops) != 1 || ops[0].GetPath() != "/automountServiceAccountToken" {
				t.Fatalf("omitted collections generated adoption patches: %#v", ops)
			}
			if !reflect.DeepEqual(current, before) {
				t.Fatalf("adoption altered pre-existing references: %#v", current)
			}
		})
	}
}

func TestServiceAccountInternalReferencePresence(t *testing.T) {
	ctx := context.Background()
	for _, empty := range []bool{false, true} {
		prior := types.SetNull(serviceAccountReferenceType)
		if empty {
			prior = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
		}
		got, diags := serviceAccountReferenceSet(ctx, nil, prior)
		if diags.HasError() || !got.Equal(prior) {
			t.Fatalf("presence lost: got %v, want %v, diagnostics %v", got, prior, diags)
		}
	}
	got, diags := serviceAccountSDKReferences(ctx, nil)
	if diags.HasError() || !got.IsNull() {
		t.Fatalf("null SDK references changed: %v, %v", got, diags)
	}
	got, diags = serviceAccountSDKReferences(ctx, []serviceAccountSDKReferenceV0{})
	if diags.HasError() || got.IsNull() || len(got.Elements()) != 0 {
		t.Fatalf("empty SDK references changed: %v, %v", got, diags)
	}
}

type serviceAccountTestFilters struct{}

func (serviceAccountTestFilters) GetIgnoreAnnotations() []string { return nil }
func (serviceAccountTestFilters) GetIgnoreLabels() []string      { return nil }

func TestServiceAccountInternalFlattenNilAutomount(t *testing.T) {
	model := ServiceAccountV1Model{
		AutomountServiceAccountToken: types.BoolValue(true),
		Secret:                       types.SetNull(serviceAccountReferenceType), ImagePullSecret: types.SetNull(serviceAccountReferenceType),
	}
	diags := serviceAccountFlatten(context.Background(), &model, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "account", Namespace: "ns"}}, serviceAccountTestFilters{})
	if diags.HasError() || model.AutomountServiceAccountToken.ValueBool() {
		t.Fatalf("nil automount did not flatten false: %#v, %v", model, diags)
	}
}

func TestServiceAccountInternalFlattenPreservesKnownLegacyToken(t *testing.T) {
	ctx := context.Background()
	const tokenName = "account-token-legacy"
	model := ServiceAccountV1Model{
		DefaultSecretName: types.StringValue(tokenName),
		Secret:            types.SetNull(serviceAccountReferenceType),
		ImagePullSecret:   types.SetNull(serviceAccountReferenceType),
	}
	account := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: "account", Namespace: "ns"},
		Secrets:    []corev1.ObjectReference{{Name: tokenName}, {Name: "user-secret"}},
	}
	diags := serviceAccountFlatten(ctx, &model, account, serviceAccountTestFilters{})
	if diags.HasError() || model.DefaultSecretName.ValueString() != tokenName {
		t.Fatalf("known legacy token lost: %v, %v", model.DefaultSecretName, diags)
	}
	names, diags := serviceAccountReferenceNames(ctx, model.Secret)
	if diags.HasError() || !reflect.DeepEqual(names, []string{"user-secret"}) {
		t.Fatalf("legacy token leaked into managed secrets: %v, %v", names, diags)
	}
}

func TestServiceAccountInternalImportedLegacyToken(t *testing.T) {
	for _, serverVersion := range []string{"v1.23.0", "v1.34.0"} {
		for _, name := range []string{"account", "default"} {
			t.Run(serverVersion+"/"+name, func(t *testing.T) {
				tokenName := name + "-token-legacy"
				account := &corev1.ServiceAccount{
					ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", UID: k8stypes.UID("account-uid")},
					Secrets:    []corev1.ObjectReference{{Name: tokenName, UID: k8stypes.UID("token-uid")}},
				}
				token := &corev1.Secret{
					TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
					ObjectMeta: metav1.ObjectMeta{
						Name: tokenName, Namespace: "ns",
						Annotations: map[string]string{
							corev1.ServiceAccountNameKey: name,
							corev1.ServiceAccountUIDKey:  string(account.UID),
						},
					},
					Type: corev1.SecretTypeServiceAccountToken,
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						t.Errorf("discovery attempted a mutation: %s %s", r.Method, r.URL.Path)
						http.Error(w, "unexpected mutation", http.StatusMethodNotAllowed)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					var response any
					switch r.URL.Path {
					case "/version":
						response = map[string]string{"gitVersion": serverVersion}
					case "/api/v1/namespaces/ns/secrets/" + tokenName:
						response = token
					default:
						t.Errorf("unexpected discovery request: %s", r.URL.Path)
						http.NotFound(w, r)
						return
					}
					if err := json.NewEncoder(w).Encode(response); err != nil {
						t.Error(err)
					}
				}))
				defer server.Close()
				conn, err := clientset.NewForConfig(&rest.Config{Host: server.URL})
				if err != nil {
					t.Fatal(err)
				}
				ctx := context.Background()
				discovered, diags := serviceAccountDiscoverDefaultSecret(ctx, conn, account)
				if diags.HasError() || discovered != tokenName {
					t.Fatalf("import lost existing default token: name=%q diagnostics=%v", discovered, diags)
				}
				state := ServiceAccountV1Model{
					DefaultSecretName: types.StringValue(discovered),
					Secret:            types.SetNull(serviceAccountReferenceType),
					ImagePullSecret:   types.SetNull(serviceAccountReferenceType),
				}
				if diags := serviceAccountFlatten(ctx, &state, account, serviceAccountTestFilters{}); diags.HasError() {
					t.Fatal(diags)
				}
				if len(state.Secret.Elements()) != 0 {
					t.Fatal("controller token was exposed as a managed secret")
				}
				plan := state
				plan.Secret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
				ops, diags := serviceAccountPatch(ctx, state, plan, account)
				if diags.HasError() || len(ops) != 0 {
					t.Fatalf("omitted secret configuration would alter the imported token: %#v, %v", ops, diags)
				}
			})
		}
	}
}

func TestServiceAccountInternalConcreteModelRoundtrip(t *testing.T) {
	ctx := context.Background()
	for _, defaultAccount := range []bool{false, true} {
		s := serviceAccountTestSchema(ctx, defaultAccount)
		state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
		name := "account"
		if defaultAccount {
			name = "default"
		}
		original := ServiceAccountV1Model{
			ID: types.StringValue("ns/" + name),
			Metadata: []common.NamespacedMetadataModel{{
				MetadataModel: common.MetadataModel{
					MetadataBase: common.MetadataBase{
						Name: types.StringValue(name), UID: types.StringValue("uid"),
						ResourceVersion: types.StringValue("123"), Generation: types.Int64Value(0),
						Labels:      types.MapNull(types.StringType),
						Annotations: types.MapValueMust(types.StringType, map[string]attr.Value{}),
					},
					GenerateName: types.StringNull(),
				},
				Namespace: types.StringValue("ns"),
			}},
			Secret:                       types.SetNull(serviceAccountReferenceType),
			ImagePullSecret:              types.SetValueMust(serviceAccountReferenceType, []attr.Value{}),
			AutomountServiceAccountToken: types.BoolValue(false),
			DefaultSecretName:            types.StringValue(""),
			Timeouts:                     timeouts.Value{Object: types.ObjectNull(timeoutsAttributeTypes(s))},
		}
		diags := serviceAccountWriteModel(ctx, &state, original, defaultAccount)
		if diags.HasError() {
			t.Fatal(diags)
		}
		originalRaw := state.Raw
		model, diags := serviceAccountReadModel(ctx, state, defaultAccount)
		if diags.HasError() || !model.ID.Equal(original.ID) || len(model.Metadata) != 1 || !model.Metadata[0].GenerateName.IsNull() {
			t.Fatalf("state decode failed: %#v, %v", model, diags)
		}
		diags = serviceAccountWriteModel(ctx, &state, model, defaultAccount)
		if diags.HasError() {
			t.Fatalf("state encode failed: %v", diags)
		}
		if !state.Raw.Equal(originalRaw) {
			t.Fatalf("state changed during roundtrip: got %s, want %s", state.Raw, originalRaw)
		}
	}
}

type serviceAccountTestClientsets struct {
	kubernetes.KubeClientsets
	serviceAccountTestFilters
	client *clientset.Clientset
}

func (c serviceAccountTestClientsets) MainClientset() (*clientset.Clientset, error) {
	return c.client, nil
}

// timeouts.create bounds every API call in Create, as in SDKv2, not only the waits.
func TestServiceAccountInternalCreateTimeoutBoundsAPICalls(t *testing.T) {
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
	conn, err := clientset.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	s := serviceAccountTestSchema(ctx, false)
	timeoutTypes := timeoutsAttributeTypes(s)
	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	model := ServiceAccountV1Model{
		ID: types.StringUnknown(),
		Metadata: []common.NamespacedMetadataModel{{
			MetadataModel: common.MetadataModel{
				MetadataBase: common.MetadataBase{
					Name: types.StringValue("account"), UID: types.StringUnknown(),
					ResourceVersion: types.StringUnknown(), Generation: types.Int64Unknown(),
					Labels: types.MapNull(types.StringType), Annotations: types.MapNull(types.StringType),
				},
				GenerateName: types.StringNull(),
			},
			Namespace: types.StringValue("ns"),
		}},
		Secret:                       types.SetNull(serviceAccountReferenceType),
		ImagePullSecret:              types.SetNull(serviceAccountReferenceType),
		AutomountServiceAccountToken: types.BoolValue(true),
		DefaultSecretName:            types.StringUnknown(),
		Timeouts: timeouts.Value{Object: types.ObjectValueMust(timeoutTypes, map[string]attr.Value{
			"create": types.StringValue("200ms"),
		})},
	}
	if diags := serviceAccountWriteModel(ctx, &plan, model, false); diags.HasError() {
		t.Fatal(diags)
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
	callback := func() any { return serviceAccountTestClientsets{client: conn} }
	start := time.Now()
	(&ServiceAccountV1{SDKv2Meta: callback}).Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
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

func TestServiceAccountInternalConfigureErrors(t *testing.T) {
	resp := resource.ConfigureResponse{}
	(&ServiceAccountV1{}).Configure(context.Background(), resource.ConfigureRequest{ProviderData: 1}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("wrong callback type accepted")
	}
	for _, callback := range []func() any{nil, func() any { return nil }, func() any { return 1 }} {
		_, _, diags := serviceAccountClient(callback)
		if !diags.HasError() {
			t.Fatal("invalid metadata accepted")
		}
	}
}

func TestServiceAccountInternalGenerateNamePlan(t *testing.T) {
	ctx := context.Background()
	metadata := serviceAccountTestSchema(ctx, false).Blocks["metadata"].(schema.ListNestedBlock)
	field := metadata.NestedObject.Attributes["generate_name"].(schema.StringAttribute)
	rawType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}
	present := tftypes.NewValue(rawType, map[string]tftypes.Value{})
	absent := tftypes.NewValue(rawType, nil)
	for _, tc := range []struct {
		name                   string
		prior, config, planned types.String
		want                   types.String
		create, destroy        bool
		replace                bool
	}{
		{"create_omitted", types.StringNull(), types.StringNull(), types.StringUnknown(), types.StringValue(""), true, false, false},
		{"sdk_empty", types.StringValue(""), types.StringNull(), types.StringValue(""), types.StringValue(""), false, false, false},
		{"raw_null", types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull(), false, false, false},
		{"unrelated_update", types.StringValue(""), types.StringNull(), types.StringUnknown(), types.StringValue(""), false, false, false},
		{"prefix_unchanged", types.StringValue("old-"), types.StringValue("old-"), types.StringValue("old-"), types.StringValue("old-"), false, false, false},
		{"prefix_changed", types.StringValue("old-"), types.StringValue("new-"), types.StringValue("new-"), types.StringValue("new-"), false, false, true},
		{"prefix_removed", types.StringValue("old-"), types.StringNull(), types.StringValue("old-"), types.StringValue(""), false, false, true},
		{"destroy", types.StringValue("old-"), types.StringNull(), types.StringNull(), types.StringNull(), false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := planmodifier.StringRequest{
				State: tfsdk.State{Raw: present}, Plan: tfsdk.Plan{Raw: present},
				StateValue: tc.prior, ConfigValue: tc.config, PlanValue: tc.planned,
			}
			if tc.create {
				req.State.Raw = absent
			}
			if tc.destroy {
				req.Plan.Raw = absent
			}
			resp := planmodifier.StringResponse{PlanValue: tc.planned}
			for _, modifier := range field.PlanModifiers {
				modifier.PlanModifyString(ctx, req, &resp)
				req.PlanValue = resp.PlanValue
			}
			if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(tc.want) || resp.RequiresReplace != tc.replace {
				t.Fatalf("plan=%s replacement=%t diagnostics=%v; want plan=%s replacement=%t",
					resp.PlanValue, resp.RequiresReplace, resp.Diagnostics, tc.want, tc.replace)
			}
		})
	}
}

// As in SDKv2, Update has no resourceVersion precondition: another client's write
// between Update's GET and PATCH must not fail the apply, and keys the plan did not
// touch must survive.
func TestServiceAccountInternalPatchAppliesOverConcurrentChanges(t *testing.T) {
	ctx := context.Background()
	current := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name: "account", Namespace: "ns", ResourceVersion: "100",
			Labels: map[string]string{"managed": "old", "controller": "keep"},
		},
		Secrets: []corev1.ObjectReference{{Name: "old-secret"}},
	}
	prior := ServiceAccountV1Model{
		Metadata: []common.NamespacedMetadataModel{{MetadataModel: common.MetadataModel{
			MetadataBase: common.MetadataBase{
				Labels:      types.MapValueMust(types.StringType, map[string]attr.Value{"managed": types.StringValue("old")}),
				Annotations: types.MapNull(types.StringType),
			},
		}}},
		ImagePullSecret:              types.SetNull(serviceAccountReferenceType),
		AutomountServiceAccountToken: types.BoolValue(true),
	}
	var diags diag.Diagnostics
	prior.Secret, diags = serviceAccountReferenceSet(ctx, []string{"old-secret"}, types.SetNull(serviceAccountReferenceType))
	if diags.HasError() {
		t.Fatal(diags)
	}
	plan := prior
	plan.Metadata = slices.Clone(prior.Metadata)
	plan.Metadata[0].Labels = types.MapNull(types.StringType)
	plan.Secret = types.SetValueMust(serviceAccountReferenceType, []attr.Value{})
	ops, diags := serviceAccountPatch(ctx, prior, plan, current)
	if diags.HasError() {
		t.Fatal(diags)
	}
	payload, err := ops.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	patch, err := jsonpatch.DecodePatch(payload)
	if err != nil {
		t.Fatal(err)
	}
	original, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := patch.Apply(original); err != nil {
		t.Fatalf("patch rejected the version it was built against: %s: %v", payload, err)
	}
	for _, op := range ops {
		if op.GetPath() == "/metadata/resourceVersion" {
			t.Fatalf("patch carries a resourceVersion precondition: %s", payload)
		}
	}
	concurrent := current.DeepCopy()
	concurrent.ResourceVersion = "101"
	concurrent.Labels["concurrent"] = "added"
	concurrent.Secrets = append(concurrent.Secrets, corev1.ObjectReference{Name: "added-concurrently"})
	changed, err := json.Marshal(concurrent)
	if err != nil {
		t.Fatal(err)
	}
	patched, err := patch.Apply(changed)
	if err != nil {
		t.Fatalf("concurrent write failed the patch: %s: %v", payload, err)
	}
	var got corev1.ServiceAccount
	if err := json.Unmarshal(patched, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"controller": "keep", "concurrent": "added"}
	if !reflect.DeepEqual(got.Labels, want) {
		t.Fatalf("labels %v, want %v (patch %s)", got.Labels, want, payload)
	}
}

func TestServiceAccountInternalAPIErrorNamesObject(t *testing.T) {
	for _, tc := range []struct {
		meta metav1.ObjectMeta
		want string
	}{
		{metav1.ObjectMeta{Namespace: "ns", Name: "account"}, `Failed to create ServiceAccount "ns/account": dial tcp: connection refused`},
		{metav1.ObjectMeta{Namespace: "ns", GenerateName: "prefix-"}, `Failed to create ServiceAccount "ns/prefix-<generated>": dial tcp: connection refused`},
	} {
		var diags diag.Diagnostics
		serviceAccountAPIError(&diags, "Error creating service account", "create", serviceAccountRef(tc.meta), fmt.Errorf("dial tcp: connection refused"))
		if len(diags) != 1 || diags[0].Summary() != "Error creating service account" || diags[0].Detail() != tc.want {
			t.Fatalf("diagnostic = %#v, want detail %q", diags, tc.want)
		}
	}
}
