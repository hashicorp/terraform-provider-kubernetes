// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/utils/ptr"
)

func (r *NodeTaint) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan NodeTaintModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	nodes := conn.CoreV1().Nodes()

	nodeName := plan.Metadata[0].Name.ValueString()
	if _, err = nodes.Get(ctx, nodeName, metav1.GetOptions{}); err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read node %q", nodeName), err.Error())
		return
	}

	applyNodeTaints(ctx, nodes, nodeName, plan.Taint, plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(nodeTaintID(nodeName, plan.Taint))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *NodeTaint) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state NodeTaintModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	nodes := conn.CoreV1().Nodes()

	nodeName := state.Metadata[0].Name.ValueString()
	node, err := nodes.Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// As in SDKv2: warn and keep state, rather than removing the resource and
			// planning to taint a node that no longer exists.
			resp.Diagnostics.AddWarning("Node has been deleted",
				fmt.Sprintf("The underlying node %q has been deleted. You should remove it from your configuration.", nodeName))
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read node %q", nodeName), err.Error())
		return
	}

	if len(node.Spec.Taints) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	// As in SDKv2, state holds every taint on the node, not only the configured ones:
	// spec.taints is an atomic list, so an apply replaces all of it.
	state.Taint = flattenNodeTaints(node.Spec.Taints)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *NodeTaint) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state NodeTaintModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	nodes := conn.CoreV1().Nodes()

	nodeName := plan.Metadata[0].Name.ValueString()
	if _, err = nodes.Get(ctx, nodeName, metav1.GetOptions{}); err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read node %q", nodeName), err.Error())
		return
	}

	// SDKv2 applied on every update. Skip the apply when nothing it sends has changed, so a
	// plan that differs only in Terraform-side values does not re-assert ownership of taints
	// edited since the plan was made. A null force sends false, as in SDKv2.
	changed := !taintsEqual(plan.Taint, state.Taint) ||
		plan.FieldManager.ValueString() != state.FieldManager.ValueString() ||
		plan.Force.ValueBool() != state.Force.ValueBool()
	if changed {
		applyNodeTaints(ctx, nodes, nodeName, plan.Taint, plan.FieldManager.ValueString(), plan.Force.ValueBool(), &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	plan.ID = types.StringValue(nodeTaintID(nodeName, plan.Taint))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *NodeTaint) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state NodeTaintModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}
	nodes := conn.CoreV1().Nodes()

	nodeName := state.Metadata[0].Name.ValueString()
	if _, err = nodes.Get(ctx, nodeName, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			// The node is gone, and its taints with it.
			return
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Failed to read node %q", nodeName), err.Error())
		return
	}

	// Applying an empty list gives up the taints this field manager owned.
	applyNodeTaints(ctx, nodes, nodeName, nil, state.FieldManager.ValueString(), state.Force.ValueBool(), &resp.Diagnostics)
}

// applyNodeTaints sends a server-side apply patch holding only the node's taints, the same
// body SDKv2 sent.
func applyNodeTaints(ctx context.Context, nodes corev1client.NodeInterface, nodeName string, taints []NodeTaintTaintModel, fieldManager string, force bool, diags *diag.Diagnostics) {
	taintList := make([]map[string]any, 0, len(taints))
	for _, t := range taints {
		taintList = append(taintList, map[string]any{
			"key":    t.Key.ValueString(),
			"value":  t.Value.ValueString(),
			"effect": t.Effect.ValueString(),
		})
	}
	patchObj := map[string]any{
		"apiVersion": nodeAPIVersion,
		"kind":       nodeKind,
		"metadata": map[string]any{
			"name": nodeName,
		},
		"spec": map[string]any{
			"taints": taintList,
		},
	}

	patchBytes, err := json.Marshal(patchObj)
	if err != nil {
		diags.AddError("Failed to marshal patch", err.Error())
		return
	}

	_, err = nodes.Patch(ctx, nodeName, k8stypes.ApplyPatchType, patchBytes, metav1.PatchOptions{
		FieldManager: fieldManager,
		Force:        ptr.To(force),
	})
	if err != nil {
		if apierrors.IsConflict(err) {
			diags.AddError("Field manager conflict",
				fmt.Sprintf(`Another client is managing a field Terraform tried to update. Set "force" to true to override: %v`, err))
			return
		}
		diags.AddError(fmt.Sprintf("Failed to apply taints to node %q", nodeName), err.Error())
	}
}

func flattenNodeTaints(in []v1.Taint) []NodeTaintTaintModel {
	out := make([]NodeTaintTaintModel, len(in))
	for i, t := range in {
		out[i] = NodeTaintTaintModel{
			Key:    types.StringValue(t.Key),
			Value:  types.StringValue(t.Value),
			Effect: types.StringValue(string(t.Effect)),
		}
	}
	return out
}

func taintsEqual(a, b []NodeTaintTaintModel) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Key.Equal(b[i].Key) || !a[i].Value.Equal(b[i].Value) || !a[i].Effect.Equal(b[i].Effect) {
			return false
		}
	}
	return true
}

// nodeTaintID is SDKv2's nodeTaintToId: the node name followed by ",key=value:effect" for
// each taint, in order.
func nodeTaintID(nodeName string, taints []NodeTaintTaintModel) string {
	id := nodeName
	for _, t := range taints {
		id += fmt.Sprintf(",%s=%s:%s", t.Key.ValueString(), t.Value.ValueString(), t.Effect.ValueString())
	}
	return id
}
