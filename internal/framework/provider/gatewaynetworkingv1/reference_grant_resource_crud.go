// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// afterWrite records the API-assigned namespace/name and refreshes metadata in
// the plan before Terraform saves the written object.
func (m *referenceGrantModel) afterWrite(object *gatewayv1.ReferenceGrant) {
	m.ID = types.StringValue(object.Namespace + "/" + object.Name)
	common.PopulateNamespacedMetadataFromResponse(&m.Metadata[0], object.ObjectMeta)
}

// Create stores the grant through the API and returns without waiting for a
// controller to enforce it.
func (r *ReferenceGrantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan referenceGrantModel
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
	object, err := client.ReferenceGrants(meta.Namespace).Create(ctx, &gatewayv1.ReferenceGrant{ObjectMeta: meta, Spec: spec}, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if endpointErr := gatewayEndpoint(ctx, discover, "referencegrants", "ReferenceGrant"); endpointErr != nil {
				resp.Diagnostics.AddError("ReferenceGrant API unavailable", endpointErr.Error())
				return
			}
		}
		resp.Diagnostics.AddError("Error creating ReferenceGrant", err.Error())
		return
	}
	plan.afterWrite(object)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, referenceGrantIdentity(object.Namespace, object.Name))...)
}

// Read refreshes permissions and managed metadata. A NotFound removes state
// only after discovery confirms that the ReferenceGrant endpoint is served.
func (r *ReferenceGrantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state referenceGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := namespacedGatewayAPIIDParts(state.ID.ValueString(), "ReferenceGrant")
	if err != nil {
		resp.Diagnostics.AddError("Invalid ReferenceGrant state", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, referenceGrantIdentity(namespace, name))...)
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
	object, err := client.ReferenceGrants(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if endpointErr := gatewayEndpoint(ctx, discover, "referencegrants", "ReferenceGrant"); endpointErr != nil {
			resp.Diagnostics.AddError("ReferenceGrant API unavailable", endpointErr.Error())
			return
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ReferenceGrant", err.Error())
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
	state.Spec, diags = flattenReferenceGrantSpec(ctx, object.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update replaces both permission lists and patches managed metadata keys
// individually, leaving keys outside Terraform state untouched.
func (r *ReferenceGrantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state referenceGrantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := namespacedGatewayAPIIDParts(state.ID.ValueString(), "ReferenceGrant")
	if err != nil {
		resp.Diagnostics.AddError("Invalid ReferenceGrant state", err.Error())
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
	if resp.Diagnostics.HasError() {
		return
	}
	// Merge patch replaces both atomic arrays entirely, including removed target names.
	payload, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"resourceVersion": state.Metadata[0].ResourceVersion.ValueString(),
			"labels":          metadataChanges(state.Metadata[0].Labels, plan.Metadata[0].Labels),
			"annotations":     metadataChanges(state.Metadata[0].Annotations, plan.Metadata[0].Annotations),
		},
		"spec": spec,
	})
	if err != nil {
		resp.Diagnostics.AddError("Error encoding ReferenceGrant update", err.Error())
		return
	}
	object, err := client.ReferenceGrants(namespace).Patch(ctx, name, ktypes.MergePatchType, payload, metav1.PatchOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error updating ReferenceGrant", err.Error())
		return
	}
	plan.afterWrite(object)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, referenceGrantIdentity(namespace, name))...)
}

// Delete waits for the grant to disappear and reports finalizers on timeout. A
// NotFound is accepted only when discovery confirms the endpoint is served.
func (r *ReferenceGrantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state referenceGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := namespacedGatewayAPIIDParts(state.ID.ValueString(), "ReferenceGrant")
	if err != nil {
		resp.Diagnostics.AddError("Invalid ReferenceGrant state", err.Error())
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
	err = client.ReferenceGrants(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		if endpointErr := gatewayEndpoint(ctx, discover, "referencegrants", "ReferenceGrant"); endpointErr != nil {
			resp.Diagnostics.AddError("ReferenceGrant API unavailable", endpointErr.Error())
		}
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting ReferenceGrant", err.Error())
		return
	}
	var finalizers []string
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		object, err := client.ReferenceGrants(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, gatewayEndpoint(ctx, discover, "referencegrants", "ReferenceGrant")
		}
		if err != nil {
			return false, err
		}
		finalizers = object.Finalizers
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for ReferenceGrant deletion", fmt.Sprintf("%s. Remaining finalizers: %v. Resolve finalizers through their owning controller.", err, finalizers))
	}
}
