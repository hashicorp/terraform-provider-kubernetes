// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1_test

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	certificatesv1api "k8s.io/api/certificates/v1"
	corev1api "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// How kubernetes_certificate_signing_request_v1 behaves:
//
//   - Create posts the CSR, approves it unless auto_approve = false, waits for the
//     certificate, stores it in `certificate`, and deletes the CSR. No live object remains,
//     so "not replaced" is shown by an unchanged certificate, not by a uid.
//   - Read and Delete touch nothing for a completed resource; import recovers only id. Read
//     removes the incomplete state a failed create leaves behind (empty certificate).
//   - Every argument except timeouts forces replacement, including labels and annotations.
//   - A timeouts-only change, and adding or removing an empty labels or annotations map, is
//     an in-place update that changes only state.

const certificateSigningRequestV1ResourceName = "kubernetes_certificate_signing_request_v1.test"

var (
	certificateSigningRequestV1IDPath          = tfjsonpath.New("id")
	certificateSigningRequestV1CertificatePath = tfjsonpath.New("certificate")
)

// certificateSigningRequestV1RequestAdmin is the request used by the SDKv2 acceptance
// tests (CN=admin, O=example cluster).
const certificateSigningRequestV1RequestAdmin = `-----BEGIN CERTIFICATE REQUEST-----
MIHSMIGBAgEAMCoxGDAWBgNVBAoTD2V4YW1wbGUgY2x1c3RlcjEOMAwGA1UEAxMF
YWRtaW4wTjAQBgcqhkjOPQIBBgUrgQQAIQM6AASSG8S2+hQvfMq5ucngPCzK0m0C
ImigHcF787djpF2QDbz3oQ3QsM/I7ftdjB/HHlG2a5YpqjzT0KAAMAoGCCqGSM49
BAMCA0AAMD0CHQDErNLjX86BVfOsYh/A4zmjmGknZpc2u6/coTHqAhxcR41hEU1I
DpNPvh30e0Js8/DYn2YUfu/pQU19
-----END CERTIFICATE REQUEST-----
`

// certificateSigningRequestV1RequestSecond is a second request (P-256, CN=mig-second).
const certificateSigningRequestV1RequestSecond = `-----BEGIN CERTIFICATE REQUEST-----
MIHrMIGRAgEAMC8xGDAWBgNVBAoMD2V4YW1wbGUgY2x1c3RlcjETMBEGA1UEAwwK
bWlnLXNlY29uZDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABEiwS+JSOZiEma4m
g39ZoE9Hm+jBMJbWjdFY1mKF8OL7d1rE2iqd6wXKeZ2izjbiCxn8YWjrp7ukI7eQ
EGge+2egADAKBggqhkjOPQQDAgNJADBGAiEAiyKCBXzIuy4CrYwutv9d5h9NhvSv
xQ/dgQBEJkAdc+MCIQCocxwXQlVT+g5v7AJrkYVlFHHSKYKST05RWpxTlsOR2g==
-----END CERTIFICATE REQUEST-----
`

// certificateSigningRequestV1RequestNode is a node client request (O=system:nodes,
// CN=system:node:mig-fake-node), valid for both kube-apiserver-client and
// kube-apiserver-client-kubelet. kind's kube-controller-manager approves it itself under
// the kubelet signer, so configurations using that signer set auto_approve = false.
const certificateSigningRequestV1RequestNode = `-----BEGIN CERTIFICATE REQUEST-----
MIH3MIGdAgEAMDsxFTATBgNVBAoMDHN5c3RlbTpub2RlczEiMCAGA1UEAwwZc3lz
dGVtOm5vZGU6bWlnLWZha2Utbm9kZTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IA
BPVMRCtQDi0v/7eb5j7+AMiK0IMWs2qDCDQTAOV+t0kZ68pybeRwwPduYpRUHChV
Llxccd5pSp3dN687QD1HR36gADAKBggqhkjOPQQDAgNJADBGAiEA7rlDVN5Y+5Xj
I22Fi9UzS4LMODdSlbs6/DabpkVfB54CIQD5b0evoq4p1oBS25ibgR1EQqRFMNrD
7PndY7FA70P4eA==
-----END CERTIFICATE REQUEST-----
`

func testAccCertificateSigningRequestV1Name() string {
	return fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

// testAccCertificateSigningRequestV1PreCheck is the SDKv2 tests' PreCheck: the kind signer
// is what issues the certificates these configurations request.
func testAccCertificateSigningRequestV1PreCheck(t *testing.T) {
	testAccPreCheck(t)
	skipIfClusterVersionLessThan(t, "1.22.0")
	skipIfNotRunningInKind(t)
}

// Port of SDKv2's TestAccKubernetesCertificateSigningRequestV1_basic, plus import. SDKv2's
// importer is a passthrough and Read is a no-op, so import recovers only the id and
// ImportStateVerify cannot apply.
func TestAccKubernetesCertificateSigningRequestV1_basic(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	signerName := "kubernetes.io/kube-apiserver-client"
	usage := "client auth"
	config := testAccCertificateSigningRequestV1Config_basic(name, signerName, usage)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttrSet(certificateSigningRequestV1ResourceName, "certificate"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.signer_name", signerName),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.0", usage),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.expiration_seconds", "604800"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath, knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, tfjsonpath.New("auto_approve"), knownvalue.Bool(true)),
				},
			},
			{
				ResourceName:  certificateSigningRequestV1ResourceName,
				ImportState:   true,
				ImportStateId: name,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported instance, got %d", len(states))
					}
					if states[0].ID != name {
						return fmt.Errorf("imported id = %q, want %q", states[0].ID, name)
					}
					// The CSR no longer exists, so nothing but the id can be recovered.
					for _, attr := range []string{"certificate", "metadata.0.name", "spec.0.request", "spec.0.signer_name"} {
						if v := states[0].Attributes[attr]; v != "" {
							return fmt.Errorf("imported %s = %q, want it unset", attr, v)
						}
					}
					return nil
				},
			},
		},
	})
}

// An import block recovers only the id (the CSR no longer exists), so, as in SDKv2, it plans
// a replacement rather than a no-op.
func TestAccKubernetesCertificateSigningRequestV1_importBlock(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_minimal(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
			},
			{
				ResourceName:       certificateSigningRequestV1ResourceName,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithID,
				ImportStateId:      name,
				ExpectNonEmptyPlan: true,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
		},
	})
}

// Port of SDKv2's TestAccKubernetesCertificateSigningRequestV1_generateName, then a label
// change and a new prefix, which replace even though metadata.name is never set.
func TestAccKubernetesCertificateSigningRequestV1_generateName(t *testing.T) {
	generateName := testAccCertificateSigningRequestV1Name() + "-"
	otherGenerateName := testAccCertificateSigningRequestV1Name() + "-"
	config := testAccCertificateSigningRequestV1Config_generateName(generateName)
	configLabels := testAccCertificateSigningRequestV1Config_generateNameLabels(generateName)
	configOther := testAccCertificateSigningRequestV1Config_generateName(otherGenerateName)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttrSet(certificateSigningRequestV1ResourceName, "certificate"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath,
						knownvalue.StringRegexp(regexp.MustCompile("^"+regexp.QuoteMeta(generateName)+"[a-z0-9]+$"))),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configLabels,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configOther,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath,
						knownvalue.StringRegexp(regexp.MustCompile("^"+regexp.QuoteMeta(otherGenerateName)+"[a-z0-9]+$"))),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Port of SDKv2's TestAccKubernetesCertificateSigningRequestV1_awsBasic. Runs only on EKS.
func TestAccKubernetesCertificateSigningRequestV1_awsBasic(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	// More information about the signer name:
	// - https://docs.aws.amazon.com/eks/latest/userguide/cert-signing.html
	// - https://github.com/aws/containers-roadmap/issues/1604
	signerName := "beta.eks.amazonaws.com/app-serving"
	usage := "digital signature"
	config := testAccCertificateSigningRequestV1Config_basic(name, signerName, usage)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			skipIfClusterVersionLessThan(t, "1.22.0")
			skipIfNotRunningInEks(t)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttrSet(certificateSigningRequestV1ResourceName, "certificate"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.signer_name", signerName),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.0", usage),
				),
			},
		},
	})
}

// Every argument with metadata.name, then the only in-place updates: timeouts.create
// changed, then the timeouts block removed. Both change only state and keep the certificate.
func TestAccKubernetesCertificateSigningRequestV1_completeName(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_completeName(name, "4m")
	configTimeoutsChanged := testAccCertificateSigningRequestV1Config_completeName(name, "3m")
	configTimeoutsRemoved := testAccCertificateSigningRequestV1Config_completeNameNoTimeouts(name)
	sameID := statecheck.CompareValue(compare.ValuesSame())
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					testAccCheckCertificateSigningRequestV1Lifetime(604800),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.%", "2"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.tier", "auth"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.%", "2"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.example.com/owner", "team-a"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.note", "first"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "auto_approve", "true"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.expiration_seconds", "604800"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.request", certificateSigningRequestV1RequestAdmin),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.signer_name", "kubernetes.io/kube-apiserver-client"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.#", "2"),
					resource.TestCheckTypeSetElemAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.*", "client auth"),
					resource.TestCheckTypeSetElemAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.*", "digital signature"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "4m"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath, knownvalue.StringExact(name)),
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configTimeoutsChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath, knownvalue.StringExact(name)),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "3m"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configTimeoutsRemoved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, tfjsonpath.New("timeouts"), knownvalue.Null()),
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Every argument with metadata.generate_name, then a timeouts-only update: the generated
// name in id must stay known in the plan and the certificate must be kept.
func TestAccKubernetesCertificateSigningRequestV1_completeGenerateName(t *testing.T) {
	generateName := testAccCertificateSigningRequestV1Name() + "-"
	config := testAccCertificateSigningRequestV1Config_completeGenerateName(generateName, "4m")
	configTimeoutsChanged := testAccCertificateSigningRequestV1Config_completeGenerateName(generateName, "3m")
	sameID := statecheck.CompareValue(compare.ValuesSame())
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.generate_name", generateName),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.app", "mig"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.note", "first"),
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "4m"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath,
						knownvalue.StringRegexp(regexp.MustCompile("^"+regexp.QuoteMeta(generateName)+"[a-z0-9]+$"))),
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configTimeoutsChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath,
							knownvalue.StringRegexp(regexp.MustCompile("^"+regexp.QuoteMeta(generateName)+"[a-z0-9]+$"))),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "timeouts.create", "3m"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Adding or removing empty labels and annotations maps changes only state: nothing is
// sent to Kubernetes and the certificate is kept.
func TestAccKubernetesCertificateSigningRequestV1_emptyMaps(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configEmptyMaps := testAccCertificateSigningRequestV1Config_emptyMaps(name)
	configNoMaps := testAccCertificateSigningRequestV1Config_minimal(name)
	labelsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels")
	annotationsPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("annotations")
	sameCertificate := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configEmptyMaps,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, labelsPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, annotationsPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configNoMaps,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, labelsPath, knownvalue.Null()),
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, annotationsPath, knownvalue.Null()),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configEmptyMaps,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, labelsPath, knownvalue.MapExact(map[string]knownvalue.Check{})),
					sameCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Adding a label, then changing its value, replaces: earlier provider versions planned an
// in-place update that always failed with "doesn't support update".
func TestAccKubernetesCertificateSigningRequestV1_forceNewLabels(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configNoLabels := testAccCertificateSigningRequestV1Config_minimal(name)
	config := testAccCertificateSigningRequestV1Config_labels(name, "mig")
	configChanged := testAccCertificateSigningRequestV1Config_labels(name, "mig2")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configNoLabels,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.labels.app", "mig"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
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

// Adding an annotation, then changing its value, replaces, as for labels.
func TestAccKubernetesCertificateSigningRequestV1_forceNewAnnotations(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configNoAnnotations := testAccCertificateSigningRequestV1Config_minimal(name)
	config := testAccCertificateSigningRequestV1Config_annotations(name, "first")
	configChanged := testAccCertificateSigningRequestV1Config_annotations(name, "second")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configNoAnnotations,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.example.com/note", "first"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.annotations.example.com/note", "second"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Adding a label whose value is unknown at plan time (another resource's output) must
// replace: an in-place update would fail at apply.
func TestAccKubernetesCertificateSigningRequestV1_labelUnknownAtPlan(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_minimal(name)
	configLabel := testAccCertificateSigningRequestV1Config_labelFromResource(name, "mig")
	labelPath := tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("labels").AtMapKey("app")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_4_0)},
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configLabel,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(certificateSigningRequestV1ResourceName, labelPath),
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, labelPath, knownvalue.StringExact("mig")),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

func TestAccKubernetesCertificateSigningRequestV1_forceNewName(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	newName := name + "-b"
	config := testAccCertificateSigningRequestV1Config_minimal(name)
	configRenamed := testAccCertificateSigningRequestV1Config_minimal(newName)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configRenamed,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "metadata.0.name", newName),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1IDPath, knownvalue.StringExact(newName)),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

func TestAccKubernetesCertificateSigningRequestV1_forceNewRequest(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_minimal(name)
	configSecondRequest := testAccCertificateSigningRequestV1Config_secondRequest(name)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configSecondRequest,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.request", certificateSigningRequestV1RequestSecond),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// request is often another resource's output (for example tls_cert_request), so it is
// unknown at plan time when that resource changes. The plan must replace, not update.
func TestAccKubernetesCertificateSigningRequestV1_requestUnknownAtPlan(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_requestFromResource(name, certificateSigningRequestV1RequestAdmin)
	configChanged := testAccCertificateSigningRequestV1Config_requestFromResource(name, certificateSigningRequestV1RequestSecond)
	requestPath := tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("request")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_4_0)},
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configChanged,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(certificateSigningRequestV1ResourceName, requestPath),
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, requestPath, knownvalue.StringExact(certificateSigningRequestV1RequestSecond)),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// signer_name changes from kube-apiserver-client to kube-apiserver-client-kubelet with
// auto_approve = false in both steps, so only the signer changes. Step 1 is approved by
// the test (as a custom approver would); kind's controller approves step 2 itself.
func TestAccKubernetesCertificateSigningRequestV1_forceNewSignerName(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_nodeRequest(name, "kubernetes.io/kube-apiserver-client")
	configKubeletSigner := testAccCertificateSigningRequestV1Config_nodeRequest(name, "kubernetes.io/kube-apiserver-client-kubelet")
	approve, checkApprovedByTest := testAccCertificateSigningRequestV1ApproveWhenPending(t, name)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: approve,
				Config:    config,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					// auto_approve = false: the provider must not have approved it itself.
					checkApprovedByTest,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.signer_name", "kubernetes.io/kube-apiserver-client"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configKubeletSigner,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.signer_name", "kubernetes.io/kube-apiserver-client-kubelet"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// Adding a usage replaces; the same usages in another order plan no change.
func TestAccKubernetesCertificateSigningRequestV1_forceNewUsages(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_minimal(name)
	configTwoUsages := testAccCertificateSigningRequestV1Config_twoUsages(name, "client auth", "digital signature")
	configReordered := testAccCertificateSigningRequestV1Config_twoUsages(name, "digital signature", "client auth")
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configTwoUsages,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					resource.TestCheckResourceAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.#", "2"),
					resource.TestCheckTypeSetElemAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.*", "client auth"),
					resource.TestCheckTypeSetElemAttr(certificateSigningRequestV1ResourceName, "spec.0.usages.*", "digital signature"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configReordered,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// expiration_seconds replaces when changed or removed, and reaches the API: the issued
// certificate is valid for the requested time.
func TestAccKubernetesCertificateSigningRequestV1_forceNewExpirationSeconds(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configOneWeek := testAccCertificateSigningRequestV1Config_expirationSeconds(name, 604800)
	configOneDay := testAccCertificateSigningRequestV1Config_expirationSeconds(name, 86400)
	configRemoved := testAccCertificateSigningRequestV1Config_minimal(name)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configOneWeek,
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					testAccCheckCertificateSigningRequestV1Lifetime(604800),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configOneDay,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					testAccCheckCertificateSigningRequestV1Lifetime(86400),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configRemoved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName,
						tfjsonpath.New("spec").AtSliceIndex(0).AtMapKey("expiration_seconds"), knownvalue.Null()),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// auto_approve true -> false replaces, and the new CSR must not be approved by the
// provider: the test approves it, as a custom approver would, and checks it was the one
// that did. Removing auto_approve = false (back to the default true) replaces again.
func TestAccKubernetesCertificateSigningRequestV1_forceNewAutoApprove(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configApprove := testAccCertificateSigningRequestV1Config_autoApprove(name, true)
	configNoApprove := testAccCertificateSigningRequestV1Config_autoApprove(name, false)
	configDefault := testAccCertificateSigningRequestV1Config_minimal(name)
	approve, checkApprovedByTest := testAccCertificateSigningRequestV1ApproveWhenPending(t, name)
	newCertificate := statecheck.CompareValue(compare.ValuesDiffer())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configApprove,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				PreConfig: approve,
				Config:    configNoApprove,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckCertificateSigningRequestV1Valid,
					checkApprovedByTest,
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, tfjsonpath.New("auto_approve"), knownvalue.Bool(false)),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
			{
				Config: configDefault,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, tfjsonpath.New("auto_approve"), knownvalue.Bool(true)),
					newCertificate.AddStateValue(certificateSigningRequestV1ResourceName, certificateSigningRequestV1CertificatePath),
				},
			},
		},
	})
}

// auto_approve unset (default true) -> explicit true -> unset plans no change.
func TestAccKubernetesCertificateSigningRequestV1_autoApproveDefault(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	configDefault := testAccCertificateSigningRequestV1Config_minimal(name)
	configExplicit := testAccCertificateSigningRequestV1Config_autoApprove(name, true)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config: configDefault,
				Check:  testAccCheckCertificateSigningRequestV1Valid,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(certificateSigningRequestV1ResourceName, tfjsonpath.New("auto_approve"), knownvalue.Bool(true)),
				},
			},
			{
				Config: configExplicit,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: configDefault,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Nobody approves the CSR, so create fails once timeouts.create passes. The failed create
// leaves incomplete (tainted) state, which the next refresh removes.
//
// The configured create = "20s" must be the timeout actually used: the failing apply must
// take at least 20s (the wait ran for the configured time) and well under the 5-minute
// default (a provider ignoring timeouts.create would wait 5 minutes before failing).
func TestAccKubernetesCertificateSigningRequestV1_createTimeoutUnapproved(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_unapproved(name)

	const (
		configuredCreateTimeout = 20 * time.Second
		// Far below the 5-minute default, with room for Terraform's own plan and apply
		// overhead on a loaded machine.
		maxElapsed = 2 * time.Minute
	)
	var started time.Time

	// Step 2 checks that the provider deleted the pending CSR. This cleanup is a safety net
	// for when that check fails. It is registered from step 1's PreConfig so that a skipped
	// run (no TF_ACC) never builds a client.
	registerCleanup := func() {
		t.Cleanup(func() {
			conn, err := testAccCertificatesClient()
			if err != nil {
				t.Logf("cleanup: %v", err)
				return
			}
			err = conn.CertificatesV1().CertificateSigningRequests().Delete(context.Background(), name, metav1.DeleteOptions{})
			if err != nil && !apierrors.IsNotFound(err) {
				t.Logf("cleanup: deleting CertificateSigningRequest %q: %v", name, err)
			}
		})
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					registerCleanup()
					started = time.Now()
				},
				Config:      config,
				ExpectError: regexp.MustCompile(`Waiting for certificate to be issued`),
			},
			{
				// Runs right after the failed apply of the previous step.
				PreConfig: func() {
					elapsed := time.Since(started)
					if elapsed < configuredCreateTimeout {
						t.Errorf("create failed after %s, before the configured timeouts.create of %s ran out", elapsed, configuredCreateTimeout)
					}
					if elapsed > maxElapsed {
						t.Errorf("create failed after %s; with timeouts.create = %q it must fail well before %s "+
							"(was the 5-minute default used instead of the configured timeout?)", elapsed, configuredCreateTimeout, maxElapsed)
					}
					testAccCertificateSigningRequestV1CheckDeleted(t, name)
				},
				Config:   config,
				PlanOnly: true,
				// The incomplete state from the failed create is removed on refresh, so the
				// same configuration plans a create.
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// Configuration errors reported at plan time. Each configuration fails validation before
// anything reaches Kubernetes, so the request needs no real certificate request.
func TestAccKubernetesCertificateSigningRequestV1_validation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
		error  string
	}{
		{"invalidName", testAccCertificateSigningRequestV1Config_invalidName, `a lowercase RFC 1123 subdomain must consist of`},
		{"invalidGenerateName", testAccCertificateSigningRequestV1Config_invalidGenerateName, `a\s+lowercase\s+RFC\s+1123\s+label\s+must\s+consist\s+of`},
		{"nameWithGenerateName", testAccCertificateSigningRequestV1Config_nameWithGenerateName, `(conflicts with metadata\.0\.(generate_name|name)|cannot be specified when)`},
		{"invalidLabelKey", testAccCertificateSigningRequestV1Config_invalidLabelKey, `name\s+part\s+must\s+consist\s+of\s+alphanumeric\s+characters`},
		{"invalidLabelValue", testAccCertificateSigningRequestV1Config_invalidLabelValue, `a\s+valid\s+label\s+must\s+be\s+an\s+empty\s+string\s+or\s+consist\s+of\s+alphanumeric\s+characters`},
		{"invalidAnnotationKey", testAccCertificateSigningRequestV1Config_invalidAnnotationKey, `name\s+part\s+must\s+consist\s+of\s+alphanumeric\s+characters`},
		{"missingMetadataBlock", testAccCertificateSigningRequestV1Config_missingMetadata, `(Insufficient metadata blocks|Block metadata must have a configuration value)`},
		{"twoMetadataBlocks", testAccCertificateSigningRequestV1Config_twoMetadataBlocks, `(Too many metadata blocks|metadata list must contain at most 1 elements)`},
		{"missingSpecBlock", testAccCertificateSigningRequestV1Config_missingSpec, `(Insufficient spec blocks|Block spec must have a configuration value)`},
		{"twoSpecBlocks", testAccCertificateSigningRequestV1Config_twoSpecBlocks, `(Too many spec blocks|spec list must contain at most 1 elements)`},
		{"missingRequest", testAccCertificateSigningRequestV1Config_missingRequest, `Missing required argument`},
		{"missingSignerName", testAccCertificateSigningRequestV1Config_missingSignerName, `Missing required argument`},
		// expiration_seconds is new validation (published as a breaking change): the API's
		// minimum is 600 and the field is an int32. 0 is rejected too: earlier versions
		// stored it for an omitted value and never sent it.
		{"expirationSecondsBelowMinimum", testAccCertificateSigningRequestV1Config_expirationSeconds599, `value\s+must\s+be\s+between\s+600\s+and\s+2147483647,\s+got:\s+599`},
		{"expirationSecondsZero", testAccCertificateSigningRequestV1Config_expirationSeconds0, `value\s+must\s+be\s+between\s+600\s+and\s+2147483647,\s+got:\s+0`},
		{"expirationSecondsAboveInt32", testAccCertificateSigningRequestV1Config_expirationSecondsAboveInt32, `value\s+must\s+be\s+between\s+600\s+and\s+2147483647,\s+got:\s+2147483648`},
		// null label and annotation values are new validation (published as a breaking
		// change): earlier versions silently dropped them.
		{"nullLabelValue", testAccCertificateSigningRequestV1Config_nullLabelValue, `(?s)metadata\[0\]\.labels\["app"\].*value\s+must\s+be\s+a\s+string,\s+got:\s+<null>`},
		{"nullAnnotationValue", testAccCertificateSigningRequestV1Config_nullAnnotationValue, `(?s)metadata\[0\]\.annotations\["note"\].*value\s+must\s+be\s+a\s+string,\s+got:\s+<null>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.ParallelTest(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
				Steps: []resource.TestStep{
					{
						Config:      tc.config,
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(tc.error),
					},
				},
			})
		})
	}
}

// A value the provider passes to the API server unvalidated: create fails with the API
// error and nothing is stored in state.
func TestAccKubernetesCertificateSigningRequestV1_apiErrors(t *testing.T) {
	name := testAccCertificateSigningRequestV1Name()
	config := testAccCertificateSigningRequestV1Config_invalidUsage(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccCertificateSigningRequestV1PreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCertificateSigningRequestV1Destroy,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)Failed to create certificate signing request.*Unsupported value: "not a usage"`),
			},
			{
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(certificateSigningRequestV1ResourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccCheckCertificateSigningRequestV1Valid is SDKv2's check: the stored certificate has
// a PEM preamble, and the CSR is gone from Kubernetes (it only exists while Create runs).
func testAccCheckCertificateSigningRequestV1Valid(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type == "kubernetes_certificate_signing_request_v1" {
			if !strings.HasPrefix(rs.Primary.Attributes["certificate"], "-----BEGIN CERTIFICATE----") {
				return fmt.Errorf("certificate is missing cert PEM preamble from resource: %s", rs.Primary.ID)
			}
		}
	}
	return testAccCheckCertificateSigningRequestV1RemoteResourceDeleted(s)
}

// testAccCheckCertificateSigningRequestV1Lifetime checks that expiration_seconds reached the
// API, which keeps no CSR to read back: the issued certificate is valid for that long. The
// signer backdates NotBefore and may shorten short lifetimes slightly, so allow a few
// minutes either way.
func testAccCheckCertificateSigningRequestV1Lifetime(seconds int) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[certificateSigningRequestV1ResourceName]
		if !ok {
			return fmt.Errorf("%s not found in state", certificateSigningRequestV1ResourceName)
		}
		block, _ := pem.Decode([]byte(rs.Primary.Attributes["certificate"]))
		if block == nil {
			return fmt.Errorf("%s: certificate is not PEM", certificateSigningRequestV1ResourceName)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return fmt.Errorf("%s: parsing certificate: %w", certificateSigningRequestV1ResourceName, err)
		}
		got := cert.NotAfter.Sub(cert.NotBefore)
		want := time.Duration(seconds) * time.Second
		if diff := got - want; diff < -10*time.Minute || diff > 10*time.Minute {
			return fmt.Errorf("certificate is valid for %s, want about %s (expiration_seconds = %d)", got, want, seconds)
		}
		return nil
	}
}

func testAccCheckCertificateSigningRequestV1RemoteResourceDeleted(s *terraform.State) error {
	conn, err := testAccCertificatesClient()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_certificate_signing_request_v1" {
			continue
		}
		_, err := conn.CertificatesV1().CertificateSigningRequests().Get(context.Background(), rs.Primary.ID, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking CertificateSigningRequest %q: %w", rs.Primary.ID, err)
		}
		return fmt.Errorf("CertificateSigningRequest still exists in Kubernetes: %s", rs.Primary.ID)
	}
	return nil
}

func testAccCheckCertificateSigningRequestV1Destroy(s *terraform.State) error {
	return testAccCheckCertificateSigningRequestV1RemoteResourceDeleted(s)
}

func testAccCertificateSigningRequestV1CheckDeleted(t *testing.T, name string) {
	t.Helper()
	conn, err := testAccCertificatesClient()
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.CertificatesV1().CertificateSigningRequests().Get(context.Background(), name, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("CertificateSigningRequest %q remains after failed Create: %v", name, err)
	}
}

// testAccCertificateSigningRequestV1ApproveWhenPending returns a PreConfig that approves the
// CSR called name once it appears without conditions, as a custom approver would for
// auto_approve = false. It approves that exact name only and stops after one approval.
//
// It also returns a check that fails unless that approval was made by this approver: if the
// provider (or anyone else) approved the CSR first, the approver sees conditions, never
// acts, and the check fails. A concurrent approval makes UpdateApproval fail on the stale
// resourceVersion, so it is not counted either.
func testAccCertificateSigningRequestV1ApproveWhenPending(t *testing.T, name string) (func(), resource.TestCheckFunc) {
	var approved atomic.Bool
	preConfig := func() {
		approved.Store(false)
		conn, err := testAccCertificatesClient()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		t.Cleanup(cancel)
		go func() {
			csrs := conn.CertificatesV1().CertificateSigningRequests()
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				csr, err := csrs.Get(ctx, name, metav1.GetOptions{})
				if err != nil || len(csr.Status.Conditions) > 0 {
					continue
				}
				csr.Status.Conditions = append(csr.Status.Conditions, certificatesv1api.CertificateSigningRequestCondition{
					Type:    certificatesv1api.CertificateApproved,
					Status:  corev1api.ConditionTrue,
					Reason:  "AcceptanceTestApprove",
					Message: "Approved by the acceptance test",
				})
				if _, err := csrs.UpdateApproval(ctx, name, csr, metav1.UpdateOptions{}); err == nil {
					approved.Store(true)
					return
				}
			}
		}()
	}
	check := func(*terraform.State) error {
		// The flag is set just after UpdateApproval returns; allow for the goroutine being
		// scheduled after the provider has already seen the certificate.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if approved.Load() {
				return nil
			}
		}
		return fmt.Errorf("CertificateSigningRequest %q was not approved by the test's approver: "+
			"with auto_approve = false something else (the provider?) approved it first", name)
	}
	return preConfig, check
}

func testAccCertificateSigningRequestV1Config_basic(name, signerName, usage string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  auto_approve = true
  spec {
    expiration_seconds = 604800 # 1 week
    request            = %q
    signer_name        = %q
    usages             = [%q]
  }
}
`, name, certificateSigningRequestV1RequestAdmin, signerName, usage)
}

func testAccCertificateSigningRequestV1Config_minimal(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_generateName(generateName string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    generate_name = %q
  }
  auto_approve = true
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, generateName, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_generateNameLabels(generateName string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    generate_name = %q
    labels = {
      app = "mig"
    }
  }
  auto_approve = true
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, generateName, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_completeName(name, createTimeout string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
    labels = {
      app  = "mig"
      tier = "auth"
    }
    annotations = {
      "example.com/owner" = "team-a"
      note                = "first"
    }
  }
  auto_approve = true
  spec {
    expiration_seconds = 604800
    request            = %q
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth", "digital signature"]
  }
  timeouts {
    create = %q
  }
}
`, name, certificateSigningRequestV1RequestAdmin, createTimeout)
}

func testAccCertificateSigningRequestV1Config_completeNameNoTimeouts(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
    labels = {
      app  = "mig"
      tier = "auth"
    }
    annotations = {
      "example.com/owner" = "team-a"
      note                = "first"
    }
  }
  auto_approve = true
  spec {
    expiration_seconds = 604800
    request            = %q
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth", "digital signature"]
  }
}
`, name, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_completeGenerateName(generateName, createTimeout string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    generate_name = %q
    labels = {
      app = "mig"
    }
    annotations = {
      note = "first"
    }
  }
  auto_approve = true
  spec {
    expiration_seconds = 86400
    request            = %q
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth", "digital signature"]
  }
  timeouts {
    create = %q
  }
}
`, generateName, certificateSigningRequestV1RequestAdmin, createTimeout)
}

func testAccCertificateSigningRequestV1Config_emptyMaps(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name        = %q
    labels      = {}
    annotations = {}
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_labels(name, app string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
    labels = {
      app = %q
    }
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, app, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_annotations(name, note string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
    annotations = {
      "example.com/note" = %q
    }
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, note, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_labelFromResource(name, app string) string {
	return fmt.Sprintf(`resource "terraform_data" "label" {
  input = %q
}

resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
    labels = {
      app = terraform_data.label.output
    }
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, app, name, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_secondRequest(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, certificateSigningRequestV1RequestSecond)
}

func testAccCertificateSigningRequestV1Config_requestFromResource(name, request string) string {
	return fmt.Sprintf(`resource "terraform_data" "request" {
  input = %q
}

resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    request     = terraform_data.request.output
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, request, name)
}

func testAccCertificateSigningRequestV1Config_nodeRequest(name, signerName string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  auto_approve = false
  spec {
    request     = %q
    signer_name = %q
    usages      = ["digital signature", "client auth"]
  }
}
`, name, certificateSigningRequestV1RequestNode, signerName)
}

func testAccCertificateSigningRequestV1Config_twoUsages(name, firstUsage, secondUsage string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = [%q, %q]
  }
}
`, name, certificateSigningRequestV1RequestAdmin, firstUsage, secondUsage)
}

func testAccCertificateSigningRequestV1Config_expirationSeconds(name string, seconds int) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    expiration_seconds = %d
    request            = %q
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth"]
  }
}
`, name, seconds, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_autoApprove(name string, autoApprove bool) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  auto_approve = %t
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`, name, autoApprove, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_unapproved(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  auto_approve = false
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
  timeouts {
    create = "20s"
  }
}
`, name, certificateSigningRequestV1RequestAdmin)
}

func testAccCertificateSigningRequestV1Config_invalidUsage(name string) string {
	return fmt.Sprintf(`resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = %q
  }
  spec {
    request     = %q
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth", "not a usage"]
  }
}
`, name, certificateSigningRequestV1RequestAdmin)
}

// The configurations below fail validation at plan time, before any request is sent.

const testAccCertificateSigningRequestV1Config_invalidName = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test-Bad_Name"
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_invalidGenerateName = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    generate_name = "tf-acc-test-Bad.Gen_"
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_nameWithGenerateName = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name          = "tf-acc-test"
    generate_name = "tf-acc-test-"
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_invalidLabelKey = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
    labels = {
      "bad key!" = "v"
    }
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_invalidLabelValue = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
    labels = {
      app = "bad value!"
    }
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_invalidAnnotationKey = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
    annotations = {
      "bad key!" = "v"
    }
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_missingMetadata = `resource "kubernetes_certificate_signing_request_v1" "test" {
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_twoMetadataBlocks = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test-a"
  }
  metadata {
    name = "tf-acc-test-b"
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_missingSpec = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
}
`

const testAccCertificateSigningRequestV1Config_twoSpecBlocks = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_missingRequest = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_missingSignerName = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    request = "unused"
    usages  = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_expirationSeconds599 = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    expiration_seconds = 599
    request            = "unused"
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_expirationSeconds0 = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    expiration_seconds = 0
    request            = "unused"
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_expirationSecondsAboveInt32 = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
  }
  spec {
    expiration_seconds = 2147483648
    request            = "unused"
    signer_name        = "kubernetes.io/kube-apiserver-client"
    usages             = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_nullLabelValue = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
    labels = {
      app = null
    }
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`

const testAccCertificateSigningRequestV1Config_nullAnnotationValue = `resource "kubernetes_certificate_signing_request_v1" "test" {
  metadata {
    name = "tf-acc-test"
    annotations = {
      note = null
    }
  }
  spec {
    request     = "unused"
    signer_name = "kubernetes.io/kube-apiserver-client"
    usages      = ["client auth"]
  }
}
`
