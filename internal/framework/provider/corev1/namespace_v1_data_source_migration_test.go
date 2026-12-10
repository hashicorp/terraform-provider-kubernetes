// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// Use the same pinned release as the namespace resource migration tests.
func sdkv2ExternalProvider() map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"kubernetes": {
			VersionConstraint: sdkv2ProviderVersion,
			Source:            "hashicorp/kubernetes",
		},
	}
}

// Re-plan the same configuration after upgrading. A terraform_data anchor makes any changes to
// the data source's outputs visible in the plan.
func TestAccKubernetesDataSourceNamespaceV1_MigrateFromSDKv2(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProvider(),
				Config:            testAccNamespaceDataSourceAnchoredConfig("kube-system"),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccNamespaceDataSourceAnchoredConfig("kube-system"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Read must report the existing namespace's metadata, even if configured labels or annotations
// differ or include null entries.
func TestAccKubernetesDataSourceNamespaceV1_MigrateFromSDKv2_withInputs(t *testing.T) {
	check := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(namespaceDataSourceName, "id", "kube-system"),
		resource.TestCheckResourceAttrSet(namespaceDataSourceName, "metadata.0.uid"),
		resource.TestCheckResourceAttr(namespaceDataSourceName, "metadata.0.labels.kubernetes.io/metadata.name", "kube-system"),
		resource.TestCheckNoResourceAttr(namespaceDataSourceName, "metadata.0.labels.label-key"),
		resource.TestCheckNoResourceAttr(namespaceDataSourceName, "metadata.0.labels.null-key"),
		resource.TestCheckNoResourceAttr(namespaceDataSourceName, "metadata.0.annotations.anno-key"),
	)

	resource.ParallelTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProvider(),
				Config:            testAccNamespaceDataSourceAnchoredWithInputsConfig("kube-system"),
				Check:             check,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccNamespaceDataSourceAnchoredWithInputsConfig("kube-system"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: check,
			},
		},
	})
}

// A missing namespace returns zero-valued metadata and null spec before and after the upgrade.
// In particular, metadata[0].uid != "" must remain false.
func TestAccKubernetesDataSourceNamespaceV1_MigrateFromSDKv2_notFound(t *testing.T) {
	// Randomised so a concurrent test cannot create it, and held in a variable so both
	// steps read the same name.
	name := fmt.Sprintf("tf-acc-ns-absent-%s", acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	meta := func(field string) tfjsonpath.Path {
		return tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey(field)
	}

	// A missing namespace retains its requested name as both id and metadata.name; spec stays
	// null.
	sdkv2Shape := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(namespaceDataSourceName, tfjsonpath.New("id"), knownvalue.StringExact(name)),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("name"), knownvalue.StringExact(name)),
		statecheck.ExpectKnownValue(namespaceDataSourceName, tfjsonpath.New("spec"), knownvalue.Null()),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("uid"), knownvalue.StringExact("")),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("resource_version"), knownvalue.StringExact("")),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("generation"), knownvalue.Int64Exact(0)),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("annotations"), knownvalue.MapSizeExact(0)),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("labels"), knownvalue.MapSizeExact(0)),
	}

	frameworkShape := append([]statecheck.StateCheck{
		statecheck.ExpectKnownValue(namespaceDataSourceName, tfjsonpath.New("id"), knownvalue.StringExact(name)),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("name"), knownvalue.StringExact(name)),
	}, namespaceNotFoundStateChecks()...)

	resource.ParallelTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				// The initial read must accept a 404.
				ExternalProviders: sdkv2ExternalProvider(),
				Config:            testAccNamespaceDataSourceAnchoredConfig(name),
				ConfigStateChecks: sdkv2Shape,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccNamespaceDataSourceAnchoredConfig(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: frameworkShape,
			},
		},
	})
}

// On a 404 keep configured metadata and drop null entries, including null-key.
func TestAccKubernetesDataSourceNamespaceV1_MigrateFromSDKv2_notFoundWithInputs(t *testing.T) {
	name := fmt.Sprintf("tf-acc-ns-absent-in-%s", acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	meta := func(field string) tfjsonpath.Path {
		return tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey(field)
	}

	checks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("annotations"),
			knownvalue.MapExact(map[string]knownvalue.Check{"anno-key": knownvalue.StringExact("anno-value")})),
		statecheck.ExpectKnownValue(namespaceDataSourceName, meta("labels"),
			knownvalue.MapExact(map[string]knownvalue.Check{"label-key": knownvalue.StringExact("label-value")})),
		statecheck.ExpectKnownValue(namespaceDataSourceName, tfjsonpath.New("spec"), knownvalue.Null()),
	}

	resource.ParallelTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: sdkv2ExternalProvider(),
				Config:            testAccNamespaceDataSourceAnchoredWithInputsConfig(name),
				ConfigStateChecks: checks,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccNamespaceDataSourceAnchoredWithInputsConfig(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: checks,
			},
		},
	})
}

// testAccNamespaceDataSourceAnchoredConfig is testAccNamespaceDataSourceConfig plus a
// terraform_data resource capturing every attribute the data source exposes.
//
// Only migration tests need this. A data source is re-read on every plan, so its values
// differing between provider versions produces no planned change unless something
// depends on them; the anchor is that dependant. jsonencode keeps null distinguishable
// from "" and {}, which is the distinction these tests turn on, and keeps the anchor's
// object type stable when values go null.
func testAccNamespaceDataSourceAnchoredConfig(name string) string {
	return testAccNamespaceDataSourceConfig(name) + `

resource "terraform_data" "anchor" {
  input = {
    id               = jsonencode(data.kubernetes_namespace_v1.test.id)
    name             = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].name)
    uid              = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].uid)
    resource_version = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].resource_version)
    generation       = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].generation)
    annotations      = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].annotations)
    labels           = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].labels)
    spec             = jsonencode(data.kubernetes_namespace_v1.test.spec)
  }
}`
}

// This variant of the anchored configuration sets both metadata maps, including a null label
// value.
func testAccNamespaceDataSourceAnchoredWithInputsConfig(name string) string {
	return fmt.Sprintf(`
data "kubernetes_namespace_v1" "test" {
  metadata {
    name        = %q
    annotations = { "anno-key" = "anno-value" }
    labels      = { "label-key" = "label-value", "null-key" = null }
  }
}

resource "terraform_data" "anchor" {
  input = {
    id               = jsonencode(data.kubernetes_namespace_v1.test.id)
    name             = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].name)
    uid              = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].uid)
    resource_version = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].resource_version)
    generation       = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].generation)
    annotations      = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].annotations)
    labels           = jsonencode(data.kubernetes_namespace_v1.test.metadata[0].labels)
    spec             = jsonencode(data.kubernetes_namespace_v1.test.spec)
  }
}`, name)
}
