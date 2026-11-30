// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes/fake"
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

// Values that were not known at plan are checked when the action runs, before
// any request.
func TestJobToRunChecksArguments(t *testing.T) {
	text, null := types.StringValue, types.StringNull()
	job := types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{"kind": types.StringType}, map[string]attr.Value{"kind": text("Job")}))
	for name, config := range map[string]jobRunModel{
		"no source":       {Namespace: null, CronJob: null, Manifest: types.DynamicNull()},
		"two sources":     {Namespace: null, CronJob: text("nightly"), Manifest: job},
		"empty cron job":  {Namespace: null, CronJob: text(""), Manifest: types.DynamicNull()},
		"empty namespace": {Namespace: text(""), CronJob: text("nightly"), Manifest: types.DynamicNull()},
	} {
		conn := fake.NewSimpleClientset()
		if _, err := jobToRun(context.Background(), conn, config); err == nil || len(conn.Actions()) != 0 {
			t.Errorf("%s: %v after %d requests", name, err, len(conn.Actions()))
		}
	}
}
