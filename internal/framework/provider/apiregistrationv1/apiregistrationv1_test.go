// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1_test

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
)

func sdkv2providerMeta() (func() any, error) {
	p := kubernetes.Provider()
	if diags := p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil)); diags.HasError() {
		return nil, fmt.Errorf("configuring Kubernetes provider: %v", diags)
	}
	return p.Meta, nil
}

// testAccMuxProtoV6ProviderFactories serves the full muxed provider, as released: the
// deprecated kubernetes_api_service alias stays on SDKv2, and a provider block in a test
// config (ignore_annotations, ignore_labels) reaches the SDKv2 meta the framework resource
// reads.
var testAccMuxProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

const (
	apiServiceV1Address = "kubernetes_api_service_v1.test"
	apiServiceAlias     = "kubernetes_api_service.test"
)

// uidPath is compared across steps with statecheck.CompareValue: the same uid means the
// APIService was not replaced.
var uidPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")

// importVerifyIgnore lists attributes import cannot be expected to reproduce. The
// aggregator's availability controller writes an APIService's status asynchronously after
// every change, which advances resource_version between apply and import.
var importVerifyIgnore = []string{"metadata.0.resource_version"}

// apiServiceSnapshot proves an APIService was not modified across steps. resource_version
// cannot: status writes by the availability controller advance it. Instead it records
// what Terraform manages on the live object (spec, labels and annotations) on its first
// check and fails if a later check sees different values.
type apiServiceSnapshot struct {
	recorded    bool
	spec        apiregv1.APIServiceSpec
	labels      map[string]string
	annotations map[string]string
}

func (s *apiServiceSnapshot) check(address string) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		rs, ok := state.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s not found in state", address)
		}
		meta, err := sdkv2providerMeta()
		if err != nil {
			return err
		}
		conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
		if err != nil {
			return err
		}
		obj, err := conn.ApiregistrationV1().APIServices().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !s.recorded {
			s.recorded, s.spec, s.labels, s.annotations = true, obj.Spec, obj.Labels, obj.Annotations
			return nil
		}
		if !reflect.DeepEqual(s.spec, obj.Spec) || !reflect.DeepEqual(s.labels, obj.Labels) || !reflect.DeepEqual(s.annotations, obj.Annotations) {
			return fmt.Errorf("API service %s was modified:\nbefore: spec=%#v labels=%v annotations=%v\nafter:  spec=%#v labels=%v annotations=%v",
				rs.Primary.ID, s.spec, s.labels, s.annotations, obj.Spec, obj.Labels, obj.Annotations)
		}
		return nil
	}
}

func testAccPreCheck(t *testing.T) {
	ctx := context.TODO()
	hasFileCfg := (os.Getenv("KUBE_CTX_AUTH_INFO") != "" && os.Getenv("KUBE_CTX_CLUSTER") != "") ||
		os.Getenv("KUBE_CTX") != "" ||
		os.Getenv("KUBE_CONFIG_PATH") != ""
	hasUserCredentials := os.Getenv("KUBE_USER") != "" && os.Getenv("KUBE_PASSWORD") != ""
	hasClientCert := os.Getenv("KUBE_CLIENT_CERT_DATA") != "" && os.Getenv("KUBE_CLIENT_KEY_DATA") != ""
	hasStaticCfg := (os.Getenv("KUBE_HOST") != "" &&
		os.Getenv("KUBE_CLUSTER_CA_CERT_DATA") != "") &&
		(hasUserCredentials || hasClientCert || os.Getenv("KUBE_TOKEN") != "")

	if !hasFileCfg && !hasStaticCfg && !hasUserCredentials {
		t.Fatalf("File config (KUBE_CTX_AUTH_INFO and KUBE_CTX_CLUSTER) or static configuration"+
			"(%s) or (%s) must be set for acceptance tests",
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_USER",
				"KUBE_PASSWORD",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_CLIENT_CERT_DATA",
				"KUBE_CLIENT_KEY_DATA",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
		)
	}

	diags := kubernetes.Provider().Configure(ctx, sdkv2.NewResourceConfigRaw(nil))
	if diags.HasError() {
		t.Fatal(diags[0].Summary)
	}
}

// testAccCheckAPIServiceV1Destroy matches both type names: upgrade and move tests start
// under SDKv2, and a failure before the framework step leaves state there.
func testAccCheckAPIServiceV1Destroy(s *terraform.State) error {
	meta, err := sdkv2providerMeta()
	if err != nil {
		return err
	}
	conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
	if err != nil {
		return err
	}

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_api_service_v1" && rs.Type != "kubernetes_api_service" {
			continue
		}
		_, err := conn.ApiregistrationV1().APIServices().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("API service still exists: %s", rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func testAccAPIServiceV1DeleteOutOfBand(name string) error {
	meta, err := sdkv2providerMeta()
	if err != nil {
		return err
	}
	conn, err := meta().(kubernetes.KubeClientsets).AggregatorClientset()
	if err != nil {
		return err
	}
	return conn.ApiregistrationV1().APIServices().Delete(context.Background(), name, metav1.DeleteOptions{})
}
