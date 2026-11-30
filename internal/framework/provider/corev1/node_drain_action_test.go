// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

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
	for name, tc := range map[string]struct {
		name, selector string
		pods           []*corev1.Pod
		options        drainOptions
		cordoned, left string
		failure        string
	}{
		"replicated and daemon set pods": {"blue-1", "", []*corev1.Pod{pod("web", "ReplicaSet"), pod("agent", "DaemonSet")}, drainOptions{ignoreDaemonSets: true}, "blue-1", "agent", ""},
		"daemon set pod not ignored":     {"blue-1", "", []*corev1.Pod{pod("agent", "DaemonSet")}, drainOptions{}, "blue-1", "agent", "set ignore_daemonsets to leave them"},
		"pod without a controller":       {"blue-1", "", []*corev1.Pod{pod("bare", "")}, drainOptions{}, "blue-1", "bare", "set force to delete them"},
		"forced":                         {"blue-1", "", []*corev1.Pod{pod("bare", "")}, drainOptions{force: true}, "blue-1", "", ""},
		"label selector":                 {"", "node-group=blue", []*corev1.Pod{pod("web", "ReplicaSet")}, drainOptions{}, "blue-1,blue-2", "", ""},
		"selector without a match":       {"", "node-group=red", []*corev1.Pod{pod("web", "ReplicaSet")}, drainOptions{}, "", "web", ""},
		"missing node":                   {"gone", "", nil, drainOptions{}, "", "", "Node gone does not exist"},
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
			nodes, diags := selectNodes(ctx, conn, tc.name, tc.selector)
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

func TestValidateNodeTarget(t *testing.T) {
	null := types.StringNull()
	for name, tc := range map[string]struct {
		name, selector types.String
		valid          bool
	}{
		"name":           {types.StringValue("worker-1"), null, true},
		"selector":       {null, types.StringValue("node-group in (blue, green),!spot"), true},
		"neither":        {null, null, false},
		"both":           {types.StringValue("worker-1"), types.StringValue("node-group=blue"), false},
		"every node":     {null, types.StringValue(" "), false},
		"not a selector": {null, types.StringValue("node-group in blue"), false},
		"unknown":        {types.StringUnknown(), null, true},
	} {
		var diags diag.Diagnostics
		if validateNodeTarget(tc.name, tc.selector, &diags); diags.HasError() == tc.valid {
			t.Errorf("%s: %v", name, diags)
		}
	}
}
