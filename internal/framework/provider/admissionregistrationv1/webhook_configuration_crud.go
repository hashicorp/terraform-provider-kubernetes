// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func (r *WebhookConfigurationV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan webhookConfigurationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	conn, _, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	if len(plan.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid "+r.kind.object+" plan", "Exactly one metadata block is required.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	object, err := r.kind.api.create(ctx, conn, metadata, r.kind.adapter().ToSDKv2(plan.Webhook))
	if err != nil {
		resp.Diagnostics.AddError("Error creating "+r.kind.object, err.Error())
		return
	}
	// The plan is recorded as written, so that what Kubernetes or admission
	// changed shows as drift on the next refresh.
	plan.ID = types.StringValue(object.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], object.ObjectMeta)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, r.identity(object.Name))...)
}

func (r *WebhookConfigurationV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state webhookConfigurationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, r.identity(name))...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	object, err := r.kind.api.get(ctx, conn, name)
	if apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading "+r.kind.object, err.Error())
		return
	}
	state.ID = types.StringValue(object.Name)
	state.Metadata, diags = common.FlattenMetadata(ctx, object.ObjectMeta, state.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	keepEmptySelectors(object.webhooks, state.Webhook)
	state.Webhook, diags = r.kind.adapter().FromSDKv2(object.webhooks, state.Webhook)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update patches the metadata, and replaces all webhooks when any changed.
func (r *WebhookConfigurationV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state webhookConfigurationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid "+r.kind.object+" plan", "Exactly one metadata block is required.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, r.identity(name))...)
	conn, _, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ops := common.MetadataPatchOps("/metadata/", state.Metadata[0], plan.Metadata[0])
	if !plan.Webhook.Equal(state.Webhook) {
		ops = append(ops, &kubernetes.ReplaceOperation{Path: "/webhooks", Value: r.kind.api.expand(r.kind.adapter().ToSDKv2(plan.Webhook))})
	}
	var object *webhookConfiguration
	var err error
	// A plan that changes only Terraform state sends no patch.
	if len(ops) == 0 {
		object, err = r.kind.api.get(ctx, conn, name)
	} else {
		var data []byte
		if data, err = ops.MarshalJSON(); err == nil {
			object, err = r.kind.api.patch(ctx, conn, name, data)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating "+r.kind.object, err.Error())
		return
	}
	plan.ID = types.StringValue(object.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], object.ObjectMeta)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *WebhookConfigurationV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state webhookConfigurationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	conn, _, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.kind.api.delete(ctx, conn, state.ID.ValueString()); err != nil && !apierrors.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting "+r.kind.object, err.Error())
	}
}

// keepEmptySelectors restores a selector block that prior has and the
// flattener dropped as empty: Kubernetes reports an omitted selector and an
// empty one alike.
func keepEmptySelectors(webhooks []interface{}, prior types.List) {
	previous := prior.Elements()
	for i, webhook := range webhooks {
		if i >= len(previous) {
			return
		}
		flat, _ := webhook.(map[string]interface{})
		object, ok := previous[i].(types.Object)
		if flat == nil || !ok {
			continue
		}
		for _, name := range []string{"namespace_selector", "object_selector"} {
			selector, _ := object.Attributes()[name].(types.List)
			if _, set := flat[name]; !set && len(selector.Elements()) == 1 {
				flat[name] = []interface{}{map[string]interface{}{}}
			}
		}
	}
}
