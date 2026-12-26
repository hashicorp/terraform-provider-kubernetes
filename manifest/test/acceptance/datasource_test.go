// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

//go:build acceptance
// +build acceptance

package acceptance

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/provider"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/test/helper/kubernetes"

	tfstatehelper "github.com/hashicorp/terraform-provider-kubernetes/manifest/test/helper/state"
)

func TestDataSourceKubernetesResource_ConfigMap(t *testing.T) {
	ctx := context.Background()

	reattachInfo, err := provider.ServeTest(ctx, hclog.Default(), t)
	if err != nil {
		t.Errorf("Failed to create provider instance: %q", err)
	}

	name := randName()
	name2 := randName()
	namespace := randName()

	k8shelper.CreateNamespace(t, namespace)
	defer k8shelper.DeleteResource(t, namespace, kubernetes.NewGroupVersionResource("v1", "namespaces"))

	// STEP 1: Create a ConfigMap to use as a data source
	tf := tfhelper.RequireNewWorkingDir(ctx, t)
	tf.SetReattachInfo(ctx, reattachInfo)
	defer func() {
		tf.Destroy(ctx)
		tf.Close()
		k8shelper.AssertNamespacedResourceDoesNotExist(t, "v1", "configmaps", namespace, name)
	}()

	tfvars := TFVARS{
		"name":      name,
		"name2":     name2,
		"namespace": namespace,
	}
	tfconfig := loadTerraformConfig(t, "datasource/step1.tf", tfvars)
	tf.SetConfig(ctx, tfconfig)
	tf.Init(ctx)
	tf.Apply(ctx)

	k8shelper.AssertNamespacedResourceExists(t, "v1", "configmaps", namespace, name)

	// STEP 2: Create another ConfigMap using the ConfigMap from step 1 as a data source
	reattachInfo2, err := provider.ServeTest(ctx, hclog.Default(), t)
	if err != nil {
		t.Errorf("Failed to create additional provider instance: %q", err)
	}
	step2 := tfhelper.RequireNewWorkingDir(ctx, t)
	step2.SetReattachInfo(ctx, reattachInfo2)
	defer func() {
		step2.Destroy(ctx)
		step2.Close()
		k8shelper.AssertNamespacedResourceDoesNotExist(t, "v1", "configmaps", namespace, name2)
	}()

	tfconfig = loadTerraformConfig(t, "datasource/step2.tf", tfvars)
	step2.SetConfig(ctx, string(tfconfig))
	step2.Init(ctx)
	step2.Apply(ctx)

	s2, err := step2.State(ctx)
	if err != nil {
		t.Fatalf("Failed to retrieve terraform state: %q", err)
	}
	tfstate := tfstatehelper.NewHelper(s2)

	// check the data source
	tfstate.AssertAttributeValues(t, tfstatehelper.AttributeValues{
		"data.kubernetes_resource.test_config.object.data.TEST": "hello world",
	})
	// check the resource was created with the correct value
	tfstate.AssertAttributeValues(t, tfstatehelper.AttributeValues{
		"kubernetes_manifest.test_config2.object.data.TEST": "hello world",
	})
}

func TestDataSourceKubernetesResources(t *testing.T) {
	ctx := context.Background()

	reattachInfo, err := provider.ServeTest(ctx, hclog.Default(), t)
	if err != nil {
		t.Errorf("Failed to create provider instance: %q", err)
	}

	namespace := randName()

	k8shelper.CreateNamespace(t, namespace)
	defer k8shelper.DeleteResource(t, namespace, kubernetes.NewGroupVersionResource("v1", "namespaces"))

	// STEP 1: Create set of ConfigMaps to filter
	configMap1 := tfhelper.RequireNewWorkingDir(ctx, t)
	configMap1.SetReattachInfo(ctx, reattachInfo)
	name := randName()

	defer func() {
		configMap1.Destroy(ctx)
		configMap1.Close()

	}()

	cmVars1 := TFVARS{
		"name_prefix": name,
		"namespace":   namespace,
	}
	cmConfig1 := loadTerraformConfig(t, "datasource_plural/step1.tf", cmVars1)
	configMap1.SetConfig(ctx, cmConfig1)
	configMap1.Init(ctx)
	err = configMap1.Apply(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}

	// Step 2: filter using label_selector

	filter := tfhelper.RequireNewWorkingDir(ctx, t)
	filter.SetReattachInfo(ctx, reattachInfo)

	defer func() {
		filter.Destroy(ctx)
		filter.Close()
	}()

	filterVars := TFVARS{
		"label_selector": "test=terraform",
		"limit":          3,
		"namespace":      namespace,
	}
	filterConfig := loadTerraformConfig(t, "datasource_plural/step2.tf", filterVars)
	filter.SetConfig(ctx, filterConfig)
	filter.Init(ctx)
	err = filter.Apply(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}

	tfState, err := filter.State(ctx)
	if err != nil {
		t.Fatalf("Failed to retrieve terraform state: %q", err)
	}
	state := tfstatehelper.NewHelper(tfState)

	// check the data source
	state.AssertAttributeLen(t, "data.kubernetes_resources.example.objects", 3)
	state.AssertAttributeValues(t, tfstatehelper.AttributeValues{
		"data.kubernetes_resources.example.objects.0.metadata.labels.test": "terraform",
		"data.kubernetes_resources.example.objects.1.metadata.labels.test": "terraform",
		"data.kubernetes_resources.example.objects.2.metadata.labels.test": "terraform",
	})
}

func TestDataSourceKubernetesResource_CustomResource(t *testing.T) {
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

	// STEP 1: Create a CRD whose schema does not declare apiVersion, kind and metadata
	step1 := tfhelper.RequireNewWorkingDir(ctx, t)
	step1.SetReattachInfo(ctx, reattachInfo)
	defer func() {
		step1.Destroy(ctx)
		step1.Close()
		k8shelper.AssertResourceDoesNotExist(t, "apiextensions.k8s.io/v1", "customresourcedefinitions", crd)
	}()

	tfconfig := loadTerraformConfig(t, "CustomResourceDefinition/customresourcedefinition.tf", tfvars)
	step1.SetConfig(ctx, tfconfig)
	step1.Init(ctx)
	step1.Apply(ctx)
	k8shelper.AssertResourceExists(t, "apiextensions.k8s.io/v1", "customresourcedefinitions", crd)

	// wait for API to finish ingesting the CRD
	time.Sleep(5 * time.Second) //lintignore:R018

	// STEP 2: Create a custom resource to use as a data source
	reattachInfo2, err := provider.ServeTest(ctx, hclog.Default(), t)
	if err != nil {
		t.Errorf("Failed to create additional provider instance: %q", err)
	}
	step2 := tfhelper.RequireNewWorkingDir(ctx, t)
	step2.SetReattachInfo(ctx, reattachInfo2)
	defer func() {
		step2.Destroy(ctx)
		step2.Close()
		k8shelper.AssertResourceDoesNotExist(t, groupVersion, kind, name)
	}()

	tfconfig = loadTerraformConfig(t, "CustomResource/custom_resource.tf", tfvars)
	step2.SetConfig(ctx, tfconfig)
	step2.Init(ctx)
	step2.Apply(ctx)

	// STEP 3: Read the custom resource using both data sources
	step3 := tfhelper.RequireNewWorkingDir(ctx, t)
	step3.SetReattachInfo(ctx, reattachInfo2)
	defer func() {
		step3.Destroy(ctx)
		step3.Close()
	}()

	tfconfig = loadTerraformConfig(t, "datasource-customresource/test.tf", tfvars)
	step3.SetConfig(ctx, tfconfig)
	step3.Init(ctx)
	err = step3.Apply(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}

	s3, err := step3.State(ctx)
	if err != nil {
		t.Fatalf("Failed to retrieve terraform state: %q", err)
	}
	tfstate := tfstatehelper.NewHelper(s3)

	tfstate.AssertAttributeLen(t, "data.kubernetes_resources.test.objects", 1)
	tfstate.AssertAttributeValues(t, tfstatehelper.AttributeValues{
		"data.kubernetes_resource.test.object.apiVersion":             groupVersion,
		"data.kubernetes_resource.test.object.kind":                   kind,
		"data.kubernetes_resource.test.object.metadata.name":          name,
		"data.kubernetes_resource.test.object.metadata.namespace":     namespace,
		"data.kubernetes_resource.test.object.data":                   "this is a test",
		"data.kubernetes_resources.test.objects.0.apiVersion":         groupVersion,
		"data.kubernetes_resources.test.objects.0.kind":               kind,
		"data.kubernetes_resources.test.objects.0.metadata.name":      name,
		"data.kubernetes_resources.test.objects.0.metadata.namespace": namespace,
		"data.kubernetes_resources.test.objects.0.data":               "this is a test",
	})
}
