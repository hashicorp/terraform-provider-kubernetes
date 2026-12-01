// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package await

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func object(kind string, spec, status map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": kind,
		"metadata": map[string]any{"name": "web", "generation": int64(2)},
		"spec":     spec, "status": status,
	}}
}

func TestRollout(t *testing.T) {
	onDelete := map[string]any{"replicas": int64(2), "updateStrategy": map[string]any{"type": "OnDelete"}}
	for name, tc := range map[string]struct {
		obj  *unstructured.Unstructured
		done bool
		seen string
	}{
		"deployment in progress": {object("Deployment", map[string]any{"replicas": int64(2)},
			map[string]any{"observedGeneration": int64(2), "replicas": int64(2), "updatedReplicas": int64(1)}),
			false, `Waiting for deployment "web" rollout to finish: 1 out of 2 new replicas have been updated...`},
		"deployment complete": {object("Deployment", map[string]any{"replicas": int64(2)},
			map[string]any{"observedGeneration": int64(2), "replicas": int64(2), "updatedReplicas": int64(2), "availableReplicas": int64(2)}),
			true, `deployment "web" successfully rolled out`},
		"OnDelete, pods ready": {object("StatefulSet", onDelete,
			map[string]any{"observedGeneration": int64(2), "readyReplicas": int64(2)}), true, ""},
		"OnDelete, spec not seen": {object("StatefulSet", onDelete,
			map[string]any{"observedGeneration": int64(1), "readyReplicas": int64(2)}), false, ""},
	} {
		rollout, err := Rollout(schema.GroupKind{Group: "apps", Kind: tc.obj.GetKind()})
		if err != nil {
			t.Fatal(err)
		}
		if done, seen, err := rollout.Met(tc.obj); err != nil || done != tc.done || seen != tc.seen {
			t.Errorf("%s: done %t, status %q, error %v", name, done, seen, err)
		}
	}
	if _, err := Rollout(schema.GroupKind{Group: "batch", Kind: "Job"}); err == nil {
		t.Error("a Job has no rollout")
	}
}

// A wait that ends first says where the object stood.
func TestStopped(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	if got := stopped(ctx, "the object to be ready", "PVC is not Bound. phase: Pending", nil).Error(); got != "timed out waiting for the object to be ready; last status: PVC is not Bound. phase: Pending" {
		t.Errorf("message %q", got)
	}
}

func TestSameObject(t *testing.T) {
	same := SameObject("uid-a")
	obj := object("Deployment", nil, nil)
	obj.SetUID("uid-a")
	if done, _, err := same.Met(obj); !done || err != nil {
		t.Errorf("the same object: done %t, %v", done, err)
	}
	obj.SetUID("uid-b")
	if _, _, err := same.Met(obj); err == nil {
		t.Error("another object under the same name was accepted")
	}
}

// The answer to a request counts: an object that had reached the state by
// then, and is gone at the first read, met the wait.
func TestUntilFrom(t *testing.T) {
	resource := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme()).Resource(resource)
	created := object("Deployment", nil, map[string]any{"phase": "completed"})
	completed := []Expectation{{Description: "the phase to be completed", Met: func(obj *unstructured.Unstructured) (bool, string, error) {
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		return phase == "completed", phase, nil
	}}}
	if _, err := Until(context.Background(), client, "web", completed); err == nil {
		t.Error("a wait that starts with a read found an object that does not exist")
	}
	if obj, err := UntilFrom(context.Background(), client, created, completed); err != nil || obj != created {
		t.Errorf("the state in the answer was not used: %v", err)
	}
}
