// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/kubetest"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	deviceClassAddress   = "kubernetes_device_class_v1.test"
	claimAddress         = "kubernetes_resource_claim_v1.test"
	claimTemplateAddress = "kubernetes_resource_claim_template_v1.test"
)

var (
	uidPath   = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("uid")
	emptyPlan = []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
)

// testCase runs steps where resource.k8s.io/v1 is served, from Kubernetes 1.34.
func testCase(t *testing.T, steps ...resource.TestStep) resource.TestCase {
	return resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionLessThan(t, "1.34.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps:                    steps,
	}
}

// changed applies config, expecting action for the resource and no further
// change once applied.
func changed(address, config string, action plancheck.ResourceActionType, checks ...statecheck.StateCheck) resource.TestStep {
	return resource.TestStep{
		Config: config, ConfigStateChecks: checks,
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)},
			PostApplyPostRefresh: emptyPlan,
		},
	}
}

func testAccCheckDestroy(state *terraform.State) error {
	conn, err := kubetest.Clientset()
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, rs := range state.RootModule().Resources {
		namespace, name, _ := strings.Cut(rs.Primary.ID, "/")
		switch rs.Type {
		case "kubernetes_device_class_v1":
			_, err = conn.ResourceV1().DeviceClasses().Get(ctx, rs.Primary.ID, metav1.GetOptions{})
		case "kubernetes_resource_claim_v1":
			_, err = conn.ResourceV1().ResourceClaims(namespace).Get(ctx, name, metav1.GetOptions{})
		case "kubernetes_resource_claim_template_v1":
			_, err = conn.ResourceV1().ResourceClaimTemplates(namespace).Get(ctx, name, metav1.GetOptions{})
		default:
			continue
		}
		if err == nil {
			return fmt.Errorf("%s %s still exists", rs.Type, rs.Primary.ID)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// TestResourceV1MuxRegistration needs no cluster. It checks that the muxed
// provider serves the types of this package without schema errors.
func TestResourceV1MuxRegistration(t *testing.T) {
	ctx := context.Background()
	server, err := mux.MuxServer(ctx, "test")
	require.NoError(t, err)
	response, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	require.NoError(t, err)
	for _, diagnostic := range response.Diagnostics {
		require.NotEqual(t, tfprotov6.DiagnosticSeverityError, diagnostic.Severity, diagnostic.Detail)
	}
	require.Contains(t, response.ResourceSchemas, "kubernetes_device_class_v1")
	require.Contains(t, response.ResourceSchemas, "kubernetes_resource_claim_v1")
	require.Contains(t, response.ResourceSchemas, "kubernetes_resource_claim_template_v1")
}

// TestAccResourceV1_notServed runs only on clusters that do not serve
// resource.k8s.io/v1, which must refuse the resource with an error saying so.
func TestAccResourceV1_notServed(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			kubetest.PreCheck(t)
			kubetest.SkipIfClusterVersionAtLeast(t, "1.34.0")
		},
		ProtoV6ProviderFactories: kubetest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      claimClassConfig(acctest.RandomWithPrefix("tf-acc-dra-unserved")),
			ExpectError: regexp.MustCompile(`does\s+not\s+serve\s+resource\.k8s\.io/v1\s+deviceclasses`),
		}},
	})
}

// TestAccResourceV1_identity checks the identity of each resource and imports
// each one by it.
func TestAccResourceV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-dra-identity")
	config := resourceClaimConfig(name, "identity", 1) + resourceClaimTemplateResource(name, "identity", "worker")
	identity := func(address, kind string, namespaced bool) statecheck.StateCheck {
		want := map[string]knownvalue.Check{
			"api_version": knownvalue.StringExact("resource.k8s.io/v1"), "kind": knownvalue.StringExact(kind), "name": knownvalue.StringExact(name),
		}
		if namespaced {
			want["namespace"] = knownvalue.StringExact("default")
		}
		return statecheck.ExpectIdentity(address, want)
	}
	byIdentity := func(address string) resource.TestStep {
		return resource.TestStep{ResourceName: address, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity}
	}
	steps := testCase(t,
		resource.TestStep{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			identity(deviceClassAddress, "DeviceClass", false),
			identity(claimAddress, "ResourceClaim", true),
			identity(claimTemplateAddress, "ResourceClaimTemplate", true),
		}},
		byIdentity(deviceClassAddress), byIdentity(claimAddress), byIdentity(claimTemplateAddress),
	)
	steps.TerraformVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)}
	resource.ParallelTest(t, steps)
}
