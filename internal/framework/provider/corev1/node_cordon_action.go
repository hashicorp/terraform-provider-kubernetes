// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	"k8s.io/kubectl/pkg/drain"
)

var (
	_ action.Action                   = (*NodeScheduleAction)(nil)
	_ action.ActionWithConfigure      = (*NodeScheduleAction)(nil)
	_ action.ActionWithValidateConfig = (*NodeScheduleAction)(nil)
)

// NodeScheduleAction makes one node, or the nodes a label selector matches,
// unschedulable or schedulable again, as kubectl cordon and uncordon do. It
// leaves the pods on the node alone, and changes nothing on a node that is
// already in that state.
type NodeScheduleAction struct {
	SDKv2Meta func() any

	// cordon is true for kubernetes_node_cordon, false for kubernetes_node_uncordon.
	cordon bool
}

type nodeScheduleModel struct {
	Name          types.String `tfsdk:"name"`
	LabelSelector types.String `tfsdk:"label_selector"`
}

func NewNodeCordonAction() action.Action {
	return &NodeScheduleAction{cordon: true}
}

func NewNodeUncordonAction() action.Action {
	return &NodeScheduleAction{}
}

func (a *NodeScheduleAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_uncordon"
	if a.cordon {
		resp.TypeName = req.ProviderTypeName + "_node_cordon"
	}
}

func (a *NodeScheduleAction) Configure(_ context.Context, req action.ConfigureRequest, _ *action.ConfigureResponse) {
	if req.ProviderData != nil {
		a.SDKv2Meta = req.ProviderData.(func() any)
	}
}

func (a *NodeScheduleAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	description := "Makes one node, or the nodes a label selector matches, schedulable again, as `kubectl uncordon` does, " +
		"for example after [`kubernetes_node_cordon`](node_cordon.md) or [`kubernetes_node_drain`](node_drain.md) and maintenance of the nodes."
	if a.cordon {
		description = "Makes one node, or the nodes a label selector matches, unschedulable, as `kubectl cordon` does. " +
			"No new pod is scheduled on the nodes; the pods that run there stay. [`kubernetes_node_drain`](node_drain.md) also evicts them."
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: description,
		Attributes:          map[string]schema.Attribute{"name": nodeNameAttribute(), "label_selector": nodeSelectorAttribute()},
	}
}

func (a *NodeScheduleAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var config nodeScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	validateNodeTarget(config.Name, config.LabelSelector, &resp.Diagnostics)
}

func (a *NodeScheduleAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config nodeScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	conn := nodeClient(a.SDKv2Meta, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	nodes, diags := selectNodes(ctx, conn, config.Name.ValueString(), config.LabelSelector.ValueString())
	resp.Diagnostics.Append(diags...)
	state := "schedulable"
	if a.cordon {
		state = "unschedulable"
	}
	report := common.ActionProgress(resp)
	for i := range nodes {
		if err := drain.RunCordonOrUncordon(&drain.Helper{Ctx: ctx, Client: conn}, &nodes[i], a.cordon); err != nil {
			resp.Diagnostics.AddError("Node not updated", fmt.Sprintf("Node %s could not be made %s: %s", nodes[i].Name, state, err))
			return
		}
		report("Node %s is %s", nodes[i].Name, state)
	}
}
