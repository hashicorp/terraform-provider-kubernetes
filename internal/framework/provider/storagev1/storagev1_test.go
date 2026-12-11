// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"context"
	"fmt"
	"testing"

	gversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	k8sclient "k8s.io/client-go/kubernetes"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func sdkv2providerMeta() func() any {
	p := kubernetes.Provider()
	p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil))
	return p.Meta
}

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": providerserver.NewProtocol6WithError(provider.New("test", sdkv2providerMeta())),
}

// testAccMuxProtoV6ProviderFactories serves the full muxed provider, so a provider block in
// the test config (ignore_annotations, ignore_labels) reaches the SDKv2 meta the framework
// resource reads. The factory above configures that meta from the environment only.
var testAccMuxProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

const storageClassV1Address = "kubernetes_storage_class_v1.test"

// State paths compared across steps with statecheck.CompareValue: the same uid means the
// object was not replaced, and the same resource_version means it was not modified. It does
// not show that no request was sent: a PATCH that changes nothing leaves resource_version as
// it was.
var (
	uidPath             = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	resourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")
)

// testAccClientset returns a client configured the same way as the provider under test,
// for checking the live object independently of Terraform state.
func testAccClientset() (*k8sclient.Clientset, error) {
	p := kubernetes.Provider()
	if diags := p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil)); diags.HasError() {
		return nil, fmt.Errorf("configuring Kubernetes provider: %v", diags)
	}
	return p.Meta().(kubernetes.KubeClientsets).MainClientset()
}

// testAccClusterVersionAtLeast reports whether the test cluster runs at least version.
func testAccClusterVersionAtLeast(t *testing.T, version string) bool {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	serverVersion, err := conn.ServerVersion()
	if err != nil {
		t.Fatal(err)
	}
	clusterVersion, err := gversion.NewVersion(serverVersion.GitVersion)
	if err != nil {
		t.Fatal(err)
	}
	return clusterVersion.GreaterThanOrEqual(gversion.Must(gversion.NewVersion(version)))
}
