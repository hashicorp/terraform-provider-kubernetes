// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
)

// DurationValidator accepts a positive duration such as "90s" or "10m".
func DurationValidator() validator.String { return durationValidator{} }

type durationValidator struct{}

func (durationValidator) Description(context.Context) string {
	return `must be a positive duration such as "90s" or "10m"`
}

func (v durationValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v durationValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if d, err := time.ParseDuration(req.ConfigValue.ValueString()); err != nil || d <= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid duration",
			fmt.Sprintf("%q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// ActionTimeout reads the timeout argument of an action: fallback when it is
// not set, an error when it is not a positive duration. Schema validators
// only see values that are known at plan, so an action checks the values it
// acts on again when it is invoked.
func ActionTimeout(v types.String, fallback time.Duration) (time.Duration, error) {
	if v.IsNull() {
		return fallback, nil
	}
	d, err := time.ParseDuration(v.ValueString())
	if err != nil || d <= 0 {
		return 0, fmt.Errorf(`timeout %q must be a positive duration such as "90s" or "10m"`, v.ValueString())
	}
	return d, nil
}

// ActionProgress returns a function that reports a message to Terraform while
// an action runs. A message that repeats the one before it is not sent again.
func ActionProgress(resp *action.InvokeResponse) func(format string, args ...any) {
	var mu sync.Mutex
	var last string
	return func(format string, args ...any) {
		message := strings.TrimSpace(fmt.Sprintf(format, args...))
		mu.Lock()
		defer mu.Unlock()
		if message == "" || message == last {
			return
		}
		last = message
		resp.SendProgress(action.InvokeProgressEvent{Message: message})
	}
}

// PodProblems says why pods of a workload or Job are not running, such as an
// image that cannot be pulled, for the error of a wait that did not complete.
// It returns nothing when the pods give no reason.
func PodProblems(ctx context.Context, client kubernetes.Interface, owner *unstructured.Unstructured) string {
	var selector metav1.LabelSelector
	raw, found, _ := unstructured.NestedMap(owner.Object, "spec", "selector")
	if !found || runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &selector) != nil {
		return ""
	}
	labels, err := metav1.LabelSelectorAsSelector(&selector)
	if err != nil || labels.Empty() {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pods, err := client.CoreV1().Pods(owner.GetNamespace()).List(ctx, metav1.ListOptions{LabelSelector: labels.String()})
	if err != nil {
		return ""
	}
	var problems []string
	for _, pod := range pods.Items {
		if problem := podProblem(pod); problem != "" && len(problems) < 3 {
			problems = append(problems, fmt.Sprintf("Pod %s: %s", pod.Name, problem))
		}
	}
	return strings.Join(problems, "\n")
}

func podProblem(pod corev1.Pod) string {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse {
			return "not scheduled: " + condition.Message
		}
	}
	for _, status := range slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses) {
		switch waiting, terminated := status.State.Waiting, status.State.Terminated; {
		case waiting != nil && waiting.Reason != "" && waiting.Reason != "ContainerCreating" && waiting.Reason != "PodInitializing":
			return fmt.Sprintf("container %s is waiting: %s", status.Name, strings.TrimSuffix(waiting.Reason+": "+waiting.Message, ": "))
		case terminated != nil && terminated.ExitCode != 0:
			return fmt.Sprintf("container %s exited with code %d (%s)", status.Name, terminated.ExitCode, terminated.Reason)
		}
	}
	return ""
}
