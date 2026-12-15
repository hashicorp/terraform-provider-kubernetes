// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	resourcev1 "k8s.io/api/resource/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type deviceClassModel struct {
	ID       types.String           `tfsdk:"id"`
	Metadata []common.MetadataModel `tfsdk:"metadata"`
	Spec     *deviceClassSpecModel  `tfsdk:"spec"`
	Timeouts timeouts.Value         `tfsdk:"timeouts"`
}

type deviceClassSpecModel struct {
	Selectors            []selectorModel    `tfsdk:"selectors"`
	Config               []classConfigModel `tfsdk:"config"`
	ExtendedResourceName types.String       `tfsdk:"extended_resource_name"`
}

type classConfigModel struct {
	Opaque *opaqueModel `tfsdk:"opaque"`
}

func (m *deviceClassSpecModel) expand() resourcev1.DeviceClassSpec {
	spec := resourcev1.DeviceClassSpec{
		Selectors:            expandSelectors(m.Selectors),
		ExtendedResourceName: m.ExtendedResourceName.ValueStringPointer(),
	}
	for _, config := range m.Config {
		spec.Config = append(spec.Config, resourcev1.DeviceClassConfiguration{DeviceConfiguration: config.Opaque.expand()})
	}
	return spec
}

// read sets the model from the object. It keeps the label and annotation keys
// that the model already manages and its spelling of unchanged parameters.
func (m *deviceClassModel) read(ctx context.Context, object *resourcev1.DeviceClass, filters kubernetes.MetadataFilters) diag.Diagnostics {
	metadata, diags := common.FlattenMetadata(ctx, object.ObjectMeta, m.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	var prior deviceClassSpecModel
	if m.Spec != nil {
		prior = *m.Spec
	}
	m.ID = types.StringValue(object.Name)
	m.Metadata = metadata
	m.Spec = &deviceClassSpecModel{
		Selectors:            flattenSelectors(object.Spec.Selectors),
		ExtendedResourceName: types.StringPointerValue(object.Spec.ExtendedResourceName),
	}
	for i, config := range object.Spec.Config {
		m.Spec.Config = append(m.Spec.Config, classConfigModel{Opaque: flattenOpaque(config.DeviceConfiguration, elementAt(prior.Config, i).Opaque)})
	}
	return diags
}

// written records the plan after a write, with the values Kubernetes chose
// for those the plan left unknown.
func (m *deviceClassModel) written(ctx context.Context, state *tfsdk.State, plan tfsdk.Plan, object *resourcev1.DeviceClass, filters kubernetes.MetadataFilters) diag.Diagnostics {
	return common.SetWriteResult(ctx, state, plan, func(actual *tfsdk.State) diag.Diagnostics {
		diags := m.read(ctx, object, filters)
		return append(diags, actual.Set(ctx, m)...)
	})
}

func (r *DeviceClass) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan deviceClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	spec := plan.Spec.expand()
	object, err := conn.ResourceV1().DeviceClasses().Create(ctx, &resourcev1.DeviceClass{ObjectMeta: metadata, Spec: spec}, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating DeviceClass", explain(conn.Discovery(), "deviceclasses", err).Error())
		return
	}
	if err := extendedResourceDropped(spec, object.Spec); err != nil {
		resp.Diagnostics.AddError("Error creating DeviceClass", err.Error())
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, clusterIdentity(deviceClassKind, object.Name))...)
}

func (r *DeviceClass) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state deviceClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, clusterIdentity(deviceClassKind, name))...)
	timeout, diags := state.Timeouts.Read(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := conn.ResourceV1().DeviceClasses().Get(ctx, name, metav1.GetOptions{})
	if err = explain(conn.Discovery(), "deviceclasses", err); apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading DeviceClass", err.Error())
		return
	}
	resp.Diagnostics.Append(state.read(ctx, object, filters)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *DeviceClass) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state deviceClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, clusterIdentity(deviceClassKind, name))...)
	timeout, diags := plan.Timeouts.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// "add" sets the whole spec, whether or not the stored object has one.
	spec := plan.Spec.expand()
	object, err := patch(ctx, conn.ResourceV1().DeviceClasses(), name, state.Metadata[0], plan.Metadata[0],
		&kubernetes.AddOperation{Path: "/spec", Value: spec})
	if err != nil {
		resp.Diagnostics.AddError("Error updating DeviceClass", err.Error())
		return
	}
	if err := extendedResourceDropped(spec, object.Spec); err != nil {
		resp.Diagnostics.AddError("Error updating DeviceClass", err.Error())
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
}

func (r *DeviceClass) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state deviceClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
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
	if err := deleteAndWait(ctx, conn.Discovery(), "deviceclasses", conn.ResourceV1().DeviceClasses(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error deleting DeviceClass", err.Error())
	}
}
