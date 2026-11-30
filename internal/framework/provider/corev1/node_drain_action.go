// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/kubectl/pkg/drain"
)

var (
	_ action.Action                   = (*NodeDrainAction)(nil)
	_ action.ActionWithConfigure      = (*NodeDrainAction)(nil)
	_ action.ActionWithValidateConfig = (*NodeDrainAction)(nil)
)

const defaultDrainTimeout = 10 * time.Minute

// NodeDrainAction makes one node, or the nodes a label selector matches,
// unschedulable and evicts their pods, as kubectl drain does. A node that
// cannot be emptied is left unschedulable. Draining a node that is already
// empty changes nothing.
type NodeDrainAction struct {
	SDKv2Meta func() any
}

type nodeDrainModel struct {
	Name               types.String `tfsdk:"name"`
	LabelSelector      types.String `tfsdk:"label_selector"`
	IgnoreDaemonSets   types.Bool   `tfsdk:"ignore_daemonsets"`
	DeleteEmptyDirData types.Bool   `tfsdk:"delete_emptydir_data"`
	Force              types.Bool   `tfsdk:"force"`
	GracePeriodSeconds types.Int64  `tfsdk:"grace_period_seconds"`
	Timeout            types.String `tfsdk:"timeout"`
}

func NewNodeDrainAction() action.Action {
	return &NodeDrainAction{}
}

func (a *NodeDrainAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_drain"
}

func (a *NodeDrainAction) Configure(_ context.Context, req action.ConfigureRequest, _ *action.ConfigureResponse) {
	if req.ProviderData != nil {
		a.SDKv2Meta = req.ProviderData.(func() any)
	}
}

func (a *NodeDrainAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Makes one node, or the nodes a label selector matches, unschedulable and evicts their pods, as `kubectl drain` does. " +
			"Evictions honor pod disruption budgets. A node that cannot be emptied is left unschedulable.",
		Attributes: map[string]schema.Attribute{
			"name":           nodeNameAttribute(),
			"label_selector": nodeSelectorAttribute(),
			"ignore_daemonsets": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Leave the pods of DaemonSets on the node, since their controller would create them again at once. " +
					"When `false`, such a pod makes the action fail. Defaults to `true`.",
			},
			"delete_emptydir_data": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Evict pods that use `emptyDir` volumes, whose data is deleted with the pod. " +
					"When `false`, such a pod makes the action fail. Defaults to `false`.",
			},
			"force": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Delete pods that no controller manages, which nothing creates again. " +
					"When `false`, such a pod makes the action fail. Defaults to `false`.",
			},
			"grace_period_seconds": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Seconds each pod is given to stop. `0` stops pods at once. Defaults to the period each pod sets.",
				Validators:          []validator.Int64{int64validator.AtLeast(0)},
			},
			"timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for the pods to leave the nodes, in total, as a duration such as `90s` or `10m`. Defaults to `10m`.",
				Validators:          []validator.String{common.DurationValidator()},
			},
		},
	}
}

func (a *NodeDrainAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var config nodeDrainModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	validateNodeTarget(config.Name, config.LabelSelector, &resp.Diagnostics)
}

func (a *NodeDrainAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config nodeDrainModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	conn := nodeClient(a.SDKv2Meta, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	options := drainOptions{
		ignoreDaemonSets:   config.IgnoreDaemonSets.IsNull() || config.IgnoreDaemonSets.ValueBool(),
		deleteEmptyDirData: config.DeleteEmptyDirData.ValueBool(),
		force:              config.Force.ValueBool(),
		gracePeriodSeconds: -1,
		timeout:            common.DurationOr(config.Timeout, defaultDrainTimeout),
	}
	if !config.GracePeriodSeconds.IsNull() {
		options.gracePeriodSeconds = int(config.GracePeriodSeconds.ValueInt64())
	}
	nodes, diags := selectNodes(ctx, conn, config.Name.ValueString(), config.LabelSelector.ValueString())
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(drainNodes(ctx, conn, nodes, options, common.ActionProgress(resp))...)
}

type drainOptions struct {
	ignoreDaemonSets, deleteEmptyDirData, force bool
	gracePeriodSeconds                          int
	timeout                                     time.Duration
}

// drainArguments rewrites the hints of the drain library, which name kubectl
// flags, in terms of the action's arguments.
var drainArguments = strings.NewReplacer(
	"use --ignore-daemonsets to ignore", "set ignore_daemonsets to leave them",
	"use --delete-emptydir-data to override", "set delete_emptydir_data to evict them",
	"use --force to override", "set force to delete them",
)

// drainNodes drains the nodes in the order of kubectl drain: all of them are
// cordoned first, so that an evicted pod cannot move to a node whose turn
// comes later, and then they are emptied one at a time. A node that cannot be
// emptied does not stop the others. The timeout covers all nodes.
func drainNodes(ctx context.Context, conn kubernetes.Interface, nodes []corev1.Node, options drainOptions, report func(string, ...any)) (diags diag.Diagnostics) {
	output := progressWriter(report)
	helper := &drain.Helper{
		Ctx:                 ctx,
		Client:              conn,
		Force:               options.force,
		GracePeriodSeconds:  options.gracePeriodSeconds,
		IgnoreAllDaemonSets: options.ignoreDaemonSets,
		DeleteEmptyDirData:  options.deleteEmptyDirData,
		Out:                 output,
		ErrOut:              output,
		OnPodDeletionOrEvictionFinished: func(pod *corev1.Pod, _ bool, err error) {
			if err == nil {
				report("Pod %s/%s left node %s", pod.Namespace, pod.Name, pod.Spec.NodeName)
			}
		},
	}
	for i := range nodes {
		if err := drain.RunCordonOrUncordon(helper, &nodes[i], true); err != nil {
			diags.AddError("Node not cordoned", fmt.Sprintf("Node %s: %s", nodes[i].Name, err))
			return diags
		}
		report("Node %s is unschedulable", nodes[i].Name)
	}
	deadline := time.Now().Add(options.timeout)
	var failed []string
	for _, node := range nodes {
		if helper.Timeout = time.Until(deadline); helper.Timeout <= 0 {
			failed = append(failed, fmt.Sprintf("Node %s: the timeout passed before its turn", node.Name))
			continue
		}
		if err := drain.RunNodeDrain(helper, node.Name); err != nil {
			failed = append(failed, fmt.Sprintf("Node %s: %s", node.Name, drainArguments.Replace(err.Error())))
			continue
		}
		report("Node %s drained", node.Name)
	}
	if len(failed) > 0 {
		diags.AddError("Node not drained",
			fmt.Sprintf("The nodes are unschedulable, but the pods of %d of %d could not all be removed:\n%s", len(failed), len(nodes), strings.Join(failed, "\n")))
	}
	return diags
}

// progressWriter reports each line the drain library prints.
func progressWriter(report func(string, ...any)) io.Writer {
	return writerFunc(func(p []byte) (int, error) {
		for _, line := range strings.Split(string(p), "\n") {
			report("%s", line)
		}
		return len(p), nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// selectNodes returns the node that is named, or the nodes the label selector
// matches, by name. A selector that matches no node is a warning: there is
// nothing to do.
func selectNodes(ctx context.Context, conn kubernetes.Interface, name, selector string) (nodes []corev1.Node, diags diag.Diagnostics) {
	if name != "" {
		node, err := conn.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			diags.AddError("Node not found", fmt.Sprintf("Node %s does not exist.", name))
		case err != nil:
			diags.AddError("Node not read", err.Error())
		default:
			nodes = []corev1.Node{*node}
		}
		return nodes, diags
	}
	list, err := conn.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		diags.AddError("Nodes not listed", err.Error())
		return nil, diags
	}
	if len(list.Items) == 0 {
		diags.AddWarning("No node selected", fmt.Sprintf("No node matches the label selector %q, so the action did nothing.", selector))
	}
	slices.SortFunc(list.Items, func(a, b corev1.Node) int { return strings.Compare(a.Name, b.Name) })
	return list.Items, diags
}

// validateNodeTarget requires either a name or a label selector that names at
// least one label. An empty selector would match every node.
func validateNodeTarget(name, selector types.String, diags *diag.Diagnostics) {
	if diags.HasError() || name.IsUnknown() || selector.IsUnknown() {
		return
	}
	if name.IsNull() == selector.IsNull() {
		diags.AddError("Invalid node selection", "Set exactly one of `name` and `label_selector`.")
		return
	}
	if selector.IsNull() {
		return
	}
	if parsed, err := labels.Parse(selector.ValueString()); err != nil {
		diags.AddAttributeError(path.Root("label_selector"), "Invalid label selector", err.Error())
	} else if parsed.Empty() {
		diags.AddAttributeError(path.Root("label_selector"), "Invalid label selector", "The selector must name at least one label.")
	}
}

func nodeNameAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:            true,
		MarkdownDescription: "Name of one node. Set either `name` or `label_selector`.",
		Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
	}
}

func nodeSelectorAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true,
		MarkdownDescription: "Label selector of the nodes, such as `node-group=blue` or `node-group in (blue, green)`, " +
			"in the form `kubectl` takes with `--selector`. Set either `name` or `label_selector`.",
	}
}

func nodeClient(meta func() any, diags *diag.Diagnostics) kubernetes.Interface {
	clients, _, d := common.ResolveSDKv2Meta(meta)
	diags.Append(d...)
	if diags.HasError() {
		return nil
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client unavailable", err.Error())
	}
	return conn
}
