// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

// target selects a node by name or nodes by label.
func target(name, selector string) nodeTarget {
	text := func(s string) types.String {
		if s == "" {
			return types.StringNull()
		}
		return types.StringValue(s)
	}
	return nodeTarget{Name: text(name), LabelSelector: text(selector)}
}

// The pods of a node leave it according to what manages them, and a label
// selector drains the nodes it matches and no other.
func TestDrainNodes(t *testing.T) {
	node := func(name, group string) *corev1.Node {
		return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"node-group": group}}}
	}
	pod := func(name, ownerKind string) *corev1.Pod {
		p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}, Spec: corev1.PodSpec{NodeName: "blue-1"}}
		if ownerKind != "" {
			p.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: ownerKind, Name: "owner", Controller: ptr.To(true)}}
		}
		return p
	}
	daemonSet := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "owner", Namespace: "default"}}
	web := []*corev1.Pod{pod("web", "ReplicaSet")}
	for name, tc := range map[string]struct {
		target         nodeTarget
		pods           []*corev1.Pod
		options        drainOptions
		cordoned, left string
		failure        string
	}{
		"replicated and daemon set pods": {target("blue-1", ""), []*corev1.Pod{pod("web", "ReplicaSet"), pod("agent", "DaemonSet")}, drainOptions{ignoreDaemonSets: true}, "blue-1", "agent", ""},
		"daemon set pod not ignored":     {target("blue-1", ""), []*corev1.Pod{pod("agent", "DaemonSet")}, drainOptions{}, "blue-1", "agent", "set ignore_daemonsets to leave them"},
		"pod without a controller":       {target("blue-1", ""), []*corev1.Pod{pod("bare", "")}, drainOptions{}, "blue-1", "bare", "set force to delete them"},
		"forced":                         {target("blue-1", ""), []*corev1.Pod{pod("bare", "")}, drainOptions{force: true}, "blue-1", "", ""},
		"missing node":                   {target("gone", ""), nil, drainOptions{}, "", "", "Node gone does not exist"},
		"label selector":                 {target("", "node-group=blue"), web, drainOptions{}, "blue-1,blue-2", "", ""},
		"selector without a match":       {target("", "node-group=red"), web, drainOptions{}, "", "web", "No node matches"},
	} {
		t.Run(name, func(t *testing.T) {
			conn := fake.NewSimpleClientset(node("blue-2", "blue"), node("blue-1", "blue"), node("green-1", "green"), daemonSet)
			// Without the eviction subresource the drain deletes pods, which the fake client supports.
			conn.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod"}}}}
			ctx := context.Background()
			for _, p := range tc.pods {
				if _, err := conn.CoreV1().Pods("default").Create(ctx, p, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			tc.options.gracePeriodSeconds, tc.options.timeout = -1, 10*time.Second
			nodes, diags := selectNodes(ctx, conn, tc.target)
			diags.Append(drainNodes(ctx, conn, nodes, tc.options, func(string, ...any) {})...)
			if failed := diags.HasError(); failed != (tc.failure != "") || failed && !strings.Contains(diags.Errors()[0].Detail(), tc.failure) {
				t.Fatalf("diagnostics %v, want failure %q", diags, tc.failure)
			}
			var cordoned, left []string
			all, _ := conn.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
			for _, n := range all.Items {
				if n.Spec.Unschedulable {
					cordoned = append(cordoned, n.Name)
				}
			}
			pods, _ := conn.CoreV1().Pods("default").List(ctx, metav1.ListOptions{})
			for _, p := range pods.Items {
				left = append(left, p.Name)
			}
			if strings.Join(cordoned, ",") != tc.cordoned || strings.Join(left, ",") != tc.left {
				t.Errorf("cordoned %v, pods left %v", cordoned, left)
			}
		})
	}
}

// A selection that names no node is refused before the cluster is asked
// anything: a list without a selector would return every node.
func TestSelectNodesNeedsATarget(t *testing.T) {
	for name, target := range map[string]nodeTarget{
		"neither":        target("", ""),
		"both":           target("worker-1", "node-group=blue"),
		"every node":     target("", " "),
		"not a selector": target("", "node-group in blue"),
	} {
		conn := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-1"}})
		nodes, diags := selectNodes(context.Background(), conn, target)
		if !diags.HasError() || len(nodes) != 0 || len(conn.Actions()) != 0 {
			t.Errorf("%s: selected %d nodes with %d requests: %v", name, len(nodes), len(conn.Actions()), diags)
		}
	}
	var diags diag.Diagnostics
	unknown := target("", "")
	unknown.Name = types.StringUnknown()
	if unknown.validate(&diags); diags.HasError() {
		t.Errorf("a value that is not known yet was refused: %v", diags)
	}
	if target("", "").validate(&diags); !diags.HasError() {
		t.Error("a selection without a target passed validation")
	}
}

// An eviction that a disruption budget refuses is tried again after a pause.
func TestDrainPausesBetweenEvictions(t *testing.T) {
	evictRetryDelay = 200 * time.Millisecond
	defer func() { evictRetryDelay = 5 * time.Second }()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", OwnerReferences: []metav1.OwnerReference{
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "owner", Controller: ptr.To(true)},
	}}, Spec: corev1.PodSpec{NodeName: "worker-1"}}
	conn := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-1"}}, pod)
	conn.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{
		{Name: "pods", Kind: "Pod"}, {Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"},
	}}}
	var attempts atomic.Int32
	conn.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		attempts.Add(1)
		return true, nil, apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget.", 0)
	})
	nodes, _ := selectNodes(context.Background(), conn, target("worker-1", ""))
	diags := drainNodes(context.Background(), conn, nodes, drainOptions{gracePeriodSeconds: -1, timeout: time.Second}, func(string, ...any) {})
	if n := attempts.Load(); !diags.HasError() || n < 2 || n > 8 {
		t.Errorf("%d eviction attempts in 1s with a 200ms pause: %v", n, diags)
	}
}
