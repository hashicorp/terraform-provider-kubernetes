// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	resourcev1 "k8s.io/api/resource/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type resourceClaimModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *claimSpecModel                  `tfsdk:"spec"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// read sets the model from the object. It keeps the label and annotation keys
// that the model already manages and its spelling of unchanged spec values.
func (m *resourceClaimModel) read(ctx context.Context, object *resourcev1.ResourceClaim, filters kubernetes.MetadataFilters) diag.Diagnostics {
	metadata, diags := common.FlattenNamespacedMetadata(ctx, object.ObjectMeta, m.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	m.ID = types.StringValue(kubernetes.BuildId(object.ObjectMeta))
	m.Metadata = metadata
	m.Spec = flattenClaimSpec(object.Spec, m.Spec)
	return diags
}

// written records the plan after a write, with the values Kubernetes chose
// for those the plan left unknown.
func (m *resourceClaimModel) written(ctx context.Context, state *tfsdk.State, plan tfsdk.Plan, object *resourcev1.ResourceClaim, filters kubernetes.MetadataFilters) diag.Diagnostics {
	return common.SetWriteResult(ctx, state, plan, func(actual *tfsdk.State) diag.Diagnostics {
		diags := m.read(ctx, object, filters)
		return append(diags, actual.Set(ctx, m)...)
	})
}

func (r *ResourceClaim) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceClaimModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	spec := plan.Spec.expand(path.Root("spec"), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := conn.ResourceV1().ResourceClaims(metadata.Namespace).Create(ctx, &resourcev1.ResourceClaim{ObjectMeta: metadata, Spec: spec}, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating ResourceClaim", explain(conn.Discovery(), "resourceclaims", err).Error())
		return
	}
	if err := claimSpecDropped(spec, object.Spec); err != nil {
		resp.Diagnostics.AddError("Error creating ResourceClaim", err.Error())
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimKind, object.Namespace, object.Name))...)
}

func (r *ResourceClaim) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceClaimModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaim ID", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimKind, namespace, name))...)
	timeout, diags := state.Timeouts.Read(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := conn.ResourceV1().ResourceClaims(namespace).Get(ctx, name, metav1.GetOptions{})
	if err = explain(conn.Discovery(), "resourceclaims", err); apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ResourceClaim", err.Error())
		return
	}
	resp.Diagnostics.Append(state.read(ctx, object, filters)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes labels and annotations; a spec change replaces the claim.
func (r *ResourceClaim) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state resourceClaimModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaim ID", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimKind, namespace, name))...)
	timeout, diags := plan.Timeouts.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := patch(ctx, conn.ResourceV1().ResourceClaims(namespace), name, state.Metadata[0].MetadataModel, plan.Metadata[0].MetadataModel)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ResourceClaim", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
}

func (r *ResourceClaim) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceClaimModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaim ID", err.Error())
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, _, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := deleteAndWait(ctx, conn.Discovery(), "resourceclaims", conn.ResourceV1().ResourceClaims(namespace), name); err != nil {
		resp.Diagnostics.AddError("Error deleting ResourceClaim", err.Error())
	}
}
