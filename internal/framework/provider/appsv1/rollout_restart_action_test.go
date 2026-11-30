// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package appsv1

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestRestartPatch(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	want := `{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-11-30T10:00:00Z"}}}}}`
	if got := string(restartPatch(now)); got != want {
		t.Errorf("got %s", got)
	}
}

func TestRestartable(t *testing.T) {
	for name, tc := range map[string]struct {
		spec map[string]any
		want bool
	}{
		"running": {map[string]any{"replicas": int64(1)}, true},
		"resumed": {map[string]any{"paused": false}, true},
		"paused":  {map[string]any{"paused": true}, false},
	} {
		if err := restartable(&unstructured.Unstructured{Object: map[string]any{"spec": tc.spec}}); (err == nil) != tc.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
