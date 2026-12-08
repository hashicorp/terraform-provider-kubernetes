// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1_test

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	storagev1api "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// ── destroy / exists helpers ──────────────────────────────────────────────────

// testAccCheckStorageClassV1Destroy matches both type names: upgrade and move tests start
// under the SDKv2 types, and a failure before the framework step leaves state there.
func testAccCheckStorageClassV1Destroy(s *terraform.State) error {
	conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "kubernetes_storage_class_v1" && rs.Type != "kubernetes_storage_class" {
			continue
		}
		resp, err := conn.StorageV1().StorageClasses().Get(
			context.Background(), rs.Primary.ID, metav1.GetOptions{},
		)
		if err == nil && resp.Name == rs.Primary.ID {
			return fmt.Errorf("StorageClass still exists: %s", rs.Primary.ID)
		}
	}
	return nil
}

func testAccCheckStorageClassV1Exists(n string, obj *storagev1api.StorageClass) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}
		conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
		if err != nil {
			return err
		}
		out, err := conn.StorageV1().StorageClasses().Get(
			context.Background(), rs.Primary.ID, metav1.GetOptions{},
		)
		if err != nil {
			return err
		}
		*obj = *out
		return nil
	}
}

func testAccCheckStorageClassV1Parameters(obj *storagev1api.StorageClass, expected map[string]string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if len(expected) == 0 && len(obj.Parameters) == 0 {
			return nil
		}
		if !reflect.DeepEqual(obj.Parameters, expected) {
			return fmt.Errorf("%s parameters don't match.\nExpected: %q\nGiven: %q", obj.Name, expected, obj.Parameters)
		}
		return nil
	}
}

// ── SDKv2 parity: basic (kind cluster) ───────────────────────────────────────

// TestAccStorageClassV1_basic is the primary parity test for the kind cluster. It starts from
// the required fields only, then sets every field except generate_name, then changes labels,
// annotations and allow_volume_expansion one at a time (each must be an in-place update), and
// ends with the replacements the SDKv2 test covered.
func TestAccStorageClassV1_basic(t *testing.T) {
	var conf storagev1api.StorageClass
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			// Required fields only: every default applies.
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.name", name),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "storage_provisioner", provisioner),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "true"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "mount_options.#", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "0"),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Every field except generate_name. parameters and mount_options are new, and
			// both force replacement.
			{
				Config: testAccStorageClassV1Config_basic(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.name", name),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.TestAnnotationOne", "one"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.TestAnnotationTwo", "two"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "3"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.TestLabelOne", "one"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.TestLabelTwo", "two"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.TestLabelThree", "three"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.generation"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.resource_version"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.uid"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "storage_provisioner", provisioner),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "true"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "mount_options.#", "2"),
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "mount_options.*", "foo"),
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "mount_options.*", "bar"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "1"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.type", "pd-ssd"),
					testAccCheckStorageClassV1Parameters(&conf, map[string]string{"type": "pd-ssd"}),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Labels only.
			{
				Config: testAccStorageClassV1Config_basicLabelsUpdated(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.TestLabelOne", "one"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.TestLabelThree", "three"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "2"),
				),
			},
			// Annotations only.
			{
				Config: testAccStorageClassV1Config_basicAnnotationsUpdated(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.TestAnnotationOne", "one"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.Different", "1234"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "2"),
				),
			},
			// allow_volume_expansion only.
			{
				Config: testAccStorageClassV1Config_basicExpansionUpdated(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "false"),
					func(_ *terraform.State) error {
						if conf.AllowVolumeExpansion == nil || *conf.AllowVolumeExpansion {
							return fmt.Errorf("live allowVolumeExpansion = %v, want false", conf.AllowVolumeExpansion)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// reclaim_policy, volume_binding_mode, mount_options and parameters change:
			// each forces replacement.
			{
				Config: testAccStorageClassV1Config_modified(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.TestAnnotationOne", "one"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.Different", "1234"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.name", name),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Retain"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "WaitForFirstConsumer"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "false"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "mount_options.#", "1"),
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "mount_options.*", "foo"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "2"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.type", "pd-standard"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.zones", "us-west1-a,us-west1-b"),
					testAccCheckStorageClassV1Parameters(&conf, map[string]string{"type": "pd-standard", "zones": "us-west1-a,us-west1-b"}),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Back to the required fields: parameters and mount_options are removed.
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "true"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "mount_options.#", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "0"),
					testAccCheckStorageClassV1Parameters(&conf, nil),
				),
			},
		},
	})
}

func TestAccStorageClassV1_identity(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(
						storageClassV1Address, map[string]knownvalue.Check{
							"name":        knownvalue.StringExact(name),
							"api_version": knownvalue.StringExact("storage.k8s.io/v1"),
							"kind":        knownvalue.StringExact("StorageClass"),
						},
					),
				},
			},
			{
				ResourceName:    storageClassV1Address,
				ImportState:     true,
				ImportStateKind: tfresource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

// TestAccStorageClassV1_importInvalidIdentity checks that identity import rejects an
// identity for another kind or API version, and an empty name.
func TestAccStorageClassV1_importInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kind       string
		apiVersion string
		emptyName  bool
		wantError  string
	}{
		{name: "wrongKind", kind: "Namespace", apiVersion: "storage.k8s.io/v1", wantError: "invalid identity import"},
		{name: "wrongAPIVersion", kind: "StorageClass", apiVersion: "v1", wantError: "invalid identity import"},
		{name: "emptyName", kind: "StorageClass", apiVersion: "storage.k8s.io/v1", emptyName: true, wantError: `Identity attribute "name" must not be empty`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := acctest.RandomWithPrefix("tf-acc-sc")
			importName := name
			if tc.emptyName {
				importName = ""
			}
			config := testAccStorageClassV1Config_identityImport(name, importName, tc.kind, tc.apiVersion)

			tfresource.ParallelTest(t, tfresource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckStorageClassV1Destroy,
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_12_0),
				},
				Steps: []tfresource.TestStep{
					{
						Config: testAccStorageClassV1Config_noParameters(name, "rancher.io/local-path"),
					},
					{
						ResourceName:           storageClassV1Address,
						ImportState:            true,
						ImportStateKind:        tfresource.ImportBlockWithResourceIdentity,
						ImportStateConfigExact: true,
						Config:                 config,
						ExpectError:            regexp.MustCompile(tc.wantError),
					},
				},
			})
		})
	}
}

// TestAccStorageClassV1_importBlock imports by ID with a complete configuration. The plan
// must be a no-op: nothing in the imported state may differ from the configuration.
func TestAccStorageClassV1_importBlock(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_basic(name, "rancher.io/local-path"),
			},
			{
				ResourceName:    storageClassV1Address,
				ImportState:     true,
				ImportStateKind: tfresource.ImportBlockWithID,
				ImportPlanChecks: tfresource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// TestAccStorageClassV1_importBlockEmptyCollections imports a class whose configuration says
// `parameters = {}` and `mount_options = []`. The API stores neither, so the imported state
// holds null for both. That is an in-place update, never a replacement.
func TestAccStorageClassV1_importBlockEmptyCollections(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_5_0),
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_noParameters(name, "rancher.io/local-path"),
			},
			{
				ResourceName:           storageClassV1Address,
				ImportState:            true,
				ImportStateKind:        tfresource.ImportBlockWithID,
				ImportStateConfigExact: true,
				Config:                 testAccStorageClassV1Config_emptyCollectionsImport(name, "rancher.io/local-path"),
				ExpectNonEmptyPlan:     true,
				ImportPlanChecks: tfresource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
			},
		},
	})
}

// ── SDKv2 parity: volume expansion toggle ─────────────────────────────────────

// TestAccStorageClassV1_volumeExpansion verifies allow_volume_expansion can be
// toggled true→false in-place without a destroy/recreate.
func TestAccStorageClassV1_volumeExpansion(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_volumeExpansion(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &storagev1api.StorageClass{}),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.name", name),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.generation"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.resource_version"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.uid"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "storage_provisioner", provisioner),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "true"),
				),
			},
			{
				Config: testAccStorageClassV1Config_volumeExpansionModified(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &storagev1api.StorageClass{}),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.generation"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.resource_version"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.uid"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "storage_provisioner", provisioner),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "false"),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccStorageClassV1_volumeExpansionIsUpdate asserts the plan action is
// Update (not replace) when allow_volume_expansion changes.
func TestAccStorageClassV1_volumeExpansionIsUpdate(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_volumeExpansion(name, provisioner),
				Check:  tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "true"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
			{
				Config: testAccStorageClassV1Config_volumeExpansionModified(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.TestCheckResourceAttr(storageClassV1Address, "allow_volume_expansion", "false"),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
		},
	})
}

// ── parameters, mount_options and the null/empty rule ────────────────────────

// TestAccStorageClassV1_parametersLifecycle sets parameters, changes a value and removes
// them. The API makes every one of these immutable, so each is a replacement.
func TestAccStorageClassV1_parametersLifecycle(t *testing.T) {
	var conf storagev1api.StorageClass
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_parameters(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "1"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.type", "pd-ssd"),
					testAccCheckStorageClassV1Parameters(&conf, map[string]string{"type": "pd-ssd"}),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccStorageClassV1Config_parametersModified(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "2"),
					testAccCheckStorageClassV1Parameters(&conf, map[string]string{"type": "pd-standard", "zones": "us-west1-a,us-west1-b"}),
				),
			},
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "0"),
					testAccCheckStorageClassV1Parameters(&conf, nil),
				),
			},
		},
	})
}

// TestAccStorageClassV1_emptyCollectionsAreNotReplace checks that `parameters = {}` and
// `mount_options = []` mean the same as leaving them out. The API stores neither, so state
// holds null for both; the framework must not read null -> empty as a change that forces
// replacement. Adding them is an in-place update that keeps the object, and removing them
// again plans nothing.
func TestAccStorageClassV1_emptyCollectionsAreNotReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
			{
				Config: testAccStorageClassV1Config_emptyCollections(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
			{
				Config:   testAccStorageClassV1Config_emptyCollections(name, provisioner),
				PlanOnly: true,
			},
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
		},
	})
}

// TestAccStorageClassV1_nullParameterValue checks that a null value in parameters is
// rejected at plan time. SDKv2 accepted it and dropped the entry; the framework cannot
// convert it, so without the validator the apply fails after the plan looked fine.
func TestAccStorageClassV1_nullParameterValue(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config:      testAccStorageClassV1Config_nullParameterValue(name, "rancher.io/local-path"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value.*value must be a string`),
			},
		},
	})
}

// ── SDKv2 parity: allowed_topologies ─────────────────────────────────────────

// TestAccStorageClassV1_allowedTopologies verifies the allowed_topologies block
// is created with correct key and zone values, and that parameters are empty.
func TestAccStorageClassV1_allowedTopologies(t *testing.T) {
	var conf storagev1api.StorageClass
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_allowedTopologies(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.#", "1"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.#", "1"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.key", "topology.kubernetes.io/zone"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.values.#", "2"),
					// Set values come back in no fixed order.
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.values.*", "us-west1-a"),
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.values.*", "us-west1-b"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "parameters.%", "0"),
					testAccCheckStorageClassV1Parameters(&conf, map[string]string{}),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccStorageClassV1_allowedTopologiesUpdate verifies allowed_topologies is
// updated in place: values changed, block removed, block re-added, and block
// removed after the field was already cleared outside Terraform.
func TestAccStorageClassV1_allowedTopologiesUpdate(t *testing.T) {
	var conf storagev1api.StorageClass
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_allowedTopologies(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					testAccCheckStorageClassV1AllowedTopologyValues(&conf, []string{"us-west1-a", "us-west1-b"}),
				),
			},
			{
				Config: testAccStorageClassV1Config_allowedTopologiesModified(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.values.#", "3"),
					tfresource.TestCheckTypeSetElemAttr(storageClassV1Address, "allowed_topologies.0.match_label_expressions.0.values.*", "us-west1-c"),
					testAccCheckStorageClassV1AllowedTopologyValues(&conf, []string{"us-west1-a", "us-west1-b", "us-west1-c"}),
				),
			},
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.#", "0"),
					testAccCheckStorageClassV1AllowedTopologyValues(&conf, nil),
				),
			},
			{
				Config: testAccStorageClassV1Config_allowedTopologies(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					testAccCheckStorageClassV1AllowedTopologyValues(&conf, []string{"us-west1-a", "us-west1-b"}),
				),
			},
			{
				// allowedTopologies is removed outside of Terraform before the
				// block is removed from the configuration.
				PreConfig: func() {
					testAccRemoveStorageClassV1AllowedTopologies(t, name)
				},
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &conf),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "allowed_topologies.#", "0"),
					testAccCheckStorageClassV1AllowedTopologyValues(&conf, nil),
				),
			},
		},
	})
}

func testAccRemoveStorageClassV1AllowedTopologies(t *testing.T, name string) {
	conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := []byte(`[{"op":"remove","path":"/allowedTopologies"}]`)
	_, err = conn.StorageV1().StorageClasses().Patch(context.Background(), name, k8stypes.JSONPatchType, patch, metav1.PatchOptions{})
	if err != nil {
		t.Fatalf("failed to remove allowedTopologies from StorageClass %q: %s", name, err)
	}
}

func testAccCheckStorageClassV1AllowedTopologyValues(obj *storagev1api.StorageClass, expected []string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		var given []string
		for _, term := range obj.AllowedTopologies {
			for _, req := range term.MatchLabelExpressions {
				given = append(given, req.Values...)
			}
		}
		sort.Strings(given)
		if len(expected) == 0 && len(given) == 0 {
			return nil
		}
		if !reflect.DeepEqual(given, expected) {
			return fmt.Errorf("%s allowed topology values don't match.\nExpected: %q\nGiven: %q", obj.Name, expected, given)
		}
		return nil
	}
}

// ── SDKv2 parity: generate_name ───────────────────────────────────────────────

// TestAccStorageClassV1_generateName creates a StorageClass using generate_name
// and verifies the server-assigned name matches the prefix. Also verifies import.
func TestAccStorageClassV1_generateName(t *testing.T) {
	prefix := "tf-acc-sc-gen-"
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_generateName(prefix, provisioner),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckStorageClassV1Exists(storageClassV1Address, &storagev1api.StorageClass{}),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.%", "0"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.generate_name", prefix),
					tfresource.TestMatchResourceAttr(storageClassV1Address, "metadata.0.name", regexp.MustCompile("^"+prefix)),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.generation"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.resource_version"),
					tfresource.TestCheckResourceAttrSet(storageClassV1Address, "metadata.0.uid"),
				),
			},
			{
				ResourceName:      storageClassV1Address,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// ── Framework-specific: ForceNew assertions ───────────────────────────────────

// TestAccStorageClassV1_provisionerRequiresReplace verifies that changing
// storage_provisioner triggers a destroy + create (RequiresReplace).
func TestAccStorageClassV1_provisionerRequiresReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_noParameters(name, "rancher.io/local-path"),
				Check:  tfresource.TestCheckResourceAttr(storageClassV1Address, "storage_provisioner", "rancher.io/local-path"),
			},
			{
				Config: testAccStorageClassV1Config_noParameters(name, "docker.io/hostpath"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
		},
	})
}

// TestAccStorageClassV1_volumeBindingModeRequiresReplace verifies that changing
// volume_binding_mode triggers a destroy + create (ForceNew/RequiresReplace).
func TestAccStorageClassV1_volumeBindingModeRequiresReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_volumeExpansion(name, provisioner), // Immediate
				Check:  tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "Immediate"),
			},
			{
				Config: testAccStorageClassV1Config_withVolumeBindingMode(name, provisioner, "WaitForFirstConsumer"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.TestCheckResourceAttr(storageClassV1Address, "volume_binding_mode", "WaitForFirstConsumer"),
			},
		},
	})
}

// TestAccStorageClassV1_reclaimPolicyRequiresReplace verifies that changing reclaim_policy
// replaces the class. The API server rejects a change to reclaimPolicy on an existing class,
// so a replacement is the only way to apply it. SDKv2 planned an in-place update that the
// API refused.
func TestAccStorageClassV1_reclaimPolicyRequiresReplace(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_withReclaimPolicy(name, provisioner, "Delete"),
				Check:  tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Delete"),
			},
			{
				Config: testAccStorageClassV1Config_withReclaimPolicy(name, provisioner, "Retain"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: tfresource.TestCheckResourceAttr(storageClassV1Address, "reclaim_policy", "Retain"),
			},
		},
	})
}

// ── Framework-specific: disappears ───────────────────────────────────────────

// TestAccStorageClassV1_disappears verifies that if the StorageClass is deleted
// outside Terraform, the next plan detects it and proposes to recreate it.
func TestAccStorageClassV1_disappears(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	provisioner := "rancher.io/local-path"

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config:             testAccStorageClassV1Config_noParameters(name, provisioner),
				Check:              testAccStorageClassV1DeleteOutOfBand(name),
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccStorageClassV1Config_noParameters(name, provisioner),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

func testAccStorageClassV1DeleteOutOfBand(name string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
		if err != nil {
			return err
		}
		return conn.StorageV1().StorageClasses().Delete(context.Background(), name, metav1.DeleteOptions{})
	}
}

// ── provider-level ignore_annotations / ignore_labels ────────────────────────

// externalMetadataKey matches the ignore_annotations and ignore_labels patterns in
// testAccStorageClassV1Config_ignoreMetadata and
// testAccStorageClassV1Config_ignoreMetadataFirstAnnotation.
const (
	externalMetadataKey   = "external.io/injected"
	externalMetadataValue = "outside-terraform"
)

// TestAccStorageClassV1_ignoreMetadata verifies the provider-level ignore_annotations and
// ignore_labels:
//   - an annotation and a label added outside Terraform, whose keys match the patterns, do
//     not show as drift; and
//   - an annotation and a label configured in Terraform stay managed even though their keys
//     match the same patterns.
func TestAccStorageClassV1_ignoreMetadata(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	config := testAccStorageClassV1Config_ignoreMetadata(name)

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() { testAccStorageClassV1InjectExternalMetadata(t, name) },
				Config:    config,
				PlanOnly:  true,
			},
		},
	})
}

// TestAccStorageClassV1_externalMetadataSurvivesFirstAnnotation adds the first managed
// annotation and label to a class that has none in state, after another controller added
// its own. A patch that creates the whole map would drop the other controller's keys; the
// update must keep them.
func TestAccStorageClassV1_externalMetadataSurvivesFirstAnnotation(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc-sc")
	sameUID := statecheck.CompareValue(compare.ValuesSame())

	tfresource.ParallelTest(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStorageClassV1Destroy,
		Steps: []tfresource.TestStep{
			{
				Config: testAccStorageClassV1Config_ignoreMetadataNoManaged(name),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
			{
				PreConfig: func() { testAccStorageClassV1InjectExternalMetadata(t, name) },
				Config:    testAccStorageClassV1Config_ignoreMetadataFirstAnnotation(name),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(storageClassV1Address, plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.annotations.example.com/owner", "terraform"),
					tfresource.TestCheckResourceAttr(storageClassV1Address, "metadata.0.labels.example.com/owner", "terraform"),
					testAccCheckStorageClassV1ExternalMetadata(name),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameUID.AddStateValue(storageClassV1Address, uidPath),
				},
			},
		},
	})
}

// testAccStorageClassV1InjectExternalMetadata adds an annotation and a label outside
// Terraform, with keys that match the ignore patterns in the config.
func testAccStorageClassV1InjectExternalMetadata(t *testing.T, name string) {
	t.Helper()
	conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obj, err := conn.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get StorageClass %q: %v", name, err)
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	if obj.Labels == nil {
		obj.Labels = map[string]string{}
	}
	obj.Annotations[externalMetadataKey] = externalMetadataValue
	obj.Labels[externalMetadataKey] = externalMetadataValue
	if _, err := conn.StorageV1().StorageClasses().Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update StorageClass %q: %v", name, err)
	}
}

// testAccCheckStorageClassV1ExternalMetadata checks that the annotation and the label added
// by testAccStorageClassV1InjectExternalMetadata are still on the live object.
func testAccCheckStorageClassV1ExternalMetadata(name string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		conn, err := sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
		if err != nil {
			return err
		}
		obj, err := conn.StorageV1().StorageClasses().Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get StorageClass %q: %w", name, err)
		}
		if got, ok := obj.Annotations[externalMetadataKey]; !ok || got != externalMetadataValue {
			return fmt.Errorf("annotation %q = %q (present=%t), want %q", externalMetadataKey, got, ok, externalMetadataValue)
		}
		if got, ok := obj.Labels[externalMetadataKey]; !ok || got != externalMetadataValue {
			return fmt.Errorf("label %q = %q (present=%t), want %q", externalMetadataKey, got, ok, externalMetadataValue)
		}
		return nil
	}
}

// ── HCL config helpers ────────────────────────────────────────────────────────

func testAccStorageClassV1Config_basic(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelTwo   = "two"
      TestLabelThree = "three"
    }
  }

  storage_provisioner    = %[2]q
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = true
  mount_options          = ["foo", "bar"]

  parameters = {
    type = "pd-ssd"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_basicLabelsUpdated(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      TestAnnotationTwo = "two"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
    }
  }

  storage_provisioner    = %[2]q
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = true
  mount_options          = ["foo", "bar"]

  parameters = {
    type = "pd-ssd"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_basicAnnotationsUpdated(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      Different         = "1234"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
    }
  }

  storage_provisioner    = %[2]q
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = true
  mount_options          = ["foo", "bar"]

  parameters = {
    type = "pd-ssd"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_basicExpansionUpdated(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      Different         = "1234"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
    }
  }

  storage_provisioner    = %[2]q
  reclaim_policy         = "Delete"
  volume_binding_mode    = "Immediate"
  allow_volume_expansion = false
  mount_options          = ["foo", "bar"]

  parameters = {
    type = "pd-ssd"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_modified(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      TestAnnotationOne = "one"
      Different         = "1234"
    }
    labels = {
      TestLabelOne   = "one"
      TestLabelThree = "three"
    }
  }

  storage_provisioner    = %[2]q
  reclaim_policy         = "Retain"
  volume_binding_mode    = "WaitForFirstConsumer"
  allow_volume_expansion = false
  mount_options          = ["foo"]

  parameters = {
    type  = "pd-standard"
    zones = "us-west1-a,us-west1-b"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_volumeExpansion(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner    = %[2]q
  allow_volume_expansion = true
}
`, name, provisioner)
}

func testAccStorageClassV1Config_volumeExpansionModified(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner    = %[2]q
  allow_volume_expansion = false
}
`, name, provisioner)
}

func testAccStorageClassV1Config_noParameters(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q
}
`, name, provisioner)
}

func testAccStorageClassV1Config_parameters(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q

  parameters = {
    type = "pd-ssd"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_parametersModified(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q

  parameters = {
    type  = "pd-standard"
    zones = "us-west1-a,us-west1-b"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_emptyCollections(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q
  parameters          = {}
  mount_options       = []
}
`, name, provisioner)
}

// testAccStorageClassV1Config_emptyCollectionsImport is the configuration of an import block
// test: the resource sets the empty collections and the import block names the class.
func testAccStorageClassV1Config_emptyCollectionsImport(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q
  parameters          = {}
  mount_options       = []
}

import {
  to = kubernetes_storage_class_v1.test
  id = %[1]q
}
`, name, provisioner)
}

func testAccStorageClassV1Config_nullParameterValue(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q

  parameters = {
    type  = null
    zones = "us-west1-a"
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_generateName(prefix, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    generate_name = %[1]q
  }

  storage_provisioner = %[2]q
}
`, prefix, provisioner)
}

func testAccStorageClassV1Config_allowedTopologies(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q

  allowed_topologies {
    match_label_expressions {
      key    = "topology.kubernetes.io/zone"
      values = ["us-west1-a", "us-west1-b"]
    }
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_allowedTopologiesModified(name, provisioner string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q

  allowed_topologies {
    match_label_expressions {
      key    = "topology.kubernetes.io/zone"
      values = ["us-west1-a", "us-west1-b", "us-west1-c"]
    }
  }
}
`, name, provisioner)
}

func testAccStorageClassV1Config_withVolumeBindingMode(name, provisioner, mode string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q
  volume_binding_mode = %[3]q
}
`, name, provisioner, mode)
}

func testAccStorageClassV1Config_withReclaimPolicy(name, provisioner, policy string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = %[2]q
  reclaim_policy      = %[3]q
}
`, name, provisioner, policy)
}

func testAccStorageClassV1Config_identityImport(name, importName, kind, apiVersion string) string {
	return fmt.Sprintf(`
resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "rancher.io/local-path"
}

import {
  to = kubernetes_storage_class_v1.test
  identity = {
    name        = %[2]q
    kind        = %[3]q
    api_version = %[4]q
  }
}
`, name, importName, kind, apiVersion)
}

// testAccStorageClassV1Config_ignoreMetadata configures an annotation and a label whose keys
// match the provider's ignore patterns, which testAccStorageClassV1InjectExternalMetadata
// also matches.
func testAccStorageClassV1Config_ignoreMetadata(name string) string {
	return fmt.Sprintf(`
provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      "external.io/managed" = "true"
    }
    labels = {
      "external.io/managed" = "true"
    }
  }

  storage_provisioner = "rancher.io/local-path"
}
`, name)
}

func testAccStorageClassV1Config_ignoreMetadataNoManaged(name string) string {
	return fmt.Sprintf(`
provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
  }

  storage_provisioner = "rancher.io/local-path"
}
`, name)
}

func testAccStorageClassV1Config_ignoreMetadataFirstAnnotation(name string) string {
	return fmt.Sprintf(`
provider "kubernetes" {
  ignore_annotations = ["^external\\.io/"]
  ignore_labels      = ["^external\\.io/"]
}

resource "kubernetes_storage_class_v1" "test" {
  metadata {
    name = %[1]q
    annotations = {
      "example.com/owner" = "terraform"
    }
    labels = {
      "example.com/owner" = "terraform"
    }
  }

  storage_provisioner = "rancher.io/local-path"
}
`, name)
}
