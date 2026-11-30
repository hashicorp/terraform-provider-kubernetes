// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package appsv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common/await"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

var (
	_ action.Action              = (*RolloutRestartAction)(nil)
	_ action.ActionWithConfigure = (*RolloutRestartAction)(nil)
)

// restartedAtAnnotation is the pod template annotation a rollout restart sets.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

const defaultRolloutTimeout = 10 * time.Minute

// rolloutResources are the kinds kubectl rollout restart supports.
var rolloutResources = map[string]string{
	"Deployment":  "deployments",
	"StatefulSet": "statefulsets",
	"DaemonSet":   "daemonsets",
}

// RolloutRestartAction restarts the pods of a Deployment, StatefulSet or
// DaemonSet as kubectl rollout restart does. It is not idempotent: every
// invocation starts a new rollout.
type RolloutRestartAction struct {
	SDKv2Meta func() any
}

type rolloutRestartModel struct {
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Wait      types.Bool   `tfsdk:"wait"`
	Timeout   types.String `tfsdk:"timeout"`
}

func NewRolloutRestartAction() action.Action {
	return &RolloutRestartAction{}
}

func (a *RolloutRestartAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rollout_restart"
}

func (a *RolloutRestartAction) Configure(_ context.Context, req action.ConfigureRequest, _ *action.ConfigureResponse) {
	if req.ProviderData != nil {
		a.SDKv2Meta = req.ProviderData.(func() any)
	}
}

func (a *RolloutRestartAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Restarts the pods of a Deployment, StatefulSet or DaemonSet, as `kubectl rollout restart` does. " +
			"Every invocation starts a new rollout.",
		Attributes: map[string]schema.Attribute{
			"kind": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Kind of the workload: `Deployment`, `StatefulSet` or `DaemonSet`.",
				Validators:          []validator.String{stringvalidator.OneOf("Deployment", "StatefulSet", "DaemonSet")},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the workload.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"namespace": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Namespace of the workload. Defaults to `default`.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"wait": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Wait for the rollout to complete, and fail when it does not. Defaults to `true`.",
			},
			"timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for the rollout, as a duration such as `90s` or `10m`. Defaults to `10m`.",
				Validators:          []validator.String{common.DurationValidator()},
			},
		},
	}
}

func (a *RolloutRestartAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config rolloutRestartModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	clients, _, diags := common.ResolveSDKv2Meta(a.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	dynamicClient, err := clients.DynamicClient()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client unavailable", err.Error())
		return
	}
	resource, namespace, timeout, err := config.target()
	if err != nil {
		resp.Diagnostics.AddError("Invalid workload", err.Error())
		return
	}
	kind, name := config.Kind.ValueString(), config.Name.ValueString()
	target := fmt.Sprintf("%s %s/%s", kind, namespace, name)
	client := dynamicClient.Resource(appsv1.SchemeGroupVersion.WithResource(resource)).Namespace(namespace)
	report := common.ActionProgress(resp)

	live, err := client.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		resp.Diagnostics.AddError("Workload not found", fmt.Sprintf("%s does not exist.", target))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Workload not read", fmt.Sprintf("%s: %s", target, err))
		return
	}
	if err := restartable(live); err != nil {
		resp.Diagnostics.AddError("Workload not restarted", fmt.Sprintf("%s %s.", target, err))
		return
	}
	live, err = client.Patch(ctx, name, k8stypes.StrategicMergePatchType, restartPatch(time.Now()), metav1.PatchOptions{FieldManager: "terraform-rollout-restart"})
	if err != nil {
		resp.Diagnostics.AddError("Workload not restarted", fmt.Sprintf("%s: %s", target, err))
		return
	}
	report("Restart of %s requested", target)
	if !config.Wait.IsNull() && !config.Wait.ValueBool() {
		return
	}
	if strategy, _, _ := unstructured.NestedString(live.Object, "spec", "updateStrategy", "type"); strategy == string(appsv1.OnDeleteStatefulSetStrategyType) {
		resp.Diagnostics.AddWarning("Pods restart when they are deleted",
			fmt.Sprintf("%s uses the OnDelete update strategy, so each of its pods restarts only when it is deleted. The action did not wait.", target))
		return
	}

	rollout, err := await.Rollout(k8sschema.GroupKind{Group: appsv1.GroupName, Kind: kind})
	if err != nil {
		resp.Diagnostics.AddError("Rollout not followed", err.Error())
		return
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	expected := []await.Expectation{await.SameObject(live.GetUID()), rollout.Reported(func(status string) { report("%s", status) })}
	if _, err := await.Until(waitCtx, client, name, expected); err != nil {
		detail := fmt.Sprintf("The restart of %s was requested, but its rollout did not complete: %s.", target, strings.TrimRight(err.Error(), "."))
		if conn, clientErr := clients.MainClientset(); clientErr == nil {
			if problems := common.PodProblems(ctx, conn, live); problems != "" {
				detail += "\n\n" + problems
			}
		}
		resp.Diagnostics.AddError("Rollout not complete", detail)
	}
}

// target reads the workload to restart and checks the arguments again: schema
// validators only see values that are known at plan, and an empty namespace
// must not fall back to the default one.
func (config rolloutRestartModel) target() (resource, namespace string, timeout time.Duration, err error) {
	resource, known := rolloutResources[config.Kind.ValueString()]
	namespace = metav1.NamespaceDefault
	if !config.Namespace.IsNull() {
		namespace = config.Namespace.ValueString()
	}
	switch {
	case !known:
		return "", "", 0, fmt.Errorf("kind must be Deployment, StatefulSet or DaemonSet, not %q", config.Kind.ValueString())
	case config.Name.ValueString() == "":
		return "", "", 0, errors.New("name is empty")
	case namespace == "":
		return "", "", 0, errors.New("namespace is empty")
	}
	timeout, err = common.ActionTimeout(config.Timeout, defaultRolloutTimeout)
	return resource, namespace, timeout, err
}

// restartable refuses a paused Deployment, as kubectl does: its pods would not
// restart until it is resumed.
func restartable(obj *unstructured.Unstructured) error {
	if paused, _, _ := unstructured.NestedBool(obj.Object, "spec", "paused"); paused {
		return errors.New("is paused; resume it before restarting it")
	}
	return nil
}

// restartPatch is the strategic merge patch kubectl rollout restart sends.
func restartPatch(now time.Time) []byte {
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{restartedAtAnnotation: now.Format(time.RFC3339)},
	}}}})
	return patch
}
