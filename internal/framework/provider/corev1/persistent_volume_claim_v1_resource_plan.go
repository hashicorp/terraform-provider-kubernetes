// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func (r *PersistentVolumeClaimV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || req.Config.Raw.IsNull() {
		return
	}
	var planned, prior types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("spec"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("spec"), &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !planned.Equal(prior) {
		r.planSpecReplacement(ctx, req, prior, planned, resp)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	// The name, namespace and generate_name replace the claim through their own plan modifiers.
	metadata := path.Root("metadata").AtListIndex(0)
	if len(resp.RequiresReplace) > 0 || attributeChanges(ctx, req, metadata.AtName("name")) ||
		attributeChanges(ctx, req, metadata.AtName("namespace")) || attributeChanges(ctx, req, metadata.AtName("generate_name")) {
		r.planReplacementPreflight(ctx, req, resp)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	plan, unchanged, err := common.NoOpPlan(req.Config.Raw, req.Plan.Raw, req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Unable to normalize persistent volume claim plan", err.Error())
		return
	}
	if unchanged {
		resp.Plan.Raw = plan
	}
}

const claimObject = "persistent volume claim"

// planSpecReplacement replaces the claim when an argument changes other than
// the requests and the volume attributes class, or when the storage request
// shrinks: Kubernetes only lets requests grow. The API values are compared, so
// that a different spelling of an unset or equal value does not replace the
// claim. Each argument is judged on its own, so that a value still unknown in
// one does not hide a change to another, and an unknown value never replaces
// the claim.
func (r *PersistentVolumeClaimV1) planSpecReplacement(ctx context.Context, req resource.ModifyPlanRequest, prior, planned types.List, resp *resource.ModifyPlanResponse) {
	if len(planned.Elements()) != 1 || len(prior.Elements()) != 1 {
		return
	}
	adapter := persistentVolumeClaimSpecAdapter()
	before, err := kubernetes.ExpandPersistentVolumeClaimSpec(adapter.ToSDKv2(prior))
	if err != nil {
		// The state does not describe the claim; let the update report it.
		return
	}
	// with expands the claim's spec with one argument taken from the plan.
	with := func(take func(spec, plan map[string]interface{})) (*corev1.PersistentVolumeClaimSpec, error) {
		spec, plan := adapter.ToSDKv2(prior), adapter.ToSDKv2(planned)
		take(spec[0].(map[string]interface{}), plan[0].(map[string]interface{}))
		return kubernetes.ExpandPersistentVolumeClaimSpec(spec)
	}
	resources := func(name string) func(spec, plan map[string]interface{}) {
		return func(spec, plan map[string]interface{}) {
			to, from := claimResources(spec), claimResources(plan)
			if to != nil && from != nil {
				to[name] = from[name]
			}
		}
	}
	spec := planned.Elements()[0].(types.Object).Attributes()
	specPath := path.Root("spec").AtListIndex(0)
	resourcesPath := specPath.AtName("resources").AtListIndex(0)
	var limits, requests attr.Value
	if list, ok := spec["resources"].(types.List); ok && len(list.Elements()) == 1 {
		attributes := list.Elements()[0].(types.Object).Attributes()
		limits, requests = attributes["limits"], attributes["requests"]
	}

	r.planAssignedReplacement(ctx, req, prior.Elements()[0].(types.Object).Attributes(), spec, resp)
	if resp.Diagnostics.HasError() {
		return
	}

	if now := spec["access_modes"]; !fullyKnown(ctx, now) {
		warnUnknownImmutable(&resp.Diagnostics, specPath.AtName("access_modes"), claimObject)
	} else if !now.Equal(prior.Elements()[0].(types.Object).Attributes()["access_modes"]) {
		resp.RequiresReplace = append(resp.RequiresReplace, specPath.AtName("access_modes"))
	}

	if !fullyKnown(ctx, spec["selector"]) {
		warnUnknownImmutable(&resp.Diagnostics, specPath.AtName("selector"), claimObject)
	} else if after, err := with(func(spec, plan map[string]interface{}) { spec["selector"] = plan["selector"] }); err == nil &&
		!apiequality.Semantic.DeepEqual(before.Selector, after.Selector) {
		resp.RequiresReplace = append(resp.RequiresReplace, specPath.AtName("selector"))
	}

	for _, name := range []string{"data_source", "data_source_ref"} {
		var configured types.Object
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, specPath.AtName(name), &configured)...)
		if !fullyKnown(ctx, spec[name]) {
			// An omitted data source that follows its counterpart is derived by Kubernetes.
			if !configured.IsNull() {
				warnUnknownImmutable(&resp.Diagnostics, specPath.AtName(name), claimObject)
			}
		} else if after, err := with(func(spec, plan map[string]interface{}) { spec[name] = plan[name] }); err == nil &&
			(!apiequality.Semantic.DeepEqual(before.DataSource, after.DataSource) || !apiequality.Semantic.DeepEqual(before.DataSourceRef, after.DataSourceRef)) {
			resp.RequiresReplace = append(resp.RequiresReplace, specPath.AtName(name))
		}
	}

	if limits != nil {
		if !fullyKnown(ctx, limits) {
			warnUnknownImmutable(&resp.Diagnostics, resourcesPath.AtName("limits"), claimObject)
		} else if after, err := with(resources("limits")); err != nil {
			resp.Diagnostics.AddAttributeError(resourcesPath.AtName("limits"), "Invalid resource quantity", err.Error())
		} else if !apiequality.Semantic.DeepEqual(before.Resources.Limits, after.Resources.Limits) {
			resp.RequiresReplace = append(resp.RequiresReplace, resourcesPath.AtName("limits"))
		}
	}

	// The storage request is judged on its own, so that a request for another
	// resource that is still unknown does not hide a missing, invalid or
	// smaller one. Kubernetes rejects a claim without a positive storage
	// request, so replacing the claim for one would only destroy it.
	requested, ok := requests.(types.Map)
	if !ok || requested.IsUnknown() {
		return
	}
	requestsPath := resourcesPath.AtName("requests")
	was, had := before.Resources.Requests[corev1.ResourceStorage]
	storage, _ := requested.Elements()[string(corev1.ResourceStorage)].(types.String)
	switch {
	case storage.IsUnknown():
		resp.Diagnostics.AddAttributeWarning(requestsPath, "Storage request is not known until apply",
			"Kubernetes does not allow shrinking the storage request of a persistent volume claim. If the request turns out smaller, the apply fails without changing the persistent volume claim, and the next plan replaces it.")
	case storage.IsNull():
		if had {
			resp.Diagnostics.AddAttributeError(requestsPath, "Missing storage request",
				"A persistent volume claim must request storage. Set resources.requests.storage.")
		}
	default:
		now, err := k8sresource.ParseQuantity(storage.ValueString())
		switch {
		case err != nil:
			resp.Diagnostics.AddAttributeError(requestsPath, "Invalid storage request", err.Error())
		case now.Sign() <= 0:
			resp.Diagnostics.AddAttributeError(requestsPath, "Invalid storage request",
				"resources.requests.storage must be greater than zero.")
		case had && now.Cmp(was) < 0:
			resp.RequiresReplace = append(resp.RequiresReplace, requestsPath)
		}
	}
}

// planAssignedReplacement replaces the claim when volume_name,
// storage_class_name or volume_mode changes. State can hold "" where
// Kubernetes has since assigned a value, so a value set over "" is compared
// with the claim in Kubernetes: writing down the assigned value is no change.
func (r *PersistentVolumeClaimV1) planAssignedReplacement(ctx context.Context, req resource.ModifyPlanRequest, prior, planned map[string]attr.Value, resp *resource.ModifyPlanResponse) {
	assigned := map[string]func(*corev1.PersistentVolumeClaimSpec) string{
		"volume_name":        func(spec *corev1.PersistentVolumeClaimSpec) string { return spec.VolumeName },
		"storage_class_name": func(spec *corev1.PersistentVolumeClaimSpec) string { return ptr.Deref(spec.StorageClassName, "") },
		"volume_mode":        func(spec *corev1.PersistentVolumeClaimSpec) string { return string(ptr.Deref(spec.VolumeMode, "")) },
	}
	var live *corev1.PersistentVolumeClaimSpec
	read := false
	for name, value := range assigned {
		was, _ := prior[name].(types.String)
		now, _ := planned[name].(types.String)
		if now.IsUnknown() {
			warnUnknownImmutable(&resp.Diagnostics, path.Root("spec").AtListIndex(0).AtName(name), claimObject)
			continue
		}
		replace := now.ValueString() != was.ValueString()
		if replace && was.ValueString() == "" {
			if !read {
				var id types.String
				resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
				var diags diag.Diagnostics
				live, diags = r.liveSpec(ctx, id.ValueString())
				resp.Diagnostics.Append(diags...)
				if resp.Diagnostics.HasError() {
					return
				}
				read = true
			}
			replace = live == nil || value(live) != now.ValueString()
		}
		if replace {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("spec").AtListIndex(0).AtName(name))
		}
	}
}

// liveSpec reads the spec of the claim in Kubernetes, nil when the claim no
// longer exists.
func (r *PersistentVolumeClaimV1) liveSpec(ctx context.Context, id string) (*corev1.PersistentVolumeClaimSpec, diag.Diagnostics) {
	conn, _, diags := mainClientset(r.SDKv2Meta)
	if diags.HasError() {
		return nil, diags
	}
	namespace, name, err := kubernetes.IdParts(id)
	if err != nil {
		diags.AddError("Invalid persistent volume claim ID", err.Error())
		return nil, diags
	}
	ctx, cancel := context.WithTimeout(ctx, persistentVolumePlanReadTimeout)
	defer cancel()
	claim, err := conn.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, diags
	}
	if err != nil {
		diags.AddError("Error reading persistent volume claim", "Setting volume_name, storage_class_name or volume_mode on a claim that has none in state reads the claim to decide whether it must be replaced: "+err.Error())
		return nil, diags
	}
	return &claim.Spec, diags
}

// planReplacementPreflight refuses a plan that replaces the claim with one
// Kubernetes does not accept, or with one whose name another claim holds.
func (r *PersistentVolumeClaimV1) planReplacementPreflight(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var plan, state PersistentVolumeClaimV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || len(plan.Metadata) != 1 {
		return
	}
	planned := plan.Metadata[0]
	unknown := !claimSpecKnown(ctx, req.Config, plan.Spec) || !fullyKnown(ctx, planned.Labels) || !fullyKnown(ctx, planned.Annotations) ||
		planned.Name.IsUnknown() || planned.Namespace.IsUnknown() || planned.GenerateName.IsUnknown()
	newID := ""
	if !planned.Name.IsUnknown() && !planned.Namespace.IsUnknown() && planned.Name.ValueString() != "" {
		newID = planned.Namespace.ValueString() + "/" + planned.Name.ValueString()
	}
	renamed := takesAnotherName(state.ID.ValueString(), newID)
	if unknown && !renamed {
		warnUncheckedReplacement(&resp.Diagnostics, claimObject)
		return
	}
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, persistentVolumePlanReadTimeout)
	defer cancel()
	if renamed {
		if _, err := conn.CoreV1().PersistentVolumeClaims(planned.Namespace.ValueString()).Get(ctx, planned.Name.ValueString(), metav1.GetOptions{}); err == nil {
			refuseReplacement(&resp.Diagnostics, claimObject, fmt.Sprintf("a persistent volume claim named %q already exists.", newID))
			return
		}
	}
	if unknown {
		warnUncheckedReplacement(&resp.Diagnostics, claimObject)
		return
	}
	metadata, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	spec, diags := expandNewClaimSpec(ctx, req.Config, plan.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	claims := conn.CoreV1().PersistentVolumeClaims(metadata.Namespace)
	preview, err := claims.Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metadata, Spec: *spec},
		metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	err = sameNamePreview(err, renamed, func(generateName string) error {
		unnamed := *metadata.DeepCopy()
		unnamed.Name, unnamed.GenerateName = "", generateName
		var retryErr error
		preview, retryErr = claims.Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: unnamed, Spec: *spec},
			metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		return retryErr
	})
	if reason := replacementRejection(err, renamed); reason != "" {
		refuseReplacement(&resp.Diagnostics, claimObject, reason)
		return
	}
	if err == nil {
		if dropped := claimSpecDropped(spec, &preview.Spec); dropped != nil {
			refuseReplacement(&resp.Diagnostics, claimObject, dropped.Error())
			return
		}
	}
	// The plan is the user's to approve; say what it costs for storage.
	var volume types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName("volume_name"), &volume)...)
	if volume.ValueString() != "" {
		resp.Diagnostics.AddWarning("Replacing a bound persistent volume claim",
			fmt.Sprintf("This plan deletes the claim bound to volume %s and creates a new, empty claim. A volume with the reclaim policy Delete is deleted with its data; one with Retain is kept but stays released. Use lifecycle { prevent_destroy = true } on a claim that must never be replaced.", volume.ValueString()))
	}
}

// claimResources returns the resources block from the claim spec passed to the expander.
func claimResources(spec map[string]interface{}) map[string]interface{} {
	list, _ := spec["resources"].([]interface{})
	if len(list) != 1 {
		return nil
	}
	resources, _ := list[0].(map[string]interface{})
	return resources
}

// claimSpecKnown reports whether the planned spec is known, apart from an
// omitted data source that Kubernetes derives from its counterpart.
func claimSpecKnown(ctx context.Context, config tfsdk.Config, spec types.List) bool {
	if len(spec.Elements()) != 1 {
		return fullyKnown(ctx, spec)
	}
	for name, value := range spec.Elements()[0].(types.Object).Attributes() {
		if (name == "data_source" || name == "data_source_ref") && value.IsUnknown() {
			var configured types.Object
			if diags := config.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName(name), &configured); !diags.HasError() && configured.IsNull() {
				continue
			}
		}
		if !fullyKnown(ctx, value) {
			return false
		}
	}
	return true
}

func fullyKnown(ctx context.Context, value attr.Value) bool {
	if value == nil {
		return true
	}
	raw, err := value.ToTerraformValue(ctx)
	return err == nil && raw.IsFullyKnown()
}
