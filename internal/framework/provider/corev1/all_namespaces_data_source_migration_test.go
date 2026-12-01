// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccKubernetesDataSourceAllNamespaces_MigrateFromSDKv2(t *testing.T) {
	//  The data source lists every namespace in the cluster, and acceptance tests in other packages
	//  (gatewaynetworkingv1, appsv1, ...) create and delete namespaces concurrently: `go test ./...` runs
	//  packages in parallel against the same cluster, so resource.Test only isolates this test from its
	//  own package. The config therefore only compares the built-in namespaces, which no test creates or
	//  deletes; the id (a hash of every namespace) is covered by TestAccKubernetesDataSourceAllNamespaces_idIsStable.
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				// Step 1: establish state with the last published SDKv2 provider.
				ExternalProviders: map[string]resource.ExternalProvider{
					"kubernetes": {
						VersionConstraint: "3.2.1",
						Source:            "hashicorp/kubernetes",
					},
				},
				Config: testAllNamespacesMigrationConfig(),
			},
			{
				// Step 2: switch to the local framework implementation and
				// verify no planned changes are produced.
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAllNamespacesMigrationConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

func testAllNamespacesMigrationConfig() string {
	return `
data "kubernetes_all_namespaces" "test" {}

resource "terraform_data" "test" {
  input = [
    for ns in data.kubernetes_all_namespaces.test.namespaces : ns
    if contains(["default", "kube-node-lease", "kube-public", "kube-system"], ns)
  ]
}
`
}
