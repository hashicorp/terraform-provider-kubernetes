// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
	corev1 "k8s.io/api/core/v1"
)

func TestPodProblem(t *testing.T) {
	container := func(state corev1.ContainerState) corev1.PodStatus {
		return corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "main", State: state}}}
	}
	for name, tc := range map[string]struct {
		status corev1.PodStatus
		want   string
	}{
		"running":  {container(corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}), ""},
		"starting": {container(corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}), ""},
		"image": {container(corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "no such tag"}}),
			"container main is waiting: ImagePullBackOff: no such tag"},
		"exit code": {container(corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 3, Reason: "Error"}}),
			"container main exited with code 3 (Error)"},
		"not scheduled": {corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/1 nodes are available"}}},
			"not scheduled: 0/1 nodes are available"},
	} {
		if got := podProblem(corev1.Pod{Status: tc.status}); got != tc.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestActionTimeout(t *testing.T) {
	for value, want := range map[string]time.Duration{"90s": 90 * time.Second, "": 0, "0s": 0, "soon": 0} {
		if got, err := ActionTimeout(types.StringValue(value), time.Minute); got != want || (err == nil) != (want != 0) {
			t.Errorf("%q: got %s, %v", value, got, err)
		}
	}
	if got, err := ActionTimeout(types.StringNull(), time.Minute); got != time.Minute || err != nil {
		t.Errorf("null: got %s, %v", got, err)
	}
}
