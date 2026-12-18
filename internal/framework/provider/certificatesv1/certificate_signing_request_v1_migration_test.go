// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

// 3.6.0 is the last release that serves this resource through SDKv2.
const certificateSigningRequestV1SDKv2Version = "3.6.0"

func testAccCertificateSigningRequestV1SDKv2Provider() map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {VersionConstraint: certificateSigningRequestV1SDKv2Version, Source: "hashicorp/kubernetes"},
	}
}

// testAccCertificateSigningRequestV1Migration creates the resource with the released SDKv2
// provider, plans the same configuration with this provider, then applies it.
//
// action is the expected plan. Most SDKv2 state plans a one-time in-place update that
// changes only state: SDKv2 stored "" for an omitted generate_name, 0 for an omitted
// expiration_seconds and null for {} maps, where this provider stores null and {}. The
// update must apply without issuing a new certificate, and the next plan must be empty.
//
// Every plan skips refresh, so the first one compares the configuration with the upgraded
// SDKv2 state itself. Read changes nothing for an issued certificate, so a refreshing plan
// is the same.
func testAccCertificateSigningRequestV1Migration(t *testing.T, config string, action plancheck.ResourceActionType) {
	t.Helper()

	sameID := statecheck.CompareValue(compare.ValuesSame())
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())
	expectAction := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, action),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccCertificateSigningRequestV1PreCheck(t) },
		CheckDestroy: testAccCheckCertificateSigningRequestV1Destroy,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            config,
				Check:             testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       action == plancheck.ResourceActionUpdate,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh:  expectAction,
					PostApplyPostRefresh: expectAction,
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             expectAction,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

func TestAccMigrateCertificateSigningRequestV1_minimal(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_minimal(name)
	testAccCertificateSigningRequestV1Migration(t, config, plancheck.ResourceActionUpdate)
}

func TestAccMigrateCertificateSigningRequestV1_completeName(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_completeName(name, "4m")
	testAccCertificateSigningRequestV1Migration(t, config, plancheck.ResourceActionUpdate)
}

// Every attribute set and generate_name used: nothing to normalise, so no change.
func TestAccMigrateCertificateSigningRequestV1_completeGenerateName(t *testing.T) {
	generateName := testAccCertificateSigningRequestV1Name() + "-"
	config := testAccCertificateSigningRequestV1Config_completeGenerateName(generateName, "4m")
	testAccCertificateSigningRequestV1Migration(t, config, plancheck.ResourceActionNoop)
}

func TestAccMigrateCertificateSigningRequestV1_emptyMaps(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_emptyMaps(name)
	testAccCertificateSigningRequestV1Migration(t, config, plancheck.ResourceActionUpdate)
}

// A second signer and request with auto_approve = false: kind's controller approves the
// kubelet client CSR itself.
func TestAccMigrateCertificateSigningRequestV1_nodeClient(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_nodeClient(name)
	testAccCertificateSigningRequestV1Migration(t, config, plancheck.ResourceActionUpdate)
}

// A label change on SDKv2 state replaces, like any label change.
func TestAccMigrateCertificateSigningRequestV1_changesAfterUpgrade(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_labels(name, "mig")
	configChanged := testAccCertificateSigningRequestV1Config_labels(name, "mig2")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccCertificateSigningRequestV1PreCheck(t) },
		CheckDestroy: testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            config,
				Check:             testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.app", "mig2"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// SDKv2 planned no change when timeouts.create changed, so state written by it can hold a
// stale value. Step 2 builds that state with the released provider; the upgrade then
// plans an in-place update that stores the configured value and keeps the certificate.
func TestAccMigrateCertificateSigningRequestV1_staleTimeouts(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_completeName(name, "4m")
	configChanged := testAccCertificateSigningRequestV1Config_completeName(name, "3m")
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccCertificateSigningRequestV1PreCheck(t) },
		CheckDestroy: testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            config,
				Check:             testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "4m"),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "3m"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// As _staleTimeouts, with the timeouts block removed instead of changed.
func TestAccMigrateCertificateSigningRequestV1_staleTimeoutsRemoved(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_completeName(name, "4m")
	configRemoved := testAccCertificateSigningRequestV1Config_completeNameNoTimeouts(name)
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { testAccCertificateSigningRequestV1PreCheck(t) },
		CheckDestroy: testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            config,
				Check:             testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				ExternalProviders: testAccCertificateSigningRequestV1SDKv2Provider(),
				Config:            configRemoved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "4m"),
			},
			{
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				Config:                   configRemoved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckNoResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

func testAccCertificateSigningRequestV1Config_nodeClient(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  auto_approve = false
  spec {
    expiration_seconds = 86400
    request            = %q
    signer_name        = "kubernetes.io/kube-apiserver-client-kubelet"
    usages             = ["digital signature", "client auth"]
  }
}
`, name, certificateSigningRequestV1RequestNode)
}
