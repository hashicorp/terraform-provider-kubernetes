// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	arv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (r *ValidatingAdmissionPolicyBinding) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ValidatingAdmissionPolicyBindingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	defaultTimeout, _ := time.ParseDuration("20m")
	timeout, d := plan.Timeouts.Create(ctx, defaultTimeout)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	obj := &arv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:         plan.Metadata.Name.ValueString(),
			GenerateName: plan.Metadata.GenerateName.ValueString(),
			Labels:       expandStringMap(plan.Metadata.Labels),
			Annotations:  expandStringMap(plan.Metadata.Annotations),
		},
		Spec: expandValidatingAdmissionPolicyBindingSpec(plan.Spec),
	}

	out, err := conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error creating ValidatingAdmissionPolicyBinding",
			fmt.Sprintf("Failed to create policy binding %q: %s", cmp.Or(obj.Name, obj.GenerateName), err.Error()),
		)
		return
	}

	setValidatingAdmissionPolicyBindingComputed(out, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, validatingAdmissionPolicyBindingIdentity(out.Name))...)
}

func (r *ValidatingAdmissionPolicyBinding) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ValidatingAdmissionPolicyBindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	defaultTimeout, _ := time.ParseDuration("20m")
	timeout, d := state.Timeouts.Read(ctx, defaultTimeout)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.Metadata.Name.ValueString()
	out, err := conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// Terraform before 1.12 sends no identity on refresh, upgraded pre-identity
		// state has only null fields, and the framework requires one when Read
		// removes a missing object.
		if resp.Identity != nil && resp.Identity.Raw.IsFullyNull() {
			resp.Diagnostics.Append(resp.Identity.Set(ctx, validatingAdmissionPolicyBindingIdentity(name))...)
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"error reading ValidatingAdmissionPolicyBinding",
			fmt.Sprintf("Failed to read policy binding %q: %s", name, err.Error()),
		)
		return
	}

	setValidatingAdmissionPolicyBindingComputed(out, &state)
	filters := r.SDKv2Meta().(kubernetes.MetadataFilters)
	if labels := managedMetadata(out.Labels, state.Metadata.Labels, filters.GetIgnoreLabels()); len(labels) > 0 || len(state.Metadata.Labels) > 0 {
		state.Metadata.Labels = flattenStringMap(labels)
	}
	if annotations := managedMetadata(out.Annotations, state.Metadata.Annotations, filters.GetIgnoreAnnotations()); len(annotations) > 0 || len(state.Metadata.Annotations) > 0 {
		state.Metadata.Annotations = flattenStringMap(annotations)
	}
	state.Spec = refreshValidatingAdmissionPolicyBindingSpec(state.Spec, out.Spec)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, validatingAdmissionPolicyBindingIdentity(out.Name))...)
}

func (r *ValidatingAdmissionPolicyBinding) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ValidatingAdmissionPolicyBindingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	defaultTimeout, _ := time.ParseDuration("20m")
	timeout, d := plan.Timeouts.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := plan.Metadata.Name.ValueString()
	cur, err := conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"read before update failed",
			fmt.Sprintf("Failed to read policy binding %q before update: %s", name, err.Error()),
		)
		return
	}

	filters := r.SDKv2Meta().(kubernetes.MetadataFilters)
	cur.Spec = expandValidatingAdmissionPolicyBindingSpec(plan.Spec)
	cur.ObjectMeta.Labels = withUnmanagedMetadata(cur.Labels, plan.Metadata.Labels, state.Metadata.Labels, filters.GetIgnoreLabels())
	cur.ObjectMeta.Annotations = withUnmanagedMetadata(cur.Annotations, plan.Metadata.Annotations, state.Metadata.Annotations, filters.GetIgnoreAnnotations())

	out, err := conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Update(ctx, cur, metav1.UpdateOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error updating ValidatingAdmissionPolicyBinding",
			fmt.Sprintf("Failed to update policy binding %q: %s", name, err.Error()),
		)
		return
	}

	setValidatingAdmissionPolicyBindingComputed(out, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, validatingAdmissionPolicyBindingIdentity(out.Name))...)
}

func (r *ValidatingAdmissionPolicyBinding) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ValidatingAdmissionPolicyBindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	defaultTimeout, _ := time.ParseDuration("20m")
	timeout, d := state.Timeouts.Delete(ctx, defaultTimeout)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.Metadata.Name.ValueString()
	err = conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		resp.Diagnostics.AddError(
			"error deleting ValidatingAdmissionPolicyBinding",
			fmt.Sprintf("Failed to delete policy binding %q: %s", name, err.Error()),
		)
		return
	}
}

func (r *ValidatingAdmissionPolicyBinding) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var name string

	if req.ID != "" {
		name = req.ID
	} else {
		var identityData ValidatingAdmissionPolicyIdentityModel
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		want := validatingAdmissionPolicyBindingIdentity("")
		if !identityData.APIVersion.Equal(want.APIVersion) || !identityData.Kind.Equal(want.Kind) || identityData.Name.ValueString() == "" {
			resp.Diagnostics.AddError("Invalid import identity", `Import requires api_version = "admissionregistration.k8s.io/v1", kind = "ValidatingAdmissionPolicyBinding" and a nonempty name.`)
			return
		}
		name = identityData.Name.ValueString()
	}

	conn, err := r.SDKv2Meta().(kubernetes.KubeClientsets).MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	out, err := conn.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error importing ValidatingAdmissionPolicyBinding",
			fmt.Sprintf("Failed to import policy binding %q: %s", name, err.Error()),
		)
		return
	}

	var state ValidatingAdmissionPolicyBindingModel
	state.Timeouts = timeouts.Value{
		Object: types.ObjectNull(map[string]attr.Type{
			"create": types.StringType,
			"delete": types.StringType,
			"read":   types.StringType,
			"update": types.StringType,
		}),
	}

	setValidatingAdmissionPolicyBindingComputed(out, &state)
	if out.GenerateName != "" {
		state.Metadata.GenerateName = types.StringValue(out.GenerateName)
	}
	filters := r.SDKv2Meta().(kubernetes.MetadataFilters)
	if labels := managedMetadata(out.Labels, nil, filters.GetIgnoreLabels()); len(labels) > 0 {
		state.Metadata.Labels = flattenStringMap(labels)
	}
	if annotations := managedMetadata(out.Annotations, nil, filters.GetIgnoreAnnotations()); len(annotations) > 0 {
		state.Metadata.Annotations = flattenStringMap(annotations)
	}
	state.Spec = flattenValidatingAdmissionPolicyBindingSpec(withoutServerDefaults(out.Spec))

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, validatingAdmissionPolicyBindingIdentity(out.Name))...)
}

// setValidatingAdmissionPolicyBindingComputed copies the values only the API
// server knows into the model.
func setValidatingAdmissionPolicyBindingComputed(obj *arv1.ValidatingAdmissionPolicyBinding, model *ValidatingAdmissionPolicyBindingModel) {
	model.ID = types.StringValue(obj.Name)
	model.Metadata.Name = types.StringValue(obj.Name)
	model.Metadata.UID = types.StringValue(string(obj.UID))
	model.Metadata.ResourceVersion = types.StringValue(obj.ResourceVersion)
	model.Metadata.Generation = types.Int64Value(obj.Generation)
}

func validatingAdmissionPolicyBindingIdentity(name string) ValidatingAdmissionPolicyIdentityModel {
	return ValidatingAdmissionPolicyIdentityModel{
		APIVersion: types.StringValue("admissionregistration.k8s.io/v1"),
		Kind:       types.StringValue("ValidatingAdmissionPolicyBinding"),
		Name:       types.StringValue(name),
	}
}
