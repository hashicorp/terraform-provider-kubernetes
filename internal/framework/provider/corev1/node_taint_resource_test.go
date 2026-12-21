// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/kubernetes/pkg/util/taints"
	"k8s.io/utils/ptr"
)

const (
	nodeTaintAddress = "kubernetes_node_taint.test"

	fieldManager = "tf-taint-test"
	taintKey     = "node-role.kubernetes.io/test"
	taintValue   = "true"
	taintEffect  = "PreferNoSchedule"

	// outOfBandFieldManager edits node taints the way another client would.
	outOfBandFieldManager = "tf-acc-out-of-band"
	// nodeTaintDefaultFieldManager is the field_manager default.
	nodeTaintDefaultFieldManager = "Terraform"
)

// Every test here edits the taints of the same node, and spec.taints is an atomic list owned
// by one field manager at a time, so none of them run in parallel.

func TestAccKubernetesResourceNodeTaint_basic(t *testing.T) {
	resourceName := "kubernetes_node_taint.test"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			// The first step omits force and field_manager. Whatever owned spec.taints
			// before this test would make that apply conflict, so hand it to the default.
			testAccNodeTaintTakeOwnership(t, testAccFirstNodeName(t), nodeTaintDefaultFieldManager)
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesNodeTaintConfig_required(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					testAccCheckNodeTaintLive(resourceName, taintKey, taintValue, taintEffect),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.name"),
					resource.TestCheckResourceAttr(resourceName, "taint.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", taintEffect),
					resource.TestCheckResourceAttr(resourceName, "field_manager", nodeTaintDefaultFieldManager),
					resource.TestCheckNoResourceAttr(resourceName, "force"),
				),
			},
			{
				Config: testAccKubernetesNodeTaintConfig_basic(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.name"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", taintEffect),
					resource.TestCheckResourceAttr(resourceName, "field_manager", fieldManager),
					resource.TestCheckResourceAttr(resourceName, "force", "true"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"),
						knownvalue.StringRegexp(regexp.MustCompile(`^[^,]+,`+regexp.QuoteMeta(taintKey+"="+taintValue+":"+taintEffect)+`$`))),
				},
			},
			// Step 1 and 2 apply the same taint, so both field managers own it; changing it
			// needs force.
			{
				Config: testAccKubernetesNodeTaintConfig_basicUpdated(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					testAccCheckNodeTaintLive(resourceName, taintKey, "false", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", "false"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", fieldManager),
					resource.TestCheckResourceAttr(resourceName, "force", "true"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"),
						knownvalue.StringRegexp(regexp.MustCompile(`^[^,]+,`+regexp.QuoteMeta(taintKey+"=false:NoSchedule")+`$`))),
				},
			},
			{
				Config: testAccKubernetesNodeTaintConfig_basicUpdatedNoForce(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					testAccCheckNodeTaintLive(resourceName, taintKey, "false", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "field_manager", fieldManager),
					resource.TestCheckResourceAttr(resourceName, "force", "false"),
				),
			},
			// Omitting force after it was false keeps false: both send force=false.
			{
				Config: testAccKubernetesNodeTaintConfig_basicUpdatedOmitForce(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckNodeTaintLive(resourceName, taintKey, "false", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "force", "false"),
				),
			},
		},
	})
}

func TestAccKubernetesResourceNodeTaint_MultipleBasic(t *testing.T) {
	resourceName := "kubernetes_node_taint.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesNodeTaintConfig_multipleBasic(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.name"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey+"-1"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", taintEffect),
					resource.TestCheckResourceAttr(resourceName, "taint.1.key", taintKey+"-2"),
					resource.TestCheckResourceAttr(resourceName, "taint.1.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.1.effect", taintEffect),
					resource.TestCheckResourceAttr(resourceName, "taint.2.key", taintKey+"-3"),
					resource.TestCheckResourceAttr(resourceName, "taint.2.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.2.effect", taintEffect),
				),
			},
			{
				Config: testAccKubernetesNodeTaintConfig_updateTaint(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.name"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey+"-1"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.1.key", taintKey+"-2"),
					resource.TestCheckResourceAttr(resourceName, "taint.1.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.1.effect", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.2.key", taintKey+"-3"),
					resource.TestCheckResourceAttr(resourceName, "taint.2.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.2.effect", taintEffect),
				),
			},
			{
				Config: testAccKubernetesNodeTaintConfig_removeTaint(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(resourceName),
					resource.TestCheckResourceAttrSet(resourceName, "metadata.0.name"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.key", taintKey+"-1"),
					resource.TestCheckResourceAttr(resourceName, "taint.0.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.0.effect", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.1.key", taintKey+"-2"),
					resource.TestCheckResourceAttr(resourceName, "taint.1.value", taintValue),
					resource.TestCheckResourceAttr(resourceName, "taint.1.effect", "NoSchedule"),
					resource.TestCheckResourceAttr(resourceName, "taint.#", "2"),
				),
			},
		},
	})
}

// TestAccKubernetesResourceNodeTaint_nodeDeleted covers the node being deleted outside
// Terraform. As in SDKv2, Read warns and keeps state rather than removing the resource, so
// the plan stays empty instead of planning a create. A changed config then reaches Update,
// which fails to read the node, and destroy succeeds without it.
//
// The test creates its own Node object: deleting the cluster's real node would evict its
// pods. Nothing runs a kubelet for it, so it is never Ready; the NoSchedule taint keeps pods
// off it in the meantime.
func TestAccKubernetesResourceNodeTaint_nodeDeleted(t *testing.T) {
	nodeName := fmt.Sprintf("tf-acc-test-%s", acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum))

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCreateNode(t, nodeName)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesNodeTaintConfig_namedNode(nodeName, "NoSchedule"),
				Check:  testAccCheckNodeTaintLive(nodeTaintAddress, taintKey, taintValue, "NoSchedule"),
			},
			{
				PreConfig: func() {
					testAccDeleteNode(t, nodeName)
				},
				Config: testAccKubernetesNodeTaintConfig_namedNode(nodeName, "NoSchedule"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(nodeTaintAddress, tfjsonpath.New("taint"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"key":    knownvalue.StringExact(taintKey),
							"value":  knownvalue.StringExact(taintValue),
							"effect": knownvalue.StringExact("NoSchedule"),
						}),
					})),
				},
			},
			{
				Config:      testAccKubernetesNodeTaintConfig_namedNode(nodeName, "PreferNoSchedule"),
				ExpectError: regexp.MustCompile(`nodes\s+"` + nodeName + `"\s+not\s+found`),
			},
		},
	})
}

// TestAccKubernetesResourceNodeTaint_taintsRemovedOutOfBand covers the other half of SDKv2's
// Read: when the node has no taints left at all, the resource is removed from state and the
// next plan creates it again.
func TestAccKubernetesResourceNodeTaint_taintsRemovedOutOfBand(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesNodeTaintConfig_basic(),
			},
			{
				PreConfig: func() {
					testAccNodeTaintApplyOutOfBand(t, testAccFirstNodeName(t), outOfBandFieldManager, []v1.Taint{})
				},
				Config: testAccKubernetesNodeTaintConfig_basic(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(nodeTaintAddress),
					testAccCheckNodeTaintLive(nodeTaintAddress, taintKey, taintValue, taintEffect),
				),
			},
		},
	})
}

// TestAccKubernetesResourceNodeTaint_outOfBandTaint covers Read reporting every taint on the
// node, as SDKv2 did: a taint another client adds shows up as drift, and the next apply
// replaces the whole (atomic) list with the configured one.
func TestAccKubernetesResourceNodeTaint_outOfBandTaint(t *testing.T) {
	extra := v1.Taint{Key: "example.com/out-of-band", Value: "x", Effect: v1.TaintEffectPreferNoSchedule}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccKubernetesNodeTaintConfig_basic(),
			},
			{
				PreConfig: func() {
					testAccNodeTaintApplyOutOfBand(t, testAccFirstNodeName(t), outOfBandFieldManager, []v1.Taint{
						{Key: taintKey, Value: taintValue, Effect: taintEffect},
						extra,
					})
				},
				Config: testAccKubernetesNodeTaintConfig_basic(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nodeTaintAddress, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nodeTaintAddress, "taint.#", "1"),
					testAccCheckNodeTaintLive(nodeTaintAddress, taintKey, taintValue, taintEffect),
					testAccCheckNodeTaintAbsent(nodeTaintAddress, extra.Key),
				),
			},
		},
	})
}

// TestAccKubernetesResourceNodeTaint_conflict covers server-side apply ownership: without
// force, taints owned by another field manager fail with SDKv2's conflict message; with
// force they are taken over.
func TestAccKubernetesResourceNodeTaint_conflict(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccNodeTaintApplyOutOfBand(t, testAccFirstNodeName(t), outOfBandFieldManager, []v1.Taint{})
		},
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		CheckDestroy:             testAccKubernetesNodeTaintDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesNodeTaintConfig_updateTaint(),
				ExpectError: regexp.MustCompile(`Field\s+manager\s+conflict`),
			},
			{
				Config: testAccKubernetesNodeTaintConfig_multipleBasic(),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccKubernetesNodeTaintExists(nodeTaintAddress),
					resource.TestCheckResourceAttr(nodeTaintAddress, "taint.#", "3"),
				),
			},
		},
	})
}

func TestAccKubernetesResourceNodeTaint_duplicateTaintKey(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesNodeTaintConfig_duplicateKey(),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`duplicate\s+taint\s+key\s+"` + regexp.QuoteMeta(taintKey) + `":\s+taint\s+keys\s+must\s+be\s+unique`),
			},
		},
	})
}

func TestAccKubernetesResourceNodeTaint_fieldManagerWhitespace(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testAccKubernetesNodeTaintConfig_fieldManager("my-node", "   "),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must\s+not\s+be\s+empty\s+or\s+whitespace`),
			},
		},
	})
}

func TestAccKubernetesResourceNodeTaint_missingMetadata(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `resource "kubernetes_node_taint" "test" {
  taint {
    key    = "example.com/key"
    value  = "v"
    effect = "NoSchedule"
  }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Block\s+metadata\s+must\s+have\s+a\s+configuration\s+value`),
			},
		},
	})
}

func TestAccKubernetesResourceNodeTaint_missingTaint(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `resource "kubernetes_node_taint" "test" {
  metadata {
    name = "my-node"
  }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Block\s+taint\s+must\s+have\s+a\s+configuration\s+value`),
			},
		},
	})
}

// Helpers

func testAccFirstNodeName(t *testing.T) string {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := conn.CoreV1().Nodes().List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Items) == 0 {
		t.Fatal("the cluster has no nodes")
	}
	return nodes.Items[0].Name
}

// testAccNodeTaintApplyOutOfBand server-side applies the node's whole taint list as another
// client would, forcing ownership of it.
func testAccNodeTaintApplyOutOfBand(t *testing.T, nodeName, manager string, nodeTaints []v1.Taint) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	patch := map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": nodeName},
		"spec":       map[string]any{"taints": nodeTaints},
	}
	body, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.CoreV1().Nodes().Patch(context.Background(), nodeName, k8stypes.ApplyPatchType, body, metav1.PatchOptions{
		FieldManager: manager,
		Force:        ptr.To(true),
	})
	if err != nil {
		t.Fatal(err)
	}
}

// testAccNodeTaintTakeOwnership hands the node's (empty) taint list to manager, so a config
// without force does not conflict with whichever test or client last applied it.
func testAccNodeTaintTakeOwnership(t *testing.T, nodeName, manager string) {
	t.Helper()
	testAccNodeTaintApplyOutOfBand(t, nodeName, manager, []v1.Taint{})
}

func testAccCreateNode(t *testing.T, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := conn.CoreV1().Nodes().Create(context.Background(), node, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := conn.CoreV1().Nodes().Delete(context.Background(), name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("deleting node %s: %s", name, err)
		}
	})
}

func testAccDeleteNode(t *testing.T, name string) {
	t.Helper()
	conn, err := mainClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.CoreV1().Nodes().Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
}

func testAccKubernetesCheckNodeTaint(rs *terraform.ResourceState) error {
	nodeName, taint, err := idToNodeTaint(rs.Primary.ID)
	if err != nil {
		return fmt.Errorf("failed to parse id: %s", rs.Primary.ID)
	}

	conn, err := mainClientset()
	if err != nil {
		return err
	}
	ctx := context.Background()

	node, err := conn.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !hasTaint(node.Spec.Taints, taint) {
		return fmt.Errorf("node %s does not have taint %+v", nodeName, taint)
	}
	return nil
}

func testAccKubernetesNodeTaintDestroy(s *terraform.State) error {
	rsType := "kubernetes_node_taint"
	for _, rs := range s.RootModule().Resources {
		if rs.Type != rsType {
			continue
		}
		if err := testAccKubernetesCheckNodeTaint(rs); err == nil {
			return fmt.Errorf("taint was not removed from node")
		}
		return nil
	}
	return fmt.Errorf("unable to find %s in state file", rsType)
}

func testAccKubernetesNodeTaintExists(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not in state file: %s", n)
		}
		return testAccKubernetesCheckNodeTaint(rs)
	}
}

// testAccCheckNodeTaintLive asserts the node holds the taint with exactly this value and
// effect. hasTaint, which the SDKv2 checks use, matches on key and effect only.
func testAccCheckNodeTaintLive(n, key, value, effect string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		node, err := testAccGetStateNode(s, n)
		if err != nil {
			return err
		}
		for _, taint := range node.Spec.Taints {
			if taint.Key == key {
				if taint.Value != value || string(taint.Effect) != effect {
					return fmt.Errorf("node %s taint %q: want %s:%s, got %s:%s", node.Name, key, value, effect, taint.Value, taint.Effect)
				}
				return nil
			}
		}
		return fmt.Errorf("node %s has no taint %q: %+v", node.Name, key, node.Spec.Taints)
	}
}

func testAccCheckNodeTaintAbsent(n, key string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		node, err := testAccGetStateNode(s, n)
		if err != nil {
			return err
		}
		for _, taint := range node.Spec.Taints {
			if taint.Key == key {
				return fmt.Errorf("node %s still has taint %q", node.Name, key)
			}
		}
		return nil
	}
}

func testAccGetStateNode(s *terraform.State, n string) (*v1.Node, error) {
	rs, ok := s.RootModule().Resources[n]
	if !ok {
		return nil, fmt.Errorf("Not in state file: %s", n)
	}
	conn, err := mainClientset()
	if err != nil {
		return nil, err
	}
	return conn.CoreV1().Nodes().Get(context.Background(), rs.Primary.Attributes["metadata.0.name"], metav1.GetOptions{})
}

func hasTaint(nodeTaints []v1.Taint, taint *v1.Taint) bool {
	for i := range nodeTaints {
		if taint.MatchTaint(&nodeTaints[i]) {
			return true
		}
	}
	return false
}

func idToNodeTaint(id string) (string, *v1.Taint, error) {
	idVals := strings.Split(id, ",")
	nodeName := idVals[0]
	taintStr := idVals[1]
	parsed, _, err := taints.ParseTaints([]string{taintStr})
	if err != nil {
		return "", nil, err
	}
	if len(parsed) == 0 {
		return "", nil, fmt.Errorf("failed to parse taint %s", taintStr)
	}
	return nodeName, &parsed[0], nil
}

// HCL configs shared between acceptance and migration tests

func testAccKubernetesNodeTaintConfig_required() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
}
`, taintKey, taintValue, taintEffect)
}

func testAccKubernetesNodeTaintConfig_basic() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
  force         = true
}
`, taintKey, taintValue, taintEffect, fieldManager)
}

func testAccKubernetesNodeTaintConfig_basicUpdated() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = "false"
    effect = "NoSchedule"
  }
  field_manager = %q
  force         = true
}
`, taintKey, fieldManager)
}

func testAccKubernetesNodeTaintConfig_basicUpdatedNoForce() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = "false"
    effect = "NoSchedule"
  }
  field_manager = %q
  force         = false
}
`, taintKey, fieldManager)
}

func testAccKubernetesNodeTaintConfig_basicUpdatedOmitForce() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = "false"
    effect = "NoSchedule"
  }
  field_manager = %q
}
`, taintKey, fieldManager)
}

func testAccKubernetesNodeTaintConfig_multipleBasic() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
  force         = true
}
`, taintKey+"-1", taintValue, taintEffect, taintKey+"-2", taintValue, taintEffect, taintKey+"-3", taintValue, taintEffect, fieldManager)
}

func testAccKubernetesNodeTaintConfig_updateTaint() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
}
`, taintKey+"-1", taintValue, "NoSchedule", taintKey+"-2", taintValue, "NoSchedule", taintKey+"-3", taintValue, taintEffect, fieldManager)
}

func testAccKubernetesNodeTaintConfig_removeTaint() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
}
`, taintKey+"-1", taintValue, "NoSchedule", taintKey+"-2", taintValue, "NoSchedule", fieldManager)
}

func testAccKubernetesNodeTaintConfig_namedNode(nodeName, effect string) string {
	return fmt.Sprintf(`resource "kubernetes_node_taint" "test" {
  metadata {
    name = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
  force         = true
}
`, nodeName, taintKey, taintValue, effect, fieldManager)
}

func testAccKubernetesNodeTaintConfig_duplicateKey() string {
	return fmt.Sprintf(`data "kubernetes_nodes" "test" {}

resource "kubernetes_node_taint" "test" {
  metadata {
    name = data.kubernetes_nodes.test.nodes.0.metadata.0.name
  }
  taint {
    key    = %q
    value  = %q
    effect = "NoSchedule"
  }
  taint {
    key    = %q
    value  = %q
    effect = "PreferNoSchedule"
  }
}
`, taintKey, taintValue, taintKey, taintValue)
}

func testAccKubernetesNodeTaintConfig_fieldManager(nodeName, manager string) string {
	return fmt.Sprintf(`resource "kubernetes_node_taint" "test" {
  metadata {
    name = %q
  }
  taint {
    key    = %q
    value  = %q
    effect = %q
  }
  field_manager = %q
}
`, nodeName, taintKey, taintValue, taintEffect, manager)
}
