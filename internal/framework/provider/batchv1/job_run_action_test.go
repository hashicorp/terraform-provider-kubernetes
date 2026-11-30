// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1

import (
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestJobFromCronJob(t *testing.T) {
	cronJob := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "report", Namespace: "batch", UID: "uid-1"}}
	cronJob.Spec.JobTemplate.Labels = map[string]string{"team": "a"}
	cronJob.Spec.JobTemplate.Annotations = map[string]string{"note": "x"}
	cronJob.Spec.JobTemplate.Spec.BackoffLimit = new(int32)

	job := jobFromCronJob(cronJob)
	owner := job.OwnerReferences[0]
	if job.GenerateName != "report-" || job.Namespace != "batch" || job.Labels["team"] != "a" ||
		job.Annotations["note"] != "x" || job.Annotations["cronjob.kubernetes.io/instantiate"] != "manual" ||
		owner.Kind != "CronJob" || owner.Name != "report" || owner.UID != "uid-1" || !*owner.Controller ||
		job.Spec.BackoffLimit == nil {
		t.Errorf("got %+v", job)
	}
	if len(cronJob.Spec.JobTemplate.Annotations) != 1 {
		t.Error("the CronJob was changed")
	}
}

func TestJobFinished(t *testing.T) {
	condition := func(kind string) []any {
		return []any{map[string]any{"type": kind, "status": "True", "reason": "BackoffLimitExceeded", "message": "no retries left"}}
	}
	for name, tc := range map[string]struct {
		status map[string]any
		done   bool
		seen   string
		failed string
	}{
		"running":  {map[string]any{"active": int64(1), "failed": int64(2)}, false, "1 active, 0 succeeded and 2 failed pods", ""},
		"complete": {map[string]any{"conditions": condition("Complete")}, true, "", ""},
		"failed":   {map[string]any{"conditions": condition("Failed")}, false, "", "the Job failed: BackoffLimitExceeded: no retries left"},
	} {
		done, seen, err := jobFinished(&unstructured.Unstructured{Object: map[string]any{"status": tc.status}})
		failed := ""
		if err != nil {
			failed = err.Error()
		}
		if done != tc.done || seen != tc.seen || failed != tc.failed {
			t.Errorf("%s: done %t, status %q, error %q", name, done, seen, failed)
		}
	}
}
