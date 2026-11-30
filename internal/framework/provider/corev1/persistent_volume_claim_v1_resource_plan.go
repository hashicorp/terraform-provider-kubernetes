// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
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
		r.planSpecReplacement(ctx, prior, planned, resp)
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

// planSpecReplacement replaces the claim when the selector or the limits
// change, or the storage request shrinks: Kubernetes only lets requests grow.
// The API values are compared, so that a different spelling of an unset or
// equal value does not replace the claim. Each argument is judged on its own,
// so that a value still unknown in one does not hide a change to another.
func (r *PersistentVolumeClaimV1) planSpecReplacement(ctx context.Context, prior, planned types.List, resp *resource.ModifyPlanResponse) {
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

	// An unknown selector or limit may differ from the claim's.
	if !fullyKnown(ctx, spec["selector"]) {
		resp.RequiresReplace = append(resp.RequiresReplace, specPath.AtName("selector"))
	} else if after, err := with(func(spec, plan map[string]interface{}) { spec["selector"] = plan["selector"] }); err == nil &&
		!apiequality.Semantic.DeepEqual(before.Selector, after.Selector) {
		resp.RequiresReplace = append(resp.RequiresReplace, specPath.AtName("selector"))
	}

	if limits != nil {
		if !fullyKnown(ctx, limits) {
			resp.RequiresReplace = append(resp.RequiresReplace, resourcesPath.AtName("limits"))
		} else if after, err := with(resources("limits")); err != nil {
			resp.Diagnostics.AddAttributeError(resourcesPath.AtName("limits"), "Invalid resource quantity", err.Error())
		} else if !apiequality.Semantic.DeepEqual(before.Resources.Limits, after.Resources.Limits) {
			resp.RequiresReplace = append(resp.RequiresReplace, resourcesPath.AtName("limits"))
		}
	}

	// The storage request is judged on its own, so that a request for another
	// resource that is still unknown does not hide a missing, invalid or
	// smaller one. Kubernetes rejects a claim without a positive storage
	// request, so replacing the claim for one would only destroy it. An unknown
	// storage request is no reason to replace the claim either: Kubernetes
	// rejects a smaller one when it is applied.
	requested, ok := requests.(types.Map)
	if !ok || requested.IsUnknown() {
		return
	}
	requestsPath := resourcesPath.AtName("requests")
	was, had := before.Resources.Requests[corev1.ResourceStorage]
	storage, _ := requested.Elements()[string(corev1.ResourceStorage)].(types.String)
	switch {
	case storage.IsUnknown():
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

// claimResources returns the resources block of an SDKv2-shaped claim spec.
func claimResources(spec map[string]interface{}) map[string]interface{} {
	list, _ := spec["resources"].([]interface{})
	if len(list) != 1 {
		return nil
	}
	resources, _ := list[0].(map[string]interface{})
	return resources
}

func fullyKnown(ctx context.Context, value attr.Value) bool {
	if value == nil {
		return true
	}
	raw, err := value.ToTerraformValue(ctx)
	return err == nil && raw.IsFullyKnown()
}
