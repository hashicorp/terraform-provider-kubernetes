// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// afterWrite records API-assigned metadata and status before Terraform saves
// the result.
func (m *gatewayModel) afterWrite(ctx context.Context, object *gatewayv1.Gateway) diag.Diagnostics {
	m.ID = types.StringValue(object.Namespace + "/" + object.Name)
	m.Metadata[0].Name = types.StringValue(object.Name)
	m.Metadata[0].Namespace = types.StringValue(object.Namespace)
	m.Metadata[0].UID = types.StringValue(string(object.UID))
	m.Metadata[0].ResourceVersion = types.StringValue(object.ResourceVersion)
	m.Metadata[0].Generation = types.Int64Value(object.Generation)
	status, diags := flattenGatewayStatus(ctx, object.Status)
	m.Status = status
	return diags
}

// Create implements [resource.Resource]. It returns after the API server stores
// the Gateway, without waiting for controller readiness, and checks discovery
// when NotFound may indicate an unavailable CRD endpoint.
func (r *GatewayResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan gatewayModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, discover, _, diags := r.gatewayClients()
	resp.Diagnostics.Append(diags...)
	meta, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	spec, diags := plan.Spec.expand(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	object, err := client.Gateways(meta.Namespace).Create(ctx, &gatewayv1.Gateway{ObjectMeta: meta, Spec: spec}, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if endpointErr := gatewayEndpoint(ctx, discover, "gateways", "Gateway"); endpointErr != nil {
				resp.Diagnostics.AddError("Gateway API unavailable", endpointErr.Error())
				return
			}
		}
		resp.Diagnostics.AddError("Error creating Gateway", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.afterWrite(ctx, object)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, gatewayIdentity(object.Namespace, object.Name))...)
}

// Read implements [resource.Resource]. It removes state only when NotFound and
// discovery confirms the Gateway endpoint is still served; prior values let
// flatteners preserve managed metadata and null-versus-empty intent.
func (r *GatewayResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state gatewayModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := gatewayIDParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid Gateway state", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, gatewayIdentity(namespace, name))...)
	timeout, diags := state.Timeouts.Read(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, discover, filters, diags := r.gatewayClients()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	object, err := client.Gateways(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if endpointErr := gatewayEndpoint(ctx, discover, "gateways", "Gateway"); endpointErr != nil {
			resp.Diagnostics.AddError("Gateway API unavailable", endpointErr.Error())
			return
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading Gateway", err.Error())
		return
	}
	prior := state.Metadata
	state.Metadata, diags = common.FlattenNamespacedMetadata(ctx, object.ObjectMeta, prior, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	if len(prior) == 1 && len(state.Metadata) == 1 {
		state.Metadata[0].Labels, diags = managedMetadataMap(state.Metadata[0].Labels, prior[0].Labels)
		resp.Diagnostics.Append(diags...)
		state.Metadata[0].Annotations, diags = managedMetadataMap(state.Metadata[0].Annotations, prior[0].Annotations)
		resp.Diagnostics.Append(diags...)
	}
	spec, diags := flattenGatewaySpec(ctx, object.Spec, state.Spec)
	state.Spec = &spec
	resp.Diagnostics.Append(diags...)
	state.Status, diags = flattenGatewayStatus(ctx, object.Status)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// gatewaySpecPatch is shared by Gateway and HTTPRoute so removed nested fields
// become explicit nulls instead of disappearing through omitempty and remaining
// remote.
func gatewaySpecPatch[T any](before, after T) (json.RawMessage, error) {
	oldJSON, err := json.Marshal(before)
	if err != nil {
		return nil, err
	}
	newJSON, err := json.Marshal(after)
	if err != nil {
		return nil, err
	}
	return jsonpatch.CreateMergePatch(oldJSON, newJSON)
}

// Update implements [resource.Resource]. It uses resourceVersion to guard
// against concurrent changes and merge-patches removed spec fields as null;
// metadata changes are limited to keys managed in Terraform state.
func (r *GatewayResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state gatewayModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := gatewayIDParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid Gateway state", err.Error())
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, _, _, diags := r.gatewayClients()
	resp.Diagnostics.Append(diags...)
	spec, diags := plan.Spec.expand(ctx)
	resp.Diagnostics.Append(diags...)
	oldSpec, diags := state.Spec.expand(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	specPatch, err := gatewaySpecPatch(oldSpec, spec)
	if err != nil {
		resp.Diagnostics.AddError("Error encoding Gateway spec update", err.Error())
		return
	}
	patch := map[string]any{
		"metadata": map[string]any{
			"resourceVersion": state.Metadata[0].ResourceVersion.ValueString(),
			"labels":          metadataChanges(state.Metadata[0].Labels, plan.Metadata[0].Labels),
			"annotations":     metadataChanges(state.Metadata[0].Annotations, plan.Metadata[0].Annotations),
		},
		"spec": specPatch,
	}
	payload, err := json.Marshal(patch)
	if err != nil {
		resp.Diagnostics.AddError("Error encoding Gateway update", err.Error())
		return
	}
	object, err := client.Gateways(namespace).Patch(ctx, name, ktypes.MergePatchType, payload, metav1.PatchOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error updating Gateway", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.afterWrite(ctx, object)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, gatewayIdentity(namespace, name))...)
}

// Delete implements [resource.Resource]. It waits for the object to disappear
// so controller finalizers can release infrastructure, reporting finalizers
// on timeout instead of removing them.
func (r *GatewayResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state gatewayModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := gatewayIDParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid Gateway state", err.Error())
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, discover, _, diags := r.gatewayClients()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	err = client.Gateways(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		if endpointErr := gatewayEndpoint(ctx, discover, "gateways", "Gateway"); endpointErr != nil {
			resp.Diagnostics.AddError("Gateway API unavailable", endpointErr.Error())
		}
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting Gateway", err.Error())
		return
	}
	var finalizers []string
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		object, err := client.Gateways(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, gatewayEndpoint(ctx, discover, "gateways", "Gateway")
		}
		if err != nil {
			return false, err
		}
		finalizers = object.Finalizers
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for Gateway deletion", fmt.Sprintf("%s. Remaining finalizers: %v. Allow the controller to release its infrastructure and finalizers.", err, finalizers))
	}
}
