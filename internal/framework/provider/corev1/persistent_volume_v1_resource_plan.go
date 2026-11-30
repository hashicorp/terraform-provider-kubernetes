// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// persistentVolumePlanReadTimeout bounds the read of the live volume while planning.
const persistentVolumePlanReadTimeout = 30 * time.Second

const (
	persistentVolumeAzureManagedError = `Unable to apply Azure Disk configuration. Managed disks require configuration: kind = "Managed"`
	persistentVolumeAzureBlobError    = `Unable to apply Azure Disk configuration. Blob storage disks require configuration: kind = "Shared" or kind = "Dedicated"`
)

// ValidateConfig checks that an Azure disk URI matches its kind: a blob
// storage disk when kind is omitted, "Shared" or "Dedicated", and a managed
// disk when it is "Managed".
func (r *PersistentVolumeV1) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	disk := path.Root("spec").AtListIndex(0).AtName("persistent_volume_source").AtListIndex(0).AtName("azure_disk").AtListIndex(0)
	var kind, uri types.String
	// A path through an absent block reads as null.
	if req.Config.GetAttribute(ctx, disk.AtName("data_disk_uri"), &uri).HasError() ||
		req.Config.GetAttribute(ctx, disk.AtName("kind"), &kind).HasError() ||
		uri.IsNull() || uri.IsUnknown() || kind.IsUnknown() {
		return
	}
	managed := kind.ValueString() == "Managed"
	switch {
	case strings.Contains(uri.ValueString(), "blob.core.windows.net") && managed:
		resp.Diagnostics.AddAttributeError(disk, "Invalid Azure disk configuration", persistentVolumeAzureBlobError)
	case strings.Contains(uri.ValueString(), "/providers/Microsoft.Compute/disks/") && !managed:
		resp.Diagnostics.AddAttributeError(disk, "Invalid Azure disk configuration", persistentVolumeAzureManagedError)
	}
}

func (r *PersistentVolumeV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || req.Config.Raw.IsNull() {
		return
	}
	var planned, prior types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("spec"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("spec"), &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !planned.Equal(prior) && len(planned.Elements()) == 1 && len(prior.Elements()) == 1 {
		r.planSpecReplacement(ctx, req, prior, planned, resp)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	plan, unchanged, err := common.NoOpPlan(req.Config.Raw, req.Plan.Raw, req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Unable to normalize persistent volume plan", err.Error())
		return
	}
	if unchanged {
		resp.Plan.Raw = plan
	}
}

const volumeObject = "persistent volume"

// planSpecReplacement replaces the volume when the volume source or a node
// affinity that is set changes, which Kubernetes does not allow. The API
// values are compared, so that a different spelling of an unset value does not
// replace the volume, and an unknown value never replaces it.
func (r *PersistentVolumeV1) planSpecReplacement(ctx context.Context, req resource.ModifyPlanRequest, prior, planned types.List, resp *resource.ModifyPlanResponse) {
	specPath := path.Root("spec").AtListIndex(0)
	spec := planned.Elements()[0].(types.Object).Attributes()

	source := specPath.AtName("persistent_volume_source")
	if !fullyKnown(ctx, spec["persistent_volume_source"]) {
		warnUnknownImmutable(&resp.Diagnostics, source, volumeObject)
	} else if !apiequality.Semantic.DeepEqual(persistentVolumeSpecPart(prior, "persistent_volume_source"), persistentVolumeSpecPart(planned, "persistent_volume_source")) {
		resp.RequiresReplace = append(resp.RequiresReplace, source)
	}

	// The warnings below describe the volume, so they do not apply when the
	// plan replaces it.
	priorSpec := prior.Elements()[0].(types.Object).Attributes()
	replaced := len(resp.RequiresReplace) > 0 || !spec["volume_mode"].Equal(priorSpec["volume_mode"])

	affinity := specPath.AtName("node_affinity")
	before := persistentVolumeSpecPart(prior, "node_affinity").NodeAffinity
	after := persistentVolumeSpecPart(planned, "node_affinity").NodeAffinity
	switch {
	case !fullyKnown(ctx, spec["node_affinity"]):
		warnUnknownImmutable(&resp.Diagnostics, affinity, volumeObject)
	case after == nil && before != nil:
		if !replaced {
			resp.Diagnostics.AddAttributeWarning(affinity, "Node affinity is no longer managed",
				"Kubernetes does not allow removing the node affinity of a persistent volume. The volume keeps its node affinity, and Terraform stops tracking it.")
		}
	case after == nil:
	case before == nil:
		// The state holds none, but the volume may have one that the
		// configuration did not manage. Kubernetes sets a first one in place.
		var id types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
		live, diags := r.liveNodeAffinity(ctx, id.ValueString())
		resp.Diagnostics.Append(diags...)
		if live != nil && !nodeAffinityEqual(live, after) {
			resp.RequiresReplace = append(resp.RequiresReplace, affinity)
		}
	case !nodeAffinityEqual(before, after):
		resp.RequiresReplace = append(resp.RequiresReplace, affinity)
		replaced = true
	}

	// Kubernetes takes a new claim reference without the bound claim's UID.
	was := persistentVolumeSpecPart(prior, "claim_ref").ClaimRef
	now := persistentVolumeSpecPart(planned, "claim_ref").ClaimRef
	if !replaced && was != nil && now != nil && fullyKnown(ctx, spec["claim_ref"]) && !sameClaim(was, now) {
		resp.Diagnostics.AddAttributeWarning(specPath.AtName("claim_ref"), "Changing the claim reference releases the current claim",
			fmt.Sprintf("The volume is reserved for or bound to claim %s/%s. If that claim is bound to the volume, it loses the volume and Kubernetes marks the claim Lost.", was.Namespace, was.Name))
	}
}

// nodeAffinityEqual compares node affinities with the values of each
// requirement as a set, as the schema declares them.
func nodeAffinityEqual(a, b *corev1.VolumeNodeAffinity) bool {
	return apiequality.Semantic.DeepEqual(sortedNodeAffinityValues(a), sortedNodeAffinityValues(b))
}

func sortedNodeAffinityValues(affinity *corev1.VolumeNodeAffinity) *corev1.VolumeNodeAffinity {
	if affinity == nil || affinity.Required == nil {
		return affinity
	}
	sorted := affinity.DeepCopy()
	for i := range sorted.Required.NodeSelectorTerms {
		term := &sorted.Required.NodeSelectorTerms[i]
		for _, requirements := range [][]corev1.NodeSelectorRequirement{term.MatchExpressions, term.MatchFields} {
			for j := range requirements {
				slices.Sort(requirements[j].Values)
				requirements[j].Values = slices.Compact(requirements[j].Values)
			}
		}
	}
	return sorted
}

// liveNodeAffinity reads the node affinity of the volume in Kubernetes; a
// volume that no longer exists has none.
func (r *PersistentVolumeV1) liveNodeAffinity(ctx context.Context, name string) (*corev1.VolumeNodeAffinity, diag.Diagnostics) {
	conn, _, diags := mainClientset(r.SDKv2Meta)
	if diags.HasError() {
		return nil, diags
	}
	ctx, cancel := context.WithTimeout(ctx, persistentVolumePlanReadTimeout)
	defer cancel()
	volume, err := conn.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, diags
	}
	if err != nil {
		diags.AddError("Error reading persistent volume", "Adding node_affinity to a persistent volume reads the volume to decide whether it must be replaced: "+err.Error())
		return nil, diags
	}
	if volume.Spec.NodeAffinity == nil || volume.Spec.NodeAffinity.Required == nil {
		return nil, diags
	}
	return volume.Spec.NodeAffinity, diags
}

// persistentVolumeSpecPart expands one argument of a spec on its own, so that
// values still unknown elsewhere in a planned spec do not matter.
func persistentVolumeSpecPart(spec types.List, name string) *corev1.PersistentVolumeSpec {
	raw := persistentVolumeSpecAdapter().ToSDKv2(spec)
	if len(raw) != 1 {
		return &corev1.PersistentVolumeSpec{}
	}
	object, _ := raw[0].(map[string]interface{})
	expanded, err := kubernetes.ExpandPersistentVolumeSpec([]interface{}{map[string]interface{}{name: object[name]}})
	if err != nil {
		return &corev1.PersistentVolumeSpec{}
	}
	return expanded
}
