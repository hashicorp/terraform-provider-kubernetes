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

func TestDurationOr(t *testing.T) {
	for value, want := range map[string]time.Duration{"90s": 90 * time.Second, "": time.Minute, "0s": time.Minute, "soon": time.Minute} {
		if got := DurationOr(types.StringValue(value), time.Minute); got != want {
			t.Errorf("%q: got %s", value, got)
		}
	}
	if got := DurationOr(types.StringNull(), time.Minute); got != time.Minute {
		t.Errorf("null: got %s", got)
	}
}
