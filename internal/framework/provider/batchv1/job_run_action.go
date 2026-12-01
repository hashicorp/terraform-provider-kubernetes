// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common/await"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

var (
	_ action.Action                   = (*JobRunAction)(nil)
	_ action.ActionWithConfigure      = (*JobRunAction)(nil)
	_ action.ActionWithValidateConfig = (*JobRunAction)(nil)
)

const defaultJobTimeout = 10 * time.Minute

// JobRunAction runs a Job once, from the job template of a CronJob or from a
// manifest. It is not idempotent: every invocation creates a new Job, and the
// action does not delete it.
type JobRunAction struct {
	SDKv2Meta func() any
}

type jobRunModel struct {
	Namespace types.String  `tfsdk:"namespace"`
	CronJob   types.String  `tfsdk:"cron_job"`
	Manifest  types.Dynamic `tfsdk:"manifest"`
	Wait      types.Bool    `tfsdk:"wait"`
	Timeout   types.String  `tfsdk:"timeout"`
}

func NewJobRunAction() action.Action {
	return &JobRunAction{}
}

func (a *JobRunAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_job_run"
}

func (a *JobRunAction) Configure(_ context.Context, req action.ConfigureRequest, _ *action.ConfigureResponse) {
	if req.ProviderData != nil {
		a.SDKv2Meta = req.ProviderData.(func() any)
	}
}

func (a *JobRunAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Runs a Job once, from the job template of a CronJob or from a manifest. " +
			"Every invocation creates a new Job, and the action does not delete it.",
		Attributes: map[string]schema.Attribute{
			"namespace": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Namespace of the CronJob and of the Job. Defaults to the namespace in `manifest`, or to `default`.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"cron_job": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Name of an existing CronJob. The Job is made from its job template, as " +
					"`kubectl create job --from=cronjob/<name>` makes it. Set either `cron_job` or `manifest`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"manifest": schema.DynamicAttribute{
				Optional: true,
				MarkdownDescription: "The Job to create, as an object with `apiVersion = \"batch/v1\"` and `kind = \"Job\"`. " +
					"Give it `metadata.generateName` rather than `metadata.name` when the action runs more than once, " +
					"because a Job name cannot be used again while that Job exists. Set either `cron_job` or `manifest`.",
			},
			"wait": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Wait for the Job to complete, and fail when it fails. Defaults to `true`.",
			},
			"timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for the Job, as a duration such as `90s` or `10m`. Defaults to `10m`.",
				Validators:          []validator.String{common.DurationValidator()},
			},
		},
	}
}

func (a *JobRunAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var config jobRunModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	manifest := config.Manifest
	if resp.Diagnostics.HasError() || config.CronJob.IsUnknown() || manifest.IsUnknown() || manifest.IsUnderlyingValueUnknown() {
		return
	}
	if config.CronJob.IsNull() == (manifest.IsNull() || manifest.IsUnderlyingValueNull()) {
		resp.Diagnostics.AddError("Invalid Job source", "Set exactly one of `cron_job` and `manifest`.")
	}
}

func (a *JobRunAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config jobRunModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	clients, _, diags := common.ResolveSDKv2Meta(a.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	conn, err := clients.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client unavailable", err.Error())
		return
	}
	dynamicClient, err := clients.DynamicClient()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client unavailable", err.Error())
		return
	}
	timeout, err := common.ActionTimeout(config.Timeout, defaultJobTimeout)
	if err != nil {
		resp.Diagnostics.AddError("Job not created", err.Error())
		return
	}
	job, err := jobToRun(ctx, conn, config)
	if err != nil {
		resp.Diagnostics.AddError("Job not created", err.Error())
		return
	}
	jobs := batchv1.SchemeGroupVersion.WithResource("jobs")
	client := dynamicClient.Resource(jobs).Namespace(job.GetNamespace())
	job, err = common.CreateOnce(ctx, conn.CoreV1().RESTClient(), jobs, job, "terraform-job-run")
	switch {
	case apierrors.IsAlreadyExists(err):
		resp.Diagnostics.AddError("Job not created",
			fmt.Sprintf("%s. A Job name cannot be used again while that Job exists: set `metadata.generateName` in place of `metadata.name` to run the Job again.", err))
		return
	case common.Uncertain(err):
		resp.Diagnostics.AddError("Creation outcome unknown",
			fmt.Sprintf("%s. The request may have reached the cluster, and it was not sent again. Check whether the Job exists before invoking the action again.", strings.TrimRight(err.Error(), ".")))
		return
	case err != nil:
		resp.Diagnostics.AddError("Job not created", err.Error())
		return
	}
	target := fmt.Sprintf("Job %s/%s", job.GetNamespace(), job.GetName())
	report := common.ActionProgress(resp)
	report("%s created", target)
	if !config.Wait.IsNull() && !config.Wait.ValueBool() {
		return
	}

	finished := await.Expectation{Description: "the Job to complete", Met: jobFinished}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The wait follows the Job that was created, not whichever Job has its name.
	expected := []await.Expectation{await.SameObject(job.GetUID()), finished.Reported(func(status string) { report("%s", status) })}
	if _, err := await.UntilFrom(waitCtx, client, job, expected); err != nil {
		detail := fmt.Sprintf("%s was created, but did not complete: %s.", target, strings.TrimRight(err.Error(), "."))
		if problems := common.PodProblems(ctx, conn, job); problems != "" {
			detail += "\n\n" + problems
		}
		resp.Diagnostics.AddError("Job not complete", detail)
		return
	}
	report("%s completed", target)
}

// jobToRun builds the Job from the configured source. It checks the arguments
// again: schema validators only see values that are known at plan, and an
// empty namespace must not fall back to the default one.
func jobToRun(ctx context.Context, conn kubernetes.Interface, config jobRunModel) (*unstructured.Unstructured, error) {
	namespace := config.Namespace.ValueString()
	fromManifest := !config.Manifest.IsNull() && !config.Manifest.IsUnderlyingValueNull()
	switch {
	case config.CronJob.IsNull() != fromManifest:
		return nil, errors.New("set exactly one of cron_job and manifest")
	case !config.Namespace.IsNull() && namespace == "":
		return nil, errors.New("namespace is empty")
	case !fromManifest && config.CronJob.ValueString() == "":
		return nil, errors.New("cron_job is empty")
	}
	if !fromManifest {
		if namespace == "" {
			namespace = metav1.NamespaceDefault
		}
		cronJob, err := conn.BatchV1().CronJobs(namespace).Get(ctx, config.CronJob.ValueString(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("CronJob %s/%s does not exist", namespace, config.CronJob.ValueString())
		}
		if err != nil {
			return nil, err
		}
		object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(jobFromCronJob(cronJob))
		return &unstructured.Unstructured{Object: object}, err
	}

	value, err := common.ValueToJSON(config.Manifest)
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("manifest must be an object")
	}
	job := &unstructured.Unstructured{Object: object}
	if job.GetAPIVersion() != batchv1.SchemeGroupVersion.String() || job.GetKind() != "Job" {
		return nil, fmt.Errorf("manifest must be a batch/v1 Job, not %s %s", job.GetAPIVersion(), job.GetKind())
	}
	if job.GetName() == "" && job.GetGenerateName() == "" {
		return nil, errors.New("manifest must set metadata.generateName or metadata.name")
	}
	switch {
	case job.GetNamespace() == "" && namespace == "":
		job.SetNamespace(metav1.NamespaceDefault)
	case job.GetNamespace() == "":
		job.SetNamespace(namespace)
	case namespace != "" && namespace != job.GetNamespace():
		return nil, fmt.Errorf("namespace is %q, but the manifest sets %q", namespace, job.GetNamespace())
	}
	return job, nil
}

// jobFromCronJob builds the Job kubectl create job --from=cronjob builds: the
// CronJob's job template, owned by the CronJob and marked as started by hand.
func jobFromCronJob(cronJob *batchv1.CronJob) *batchv1.Job {
	annotations := map[string]string{"cronjob.kubernetes.io/instantiate": "manual"}
	maps.Copy(annotations, cronJob.Spec.JobTemplate.Annotations)
	return &batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: batchv1.SchemeGroupVersion.String(), Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: cronJob.Name + "-",
			Namespace:    cronJob.Namespace,
			Annotations:  annotations,
			Labels:       cronJob.Spec.JobTemplate.Labels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: batchv1.SchemeGroupVersion.String(),
				Kind:       "CronJob",
				Name:       cronJob.Name,
				UID:        cronJob.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: cronJob.Spec.JobTemplate.Spec,
	}
}

// jobFinished reports a Job as done when it completed, and as failed when it
// gave up.
func jobFinished(job *unstructured.Unstructured) (bool, string, error) {
	if failed := await.FindCondition(job, "Failed"); failed != nil && failed["status"] == "True" {
		reason, _ := failed["reason"].(string)
		message, _ := failed["message"].(string)
		return false, "", fmt.Errorf("the Job failed: %s", strings.TrimSuffix(reason+": "+message, ": "))
	}
	if complete := await.FindCondition(job, "Complete"); complete != nil && complete["status"] == "True" {
		return true, "", nil
	}
	count := func(field string) int64 {
		n, _, _ := unstructured.NestedInt64(job.Object, "status", field)
		return n
	}
	active, succeeded, failed := count("active"), count("succeeded"), count("failed")
	if active+succeeded+failed == 0 {
		return false, "", nil
	}
	return false, fmt.Sprintf("%d active, %d succeeded and %d failed pods", active, succeeded, failed), nil
}
