// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"testing"

	gversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
)

func sdkv2providerMeta() func() any {
	p := kubernetes.Provider()
	p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil))
	return p.Meta
}

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){

	"kubernetes": providerserver.NewProtocol6WithError(provider.New("test", sdkv2providerMeta())),
}

var testAccMuxProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

// skipIfClusterVersionLessThan skips t on a cluster older than minVersion, for API values that
// a Kubernetes release added. Call it after testAccPreCheck.
func skipIfClusterVersionLessThan(t *testing.T, minVersion string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatalf("getting a client: %v", err)
	}
	info, err := conn.ServerVersion()
	if err != nil {
		t.Fatalf("getting the cluster version: %v", err)
	}
	cluster, err := gversion.NewVersion(info.GitVersion)
	if err != nil {
		t.Fatalf("parsing the cluster version %q: %v", info.GitVersion, err)
	}
	if cluster.Core().LessThan(gversion.Must(gversion.NewVersion(minVersion))) {
		t.Skipf("needs Kubernetes %s or later, the cluster runs %s", minVersion, info.GitVersion)
	}
}
