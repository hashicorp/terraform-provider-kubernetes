// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

//go:build acceptance
// +build acceptance

package acceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/provider"
	tfstatehelper "github.com/hashicorp/terraform-provider-kubernetes/manifest/test/helper/state"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/test/plugintest"
)

// assertEmptyPlan requires that re-planning an applied configuration proposes
// no changes. A non-empty plan here means the provider produced a different
// type or value during apply than it planned, which shows up for users as a
// resource that is updated or replaced on every run.
func assertEmptyPlan(ctx context.Context, t *testing.T, wd *plugintest.WorkingDir) {
	t.Helper()

	if err := wd.CreatePlan(ctx); err != nil {
		t.Fatalf("Failed to create plan: %q", err)
	}
	plan, err := wd.SavedPlan(ctx)
	if err != nil {
		t.Fatalf("Failed to retrieve saved plan: %q", err)
	}
	for _, rc := range plan.ResourceChanges {
		for _, action := range rc.Change.Actions {
			if action != "no-op" {
				t.Fatalf("Expected no changes after apply, but %s is planned for %q", rc.Address, rc.Change.Actions)
			}
		}
	}
}

// TestKubernetesManifest_OpenMap_HeterogeneousValues covers
// https://github.com/hashicorp/terraform-provider-kubernetes/issues/3026
//
// Karpenter v1.15 changed EC2NodeClass.spec.kubelet into an open map
// (additionalProperties carrying x-kubernetes-preserve-unknown-fields), whose
// sub-keys legitimately hold values of different shapes. The CRD created here
// mirrors that shape.
//
// Two configuration styles are exercised, both reported in the issue:
//
//   - nested object literals, which used to fail during plan with
//     "maps must only contain one type of element" and panic during apply
//   - values wrapped in tomap(), which planned as Map but applied as Object
//     and so failed with "Provider produced inconsistent result after apply"
//
// After each apply the test re-plans and requires the plan to be empty, which
// is what guards against the resource being replaced on every run.
func TestKubernetesManifest_OpenMap_HeterogeneousValues(t *testing.T) {
	ctx := context.Background()

	reattachInfo, err := provider.ServeTest(ctx, hclog.Default(), t)
	if err != nil {
		t.Errorf("Failed to create provider instance: %q", err)
	}

	kind := strings.Title(randString(8))
	plural := strings.ToLower(kind) + "s"
	group := "terraform.io"
	version := "v1"
	groupVersion := group + "/" + version
	crd := fmt.Sprintf("%s.%s", plural, group)

	name := strings.ToLower(randName())
	namespace := "default"

	tfvars := TFVARS{
		"name":          name,
		"namespace":     namespace,
		"kind":          kind,
		"plural":        plural,
		"group":         group,
		"group_version": groupVersion,
		"cr_version":    version,
	}

	crdStep := tfhelper.RequireNewWorkingDir(ctx, t)
	crdStep.SetReattachInfo(ctx, reattachInfo)
	defer func() {
		crdStep.Destroy(ctx)
		crdStep.Close()
		k8shelper.AssertResourceDoesNotExist(t, "apiextensions.k8s.io/v1", "customresourcedefinitions", crd)
	}()

	tfconfig := loadTerraformConfig(t, "OpenMapHeterogeneous/crd/test.tf", tfvars)
	crdStep.SetConfig(ctx, string(tfconfig))
	crdStep.Init(ctx)
	crdStep.Apply(ctx)
	k8shelper.AssertResourceExists(t, "apiextensions.k8s.io/v1", "customresourcedefinitions", crd)

	// wait for API to finish ingesting the CRD
	time.Sleep(5 * time.Second) //lintignore:R018

	// The kubelet block written as nested object literals, with sub-keys of
	// differing shapes alongside a scalar.
	t.Run("nested objects", func(t *testing.T) {
		reattachInfo, err := provider.ServeTest(ctx, hclog.Default(), t)
		if err != nil {
			t.Fatalf("Failed to create provider instance: %q", err)
		}

		step := tfhelper.RequireNewWorkingDir(ctx, t)
		step.SetReattachInfo(ctx, reattachInfo)
		defer func() {
			step.Destroy(ctx)
			step.Close()
			k8shelper.AssertResourceDoesNotExist(t, groupVersion, kind, name)
		}()

		tfconfig := loadTerraformConfig(t, "OpenMapHeterogeneous/test-cr-objects.tf", tfvars)
		step.SetConfig(ctx, string(tfconfig))
		step.Init(ctx)
		step.Apply(ctx)

		s, err := step.State(ctx)
		if err != nil {
			t.Fatalf("Failed to retrieve terraform state: %q", err)
		}
		tfstate := tfstatehelper.NewHelper(s)
		tfstate.AssertAttributeValues(t, tfstatehelper.AttributeValues{
			"kubernetes_manifest.test.object.metadata.name":      name,
			"kubernetes_manifest.test.object.metadata.namespace": namespace,
			"kubernetes_manifest.test.object.spec.kubelet.systemReserved": map[string]interface{}{
				"cpu":               interface{}("400m"),
				"memory":            interface{}("0.5Gi"),
				"ephemeral-storage": interface{}("1Gi"),
			},
			"kubernetes_manifest.test.object.spec.kubelet.evictionHard": map[string]interface{}{
				"memory.available": interface{}("0.5Gi"),
				"nodefs.available": interface{}("10%"),
			},
			"kubernetes_manifest.test.object.spec.kubelet.maxPods": json.Number("110"),
		})

		assertEmptyPlan(ctx, t, step)
	})

	// The same block built with tomap(), exactly as reported in the issue.
	t.Run("tomap values", func(t *testing.T) {
		reattachInfo, err := provider.ServeTest(ctx, hclog.Default(), t)
		if err != nil {
			t.Fatalf("Failed to create provider instance: %q", err)
		}

		step := tfhelper.RequireNewWorkingDir(ctx, t)
		step.SetReattachInfo(ctx, reattachInfo)
		defer func() {
			step.Destroy(ctx)
			step.Close()
			k8shelper.AssertResourceDoesNotExist(t, groupVersion, kind, name)
		}()

		tfconfig := loadTerraformConfig(t, "OpenMapHeterogeneous/test-cr-tomap.tf", tfvars)
		step.SetConfig(ctx, string(tfconfig))
		step.Init(ctx)
		step.Apply(ctx)

		s, err := step.State(ctx)
		if err != nil {
			t.Fatalf("Failed to retrieve terraform state: %q", err)
		}
		tfstate := tfstatehelper.NewHelper(s)
		tfstate.AssertAttributeValues(t, tfstatehelper.AttributeValues{
			"kubernetes_manifest.test.object.metadata.name":      name,
			"kubernetes_manifest.test.object.metadata.namespace": namespace,
			"kubernetes_manifest.test.object.spec.kubelet.kubeReserved": map[string]interface{}{
				"cpu":               interface{}("300m"),
				"memory":            interface{}("1Gi"),
				"ephemeral-storage": interface{}("1Gi"),
			},
			"kubernetes_manifest.test.object.spec.kubelet.evictionHard": map[string]interface{}{
				"memory.available": interface{}("0.5Gi"),
				"nodefs.available": interface{}("10%"),
			},
		})

		assertEmptyPlan(ctx, t, step)
	})
}
