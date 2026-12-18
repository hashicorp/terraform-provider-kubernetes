// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	k8sv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

// Configs read the target ConfigMap via data.kubernetes_config_map_v1 with depends_on so
// metadata.0.resource_version stays unchanged across no-op steps. Using the mux factories
// serves both the data source and the Framework resource as the binary does.
const (
	configMapV1DataResourceName = "kubernetes_config_map_v1_data.test"
	configMapV1DataLiveName     = "data.kubernetes_config_map_v1.live"

	configMapV1DataOtherManager = "tf-acc-other"
)

var configMapV1DataLiveResourceVersionPath = tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("resource_version")

func testAccConfigMapV1DataName() string {
	return fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))
}

// testAccConfigMapV1DataCreateFixture creates the pre-existing ConfigMap the resource manages,
// and its namespace unless that is "default". Cleanup deletes both even when a step fails.
func testAccConfigMapV1DataCreateFixture(t *testing.T, namespace, name string) {
	t.Helper()
	ctx := context.Background()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	if namespace != metav1.NamespaceDefault {
		ns := &k8sv1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
		if _, err := conn.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil {
			t.Fatalf("creating namespace %q: %s", namespace, err)
		}
		t.Cleanup(func() {
			_ = conn.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{})
		})
	}
	cm := &k8sv1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	if _, err := conn.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
		t.Fatalf("creating ConfigMap %s/%s: %s", namespace, name, err)
	}
	t.Cleanup(func() {
		_ = conn.CoreV1().ConfigMaps(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	})
}

// testAccConfigMapV1DataApplyAs server-side applies data as manager, the way another client
// would. force takes ownership of keys Terraform holds.
func testAccConfigMapV1DataApplyAs(t *testing.T, namespace, name, manager string, data map[string]string, force bool) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
		"data":       data,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.CoreV1().ConfigMaps(namespace).Patch(context.Background(), name, k8stypes.ApplyPatchType, body,
		metav1.PatchOptions{FieldManager: manager, Force: ptr.To(force)})
	if err != nil {
		t.Fatalf("applying ConfigMap %s/%s as %q: %s", namespace, name, manager, err)
	}
}

// testAccConfigMapV1DataRemoveKey deletes a key out of band with a JSON patch.
func testAccConfigMapV1DataRemoveKey(t *testing.T, namespace, name, key string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := fmt.Sprintf(`[{"op":"remove","path":"/data/%s"}]`, key)
	_, err = conn.CoreV1().ConfigMaps(namespace).Patch(context.Background(), name, k8stypes.JSONPatchType, []byte(patch),
		metav1.PatchOptions{FieldManager: configMapV1DataOtherManager})
	if err != nil {
		t.Fatalf("removing key %q from ConfigMap %s/%s: %s", key, namespace, name, err)
	}
}

func testAccConfigMapV1DataDeleteConfigMap(t *testing.T, namespace, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.CoreV1().ConfigMaps(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("deleting ConfigMap %s/%s: %s", namespace, name, err)
	}
}

func testAccGetConfigMapV1Data(namespace, name string) (*k8sv1.ConfigMap, error) {
	conn, err := mainClientset()
	if err != nil {
		return nil, err
	}
	return conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
}

// testAccCheckConfigMapV1DataLive asserts the live data of any ConfigMap, including keys the
// resource filters out of state, and ConfigMaps no longer in the configuration.
func testAccCheckConfigMapV1DataLive(namespace, name string, expected map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		cm, err := testAccGetConfigMapV1Data(namespace, name)
		if err != nil {
			return err
		}
		if !maps.Equal(cm.Data, expected) {
			return fmt.Errorf("ConfigMap %s/%s: expected data %v, got %v", namespace, name, expected, cm.Data)
		}
		return nil
	}
}

// testAccCheckConfigMapV1DataManagedBy asserts the exact data keys a field manager owns on the
// live object. No state attribute records ownership.
func testAccCheckConfigMapV1DataManagedBy(namespace, name, manager string, expected []string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		cm, err := testAccGetConfigMapV1Data(namespace, name)
		if err != nil {
			return err
		}
		var got []string
		for _, mf := range cm.ManagedFields {
			if mf.Manager != manager || mf.FieldsV1 == nil {
				continue
			}
			var fields map[string]any
			if err := json.Unmarshal(mf.FieldsV1.GetRawBytes(), &fields); err != nil {
				return err
			}
			data, _ := fields["f:data"].(map[string]any)
			for k := range data {
				got = append(got, strings.TrimPrefix(k, "f:"))
			}
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(expected))
		if !slices.Equal(got, want) {
			return fmt.Errorf("ConfigMap %s/%s: expected %q to manage data keys %v, got %v", namespace, name, manager, want, got)
		}
		return nil
	}
}

// testAccCheckConfigMapV1DataDestroy checks what destroy left on the pre-existing ConfigMap:
// exactly remaining, the keys owned by other managers. A nil remaining means the ConfigMap
// must not exist. Fixture cleanup is done by t.Cleanup, so a failed check does not leak.
// CheckDestroy receives the state from before destroy, so only the live object is checked.
func testAccCheckConfigMapV1DataDestroy(namespace, name string, remaining map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		cm, err := testAccGetConfigMapV1Data(namespace, name)
		if apierrors.IsNotFound(err) {
			if remaining == nil {
				return nil
			}
			return fmt.Errorf("ConfigMap %s/%s was deleted; destroy must only release data keys", namespace, name)
		}
		if err != nil {
			return err
		}
		if remaining == nil {
			return fmt.Errorf("ConfigMap %s/%s exists, expected it not to", namespace, name)
		}
		if !maps.Equal(cm.Data, remaining) {
			return fmt.Errorf("ConfigMap %s/%s after destroy: expected data %v, got %v", namespace, name, remaining, cm.Data)
		}
		return nil
	}
}

func TestAccKubernetesConfigMapV1Data_basic(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "field_manager", "tftest"),
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("id"), knownvalue.StringExact(namespace+"/"+name)),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact(namespace)),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{})),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("force"), knownvalue.Null()),
				},
			},
			{
				Config: testAccConfigMapV1DataConfig_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.test1", "one"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.test2", "two"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "field_manager", "tftest"),
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"test1": "one", "test2": "two"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest", []string{"test1", "test2"}),
				),
			},
			{
				Config: testAccConfigMapV1DataConfig_modified(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.%", "2"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.test1", "one"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.test3", "three"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "field_manager", "tftest"),
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"test1": "one", "test3": "three"}),
				),
			},
			{
				Config: testAccConfigMapV1DataConfig_empty(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "metadata.0.name", name),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "data.%", "0"),
					resource.TestCheckResourceAttr(configMapV1DataResourceName, "field_manager", "tftest"),
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{})),
				},
			},
		},
	})
}

func TestAccKubernetesConfigMapV1Data_validation(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, nil),
		Steps: []resource.TestStep{
			{
				Config:      testAccConfigMapV1DataConfig_empty(name),
				ExpectError: regexp.MustCompile(`The\s+ConfigMap\s+.*\s+does\s+not\s+exist`),
			},
		},
	})
}

func TestAccKubernetesConfigMapV1Data_complete(t *testing.T) {
	namespace := testAccConfigMapV1DataName()
	name := testAccConfigMapV1DataName()
	sameResourceVersion := statecheck.CompareValue(compare.ValuesSame())

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
			testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"external": "keep"}, false)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		// Changing field_manager does not release the previous manager's keys, so
		// "tftest-complete" still co-owns them and destroy leaves them in place.
		CheckDestroy: testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"external": "keep", "a": "10", "c": "3"}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_completeRequired(namespace, name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("id"), knownvalue.StringExact(namespace+"/"+name)),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("metadata"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"name":      knownvalue.StringExact(name),
							"namespace": knownvalue.StringExact(namespace),
						}),
					})),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("1"),
					})),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("force"), knownvalue.Null()),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("Terraform")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"external": "keep", "a": "1"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
				),
			},
			{
				Config: testAccConfigMapV1DataConfig_complete(namespace, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("1"),
						"b": knownvalue.StringExact("2"),
					})),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("force"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest-complete")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"external": "keep", "a": "1", "b": "2"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-complete", []string{"a", "b"}),
				),
			},
			{
				Config: testAccConfigMapV1DataConfig_completeDataUpdated(namespace, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("10"),
						"c": knownvalue.StringExact("3"),
					})),
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"external": "keep", "a": "10", "c": "3"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-complete", []string{"a", "c"}),
					// force took "a" over from the first step's manager.
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", nil),
				),
			},
			{
				// force alone changes nothing on the server.
				Config: testAccConfigMapV1DataConfig_completeForceFalse(namespace, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("force"), knownvalue.Bool(false)),
					sameResourceVersion.AddStateValue(configMapV1DataLiveName, configMapV1DataLiveResourceVersionPath),
				},
			},
			{
				Config: testAccConfigMapV1DataConfig_completeFieldManagerUpdated(namespace, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest-complete-2")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"external": "keep", "a": "10", "c": "3"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-complete-2", []string{"a", "c"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-complete", []string{"a", "c"}),
				),
			},
			{
				// Omitting field_manager defaults back to "Terraform" in place.
				Config: testAccConfigMapV1DataConfig_completeFieldManagerDefault(namespace, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("Terraform")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"external": "keep", "a": "10", "c": "3"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a", "c"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-complete-2", []string{"a", "c"}),
				),
			},
		},
	})
}

// Changing metadata.name or metadata.namespace replaces the resource: the old ConfigMap's
// keys are released before the new one's are applied.
func TestAccKubernetesConfigMapV1Data_replace(t *testing.T) {
	namespace := testAccConfigMapV1DataName()
	name := testAccConfigMapV1DataName()
	newName := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, "default", name)
			testAccConfigMapV1DataCreateFixture(t, "default", newName)
			testAccConfigMapV1DataCreateFixture(t, namespace, newName)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy("default", newName, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_nameOnly(name),
				Check:  testAccCheckConfigMapV1DataLive("default", name, map[string]string{"a": "1"}),
			},
			{
				Config: testAccConfigMapV1DataConfig_nameOnly(newName),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive("default", name, map[string]string{}),
					testAccCheckConfigMapV1DataLive("default", newName, map[string]string{"a": "1"}),
				),
			},
			{
				Config: testAccConfigMapV1DataConfig_namespaced(namespace, newName),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("id"), knownvalue.StringExact(namespace+"/"+newName)),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive("default", newName, map[string]string{}),
					testAccCheckConfigMapV1DataLive(namespace, newName, map[string]string{"a": "1"}),
				),
			},
			{
				// Omitting namespace defaults back to "default", triggering replacement.
				Config: testAccConfigMapV1DataConfig_nameOnly(newName),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("metadata").AtSliceIndex(0).AtMapKey("namespace"), knownvalue.StringExact("default")),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, newName, map[string]string{}),
					testAccCheckConfigMapV1DataLive("default", newName, map[string]string{"a": "1"}),
				),
			},
		},
	})
}

// A key another manager owns with a different value conflicts unless force is true; force
// takes ownership, so destroy then removes the key.
func TestAccKubernetesConfigMapV1Data_conflict(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	conflictError := regexp.MustCompile(`Field\s+manager\s+conflict`)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
			testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"a": "X", "external": "E"}, false)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"external": "E"}),
		Steps: []resource.TestStep{
			{
				Config:      testAccConfigMapV1DataConfig_withoutLive(name),
				ExpectError: conflictError,
			},
			{
				Config:      testAccConfigMapV1DataConfig_withoutLiveForceFalse(name),
				ExpectError: conflictError,
			},
			{
				Config: testAccConfigMapV1DataConfig_withoutLiveForce(name),
				ConfigStateChecks: []statecheck.StateCheck{
					// The other manager's key stays out of state.
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("1"),
					})),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1", "external": "E"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, configMapV1DataOtherManager, []string{"external"}),
				),
			},
		},
	})
}

// The same value applied by another manager is shared, not a conflict. Destroy releases only
// Terraform's ownership, so the shared key survives.
func TestAccKubernetesConfigMapV1Data_sharedOwnership(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
			testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"a": "1"}, false)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"a": "1"}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_nameOnly(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, configMapV1DataOtherManager, []string{"a"}),
				),
			},
		},
	})
}

// A managed key deleted out of band is planned back and restored.
func TestAccKubernetesConfigMapV1Data_driftDeletedKey(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_twoKeys(name),
			},
			{
				PreConfig: func() { testAccConfigMapV1DataRemoveKey(t, namespace, name, "a") },
				Config:    testAccConfigMapV1DataConfig_twoKeys(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1", "b": "2"}),
			},
		},
	})
}

// Another manager force-takes a managed key and changes its value. Refresh shows the live
// value, the update conflicts and keeps the prior state, and force wins it back.
func TestAccKubernetesConfigMapV1Data_driftChangedValue(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_nameOnly(name),
			},
			{
				PreConfig: func() {
					testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"a": "X"}, true)
				},
				Config:      testAccConfigMapV1DataConfig_nameOnly(name),
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config:             testAccConfigMapV1DataConfig_nameOnly(name),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data").AtMapKey("a"), knownvalue.StringExact("1")),
					},
				},
			},
			{
				Config: testAccConfigMapV1DataConfig_nameOnlyForce(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
				),
			},
		},
	})
}

// A key this field manager owns but the configuration lacks, for example applied by another
// resource with the same default manager, is refreshed into state and planned for removal.
func TestAccKubernetesConfigMapV1Data_managedKeyNotInConfig(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_nameOnly(name),
			},
			{
				PreConfig: func() {
					testAccConfigMapV1DataApplyAs(t, namespace, name, "Terraform", map[string]string{"a": "1", "z": "26"}, false)
				},
				Config: testAccConfigMapV1DataConfig_nameOnly(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1"}),
			},
		},
	})
}

// With -refresh=false the plan cannot see that another manager took a key, so enabling
// force must still re-apply and reclaim it.
func TestAccKubernetesConfigMapV1Data_forceReclaimsWithoutRefresh(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_withoutLive(name),
			},
			{
				PreConfig: func() {
					testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"a": "X"}, true)
				},
				Config: testAccConfigMapV1DataConfig_withoutLiveForce(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, "Terraform", []string{"a"}),
					testAccCheckConfigMapV1DataManagedBy(namespace, name, configMapV1DataOtherManager, nil),
				),
			},
		},
	})
}

// `key = null` is never sent and stays null in state. A null key another manager owns stays
// invisible.
func TestAccKubernetesConfigMapV1Data_nullValue(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	nullData := knownvalue.MapExact(map[string]knownvalue.Check{
		"a": knownvalue.StringExact("1"),
		"b": knownvalue.Null(),
	})

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"b": "X"}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_nullValue(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), nullData),
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1"}),
			},
			{
				Config: testAccConfigMapV1DataConfig_twoKeys(name),
				Check:  testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1", "b": "2"}),
			},
			{
				Config: testAccConfigMapV1DataConfig_nullValue(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), nullData),
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "1"}),
			},
			{
				PreConfig: func() {
					testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"b": "X"}, false)
				},
				Config:   testAccConfigMapV1DataConfig_nullValue(name),
				PlanOnly: true,
			},
			{
				// Only a null element: nothing is sent, "a" is released, and the other
				// manager's "b" stays out of state.
				Config: testAccConfigMapV1DataConfig_onlyNull(name),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"b": knownvalue.Null(),
					})),
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"b": "X"}),
			},
		},
	})
}

// Values unknown at plan time: a data element, force and field_manager, then the whole map.
func TestAccKubernetesConfigMapV1Data_unknownValues(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{}),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_unknownElement(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(configMapV1DataResourceName, tfjsonpath.New("data").AtMapKey("a")),
						plancheck.ExpectUnknownValue(configMapV1DataResourceName, tfjsonpath.New("force")),
						plancheck.ExpectUnknownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("1"),
					})),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("force"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("field_manager"), knownvalue.StringExact("tftest-unknown")),
				},
				Check: testAccCheckConfigMapV1DataManagedBy(namespace, name, "tftest-unknown", []string{"a"}),
			},
			{
				Config: testAccConfigMapV1DataConfig_unknownMap(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(configMapV1DataResourceName, tfjsonpath.New("data")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(configMapV1DataResourceName, tfjsonpath.New("data"), knownvalue.MapExact(map[string]knownvalue.Check{
						"a": knownvalue.StringExact("2"),
						"b": knownvalue.StringExact("3"),
					})),
				},
				Check: testAccCheckConfigMapV1DataLive(namespace, name, map[string]string{"a": "2", "b": "3"}),
			},
		},
	})
}

func TestAccKubernetesConfigMapV1Data_deletedConfigMap(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, nil),
		Steps: []resource.TestStep{
			{
				Config: testAccConfigMapV1DataConfig_withoutLive(name),
			},
			{
				PreConfig: func() { testAccConfigMapV1DataDeleteConfigMap(t, namespace, name) },
				Config:    testAccConfigMapV1DataConfig_withoutLive(name),
				PlanOnly:  true,
			},
			{
				Config:      testAccConfigMapV1DataConfig_withoutLiveUpdated(name),
				ExpectError: regexp.MustCompile(`The\s+ConfigMap\s+.*\s+does\s+not\s+exist`),
			},
		},
	})
}

// A no-refresh plan shows the failed change again only if the failed update did not overwrite state.
func TestAccKubernetesConfigMapV1Data_failedUpdateKeepsPriorState(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()
	initial := testAccConfigMapV1DataConfig_withoutLive(name)
	updated := testAccConfigMapV1DataConfig_withoutLiveTwoKeys(name)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccConfigMapV1DataCreateFixture(t, namespace, name)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, map[string]string{"b": "X"}),
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: initial},
			{
				PreConfig: func() {
					testAccConfigMapV1DataApplyAs(t, namespace, name, configMapV1DataOtherManager, map[string]string{"b": "X"}, false)
				},
				Config:      updated,
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config:             updated,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPreRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(configMapV1DataResourceName, plancheck.ResourceActionUpdate)},
				},
			},
		},
	})
}

func TestAccKubernetesConfigMapV1Data_schemaValidation(t *testing.T) {
	namespace := "default"
	name := testAccConfigMapV1DataName()

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckConfigMapV1DataDestroy(namespace, name, nil),
		Steps: []resource.TestStep{
			{
				Config:      testAccConfigMapV1DataConfig_noMetadata(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)metadata.*required|required.*metadata`),
			},
			{
				Config:      testAccConfigMapV1DataConfig_twoMetadata(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)metadata.*at\s+most\s+1`),
			},
			{
				Config:      testAccConfigMapV1DataConfig_noData(name),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Missing\s+required\s+argument.*"data"`),
			},
			{
				Config:      testAccConfigMapV1DataConfig_noName(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Missing\s+required\s+argument.*"name"`),
			},
		},
	})
}

func testAccConfigMapV1DataConfig_empty(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data          = {}
  field_manager = "tftest"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_basic(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "test1" = "one"
    "test2" = "two"
  }
  field_manager = "tftest"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_modified(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "test1" = "one"
    "test3" = "three"
  }
  field_manager = "tftest"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_completeRequired(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "1"
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_complete(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "1"
    "b" = "2"
  }
  force         = true
  field_manager = "tftest-complete"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_completeDataUpdated(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "10"
    "c" = "3"
  }
  force         = true
  field_manager = "tftest-complete"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_completeForceFalse(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "10"
    "c" = "3"
  }
  force         = false
  field_manager = "tftest-complete"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_completeFieldManagerUpdated(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "10"
    "c" = "3"
  }
  force         = false
  field_manager = "tftest-complete-2"
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_completeFieldManagerDefault(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "10"
    "c" = "3"
  }
  force = false
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_nameOnly(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_nameOnlyUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "2"
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_nameOnlyForce(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
  force = true
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_nameOnlyForceFalse(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
  force = false
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_namespaced(namespace, name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name      = %q
    namespace = %q
  }
  data = {
    "a" = "1"
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name      = %q
    namespace = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, namespace, name, namespace)
}

func testAccConfigMapV1DataConfig_withoutLiveForceFalse(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
  force = false
}
`, name)
}

func testAccConfigMapV1DataConfig_twoKeys(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
    "b" = "2"
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_nullValue(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
    "b" = null
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_unknownElement(name string) string {
	return fmt.Sprintf(`resource "terraform_data" "value" {
  input = "1"
}

resource "terraform_data" "force" {
  input = true
}

resource "terraform_data" "manager" {
  input = "tftest-unknown"
}

resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = terraform_data.value.output
  }
  force         = terraform_data.force.output
  field_manager = terraform_data.manager.output
}
`, name)
}

func testAccConfigMapV1DataConfig_unknownMap(name string) string {
	return fmt.Sprintf(`resource "terraform_data" "value" {
  input = "1"
}

resource "terraform_data" "force" {
  input = true
}

resource "terraform_data" "manager" {
  input = "tftest-unknown"
}

resource "terraform_data" "map" {
  input = {
    "a" = "2"
    "b" = "3"
  }
}

resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data          = terraform_data.map.output
  force         = terraform_data.force.output
  field_manager = terraform_data.manager.output
}
`, name)
}

func testAccConfigMapV1DataConfig_withoutLive(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
}
`, name)
}

func testAccConfigMapV1DataConfig_withoutLiveUpdated(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "2"
  }
}
`, name)
}

func testAccConfigMapV1DataConfig_withoutLiveTwoKeys(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
    "b" = "2"
  }
}
`, name)
}

func testAccConfigMapV1DataConfig_emptyWithoutLive(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {}
}
`, name)
}

func testAccConfigMapV1DataConfig_withoutLiveForce(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
  force = true
}
`, name)
}

func testAccConfigMapV1DataConfig_onlyNull(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  data = {
    "b" = null
  }
}

data "kubernetes_config_map_v1" "live" {
  metadata {
    name = %q
  }
  depends_on = [kubernetes_config_map_v1_data.test]
}
`, name, name)
}

func testAccConfigMapV1DataConfig_noMetadata() string {
	return `resource "kubernetes_config_map_v1_data" "test" {
  data = {
    "a" = "1"
  }
}
`
}

func testAccConfigMapV1DataConfig_twoMetadata(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
  metadata {
    name = %q
  }
  data = {
    "a" = "1"
  }
}
`, name, name)
}

func testAccConfigMapV1DataConfig_noData(name string) string {
	return fmt.Sprintf(`resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    name = %q
  }
}
`, name)
}

func testAccConfigMapV1DataConfig_noName() string {
	return `resource "kubernetes_config_map_v1_data" "test" {
  metadata {
    namespace = "default"
  }
  data = {
    "a" = "1"
  }
}
`
}
