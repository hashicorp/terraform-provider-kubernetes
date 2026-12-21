// Copyright IBM Corp. 2017, 2026

package certificatesv1_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	gversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/hashicorp/terraform-plugin-testing/echoprovider"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	client "k8s.io/client-go/kubernetes"
)

// NOTE this is a shim back to the SDKv2 so we don't have to duplicate
// the client initialization code.
func sdkv2providerMeta() func() any {
	p := kubernetes.Provider()
	p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil))
	return p.Meta
}

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": providerserver.NewProtocol6WithError(provider.New("test", sdkv2providerMeta())),
	"echo":       echoprovider.NewProviderServer(),
}

// testAccMuxProtoV6ProviderFactories serves the provider exactly as main.go does: SDKv2,
// manifest and framework behind one mux. Every resource test step uses it, so the same tests
// run whether kubernetes_certificate_signing_request_v1 is served by SDKv2 or the framework.
var testAccMuxProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

// testAccPreCheck fails fast when no cluster configuration is set, and checks the
// SDKv2 provider can be configured, as in the corev1 and rbacv1 packages.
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

// testAccCertificatesClient returns a clientset configured from the same environment the
// provider under test reads.
func testAccCertificatesClient() (*client.Clientset, error) {
	p := kubernetes.Provider()
	if diags := p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil)); diags.HasError() {
		return nil, fmt.Errorf("configuring Kubernetes provider: %v", diags)
	}
	return p.Meta().(kubernetes.KubeClientsets).MainClientset()
}

// skipIfNotRunningInKind mirrors the SDKv2 helper of the same name: the kind node's
// providerID has the "kind" scheme.
func skipIfNotRunningInKind(t *testing.T) {
	t.Helper()
	conn, err := testAccCertificatesClient()
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := conn.CoreV1().Nodes().List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Items) == 0 {
		t.Fatal("no nodes found in the cluster")
	}
	u, err := url.Parse(nodes.Items[0].Spec.ProviderID)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "kind" {
		t.Skip("The Kubernetes endpoint must come from Kind for this test to run - skipping")
	}
}

// skipIfNotRunningInEks mirrors the SDKv2 helper of the same name: EKS test clusters carry
// the aws-auth ConfigMap.
func skipIfNotRunningInEks(t *testing.T) {
	t.Helper()
	conn, err := testAccCertificatesClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.CoreV1().ConfigMaps("kube-system").Get(context.Background(), "aws-auth", metav1.GetOptions{}); err != nil {
		t.Skip("The Kubernetes endpoint must come from EKS for this test to run - skipping")
	}
	if os.Getenv("AWS_DEFAULT_REGION") == "" || os.Getenv("AWS_ACCESS_KEY_ID") == "" || os.Getenv("AWS_SECRET_ACCESS_KEY") == "" {
		t.Fatal("AWS_DEFAULT_REGION, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set for AWS tests")
	}
}

// skipIfClusterVersionLessThan mirrors the SDKv2 helper of the same name.
func skipIfClusterVersionLessThan(t *testing.T, vs string) {
	t.Helper()
	conn, err := testAccCertificatesClient()
	if err != nil {
		t.Fatal(err)
	}
	serverVersion, err := conn.ServerVersion()
	if err != nil {
		t.Fatal(err)
	}
	cv, err := gversion.NewVersion(serverVersion.String())
	if err != nil {
		t.Fatal(err)
	}
	if cv.LessThan(gversion.Must(gversion.NewVersion(vs))) {
		t.Skipf("This test does not run on cluster versions below %v", vs)
	}
}
