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

type resourceClaimTemplateModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *claimTemplateSpecModel          `tfsdk:"spec"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type claimTemplateSpecModel struct {
	Metadata *claimMetadataModel `tfsdk:"metadata"`
	Spec     *claimSpecModel     `tfsdk:"spec"`
}

type claimMetadataModel struct {
	Labels      map[string]types.String `tfsdk:"labels"`
	Annotations map[string]types.String `tfsdk:"annotations"`
}

func expandStringMap(values map[string]types.String) map[string]string {
	if values == nil {
		return nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value.ValueString()
	}
	return out
}

func flattenStringMap(values map[string]string) map[string]types.String {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]types.String, len(values))
	for key, value := range values {
		out[key] = types.StringValue(value)
	}
	return out
}

func (m *claimTemplateSpecModel) expand(diags *diag.Diagnostics) resourcev1.ResourceClaimTemplateSpec {
	spec := resourcev1.ResourceClaimTemplateSpec{Spec: m.Spec.expand(path.Root("spec").AtName("spec"), diags)}
	if m.Metadata != nil {
		spec.Labels, spec.Annotations = expandStringMap(m.Metadata.Labels), expandStringMap(m.Metadata.Annotations)
	}
	return spec
}

// read sets the model from the object. It keeps the label and annotation keys
// that the model already manages and its spelling of unchanged spec values.
func (m *resourceClaimTemplateModel) read(ctx context.Context, object *resourcev1.ResourceClaimTemplate, filters kubernetes.MetadataFilters) diag.Diagnostics {
	metadata, diags := common.FlattenNamespacedMetadata(ctx, object.ObjectMeta, m.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	var prior *claimSpecModel
	if m.Spec != nil {
		prior = m.Spec.Spec
	}
	m.ID = types.StringValue(kubernetes.BuildId(object.ObjectMeta))
	m.Metadata = metadata
	m.Spec = &claimTemplateSpecModel{Spec: flattenClaimSpec(object.Spec.Spec, prior)}
	if len(object.Spec.Labels)+len(object.Spec.Annotations) > 0 {
		m.Spec.Metadata = &claimMetadataModel{
			Labels: flattenStringMap(object.Spec.Labels), Annotations: flattenStringMap(object.Spec.Annotations),
		}
	}
	return diags
}

// written records the plan after a write, with the values Kubernetes chose
// for those the plan left unknown.
func (m *resourceClaimTemplateModel) written(ctx context.Context, state *tfsdk.State, plan tfsdk.Plan, object *resourcev1.ResourceClaimTemplate, filters kubernetes.MetadataFilters) diag.Diagnostics {
	return common.SetWriteResult(ctx, state, plan, func(actual *tfsdk.State) diag.Diagnostics {
		diags := m.read(ctx, object, filters)
		return append(diags, actual.Set(ctx, m)...)
	})
}

func (r *ResourceClaimTemplate) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceClaimTemplateModel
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
	spec := plan.Spec.expand(&resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := conn.ResourceV1().ResourceClaimTemplates(metadata.Namespace).Create(ctx, &resourcev1.ResourceClaimTemplate{ObjectMeta: metadata, Spec: spec}, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating ResourceClaimTemplate", explain(conn.Discovery(), "resourceclaimtemplates", err).Error())
		return
	}
	if err := claimSpecDropped(spec.Spec, object.Spec.Spec); err != nil {
		resp.Diagnostics.AddError("Error creating ResourceClaimTemplate", err.Error())
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimTemplateKind, object.Namespace, object.Name))...)
}

func (r *ResourceClaimTemplate) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceClaimTemplateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaimTemplate ID", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimTemplateKind, namespace, name))...)
	timeout, diags := state.Timeouts.Read(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := conn.ResourceV1().ResourceClaimTemplates(namespace).Get(ctx, name, metav1.GetOptions{})
	if err = explain(conn.Discovery(), "resourceclaimtemplates", err); apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ResourceClaimTemplate", err.Error())
		return
	}
	resp.Diagnostics.Append(state.read(ctx, object, filters)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes labels and annotations; a spec change replaces the template.
func (r *ResourceClaimTemplate) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state resourceClaimTemplateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaimTemplate ID", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, namespacedIdentity(resourceClaimTemplateKind, namespace, name))...)
	timeout, diags := plan.Timeouts.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	conn, filters, diags := r.clientset()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	object, err := patch(ctx, conn.ResourceV1().ResourceClaimTemplates(namespace), name, state.Metadata[0].MetadataModel, plan.Metadata[0].MetadataModel)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ResourceClaimTemplate", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.written(ctx, &resp.State, req.Plan, object, filters)...)
}

func (r *ResourceClaimTemplate) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceClaimTemplateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ResourceClaimTemplate ID", err.Error())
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
	if err := deleteAndWait(ctx, conn.Discovery(), "resourceclaimtemplates", conn.ResourceV1().ResourceClaimTemplates(namespace), name); err != nil {
		resp.Diagnostics.AddError("Error deleting ResourceClaimTemplate", err.Error())
	}
}
