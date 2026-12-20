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
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// The controller-generated token reference survives an update of the managed secrets. Token
// Secrets are generated only on Kubernetes before 1.24, which the acceptance cluster is not,
// so an acceptance test cannot produce one.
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

// Adoption with secret and image_pull_secret omitted leaves the account's references alone.
// TestAccKubernetesDefaultServiceAccountV1_adoptKeepsImagePullSecrets covers the outcome on
// a cluster; this also covers secret, whose live references the cluster cannot pre-seed
// with a controller token after 1.24.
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

// Pure helper table: empty reference lists keep the null or empty presence of prior state, in
// Read and in MoveState.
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

// A recorded legacy token stays out of the managed secrets. Legacy tokens exist only on
// Kubernetes before 1.24, so an acceptance test cannot produce one.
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

// Import discovers a legacy token without exposing it as a managed secret, on a server before
// and after 1.24. The fake API server stands in for a pre-1.24 cluster, which acceptance tests
// do not have.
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

// Transport errors carry no object name, so the diagnostic adds it. A healthy cluster does not
// refuse connections, so an acceptance test cannot produce such an error.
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
