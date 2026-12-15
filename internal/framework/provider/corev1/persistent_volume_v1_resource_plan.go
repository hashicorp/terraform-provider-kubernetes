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
	// The name and the volume mode replace the volume through their own plan modifiers.
	if len(resp.RequiresReplace) > 0 || attributeChanges(ctx, req, path.Root("metadata").AtListIndex(0).AtName("name")) ||
		attributeChanges(ctx, req, path.Root("spec").AtListIndex(0).AtName("volume_mode")) {
		r.planReplacementPreflight(ctx, req, resp)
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

	// The state may predate what Kubernetes holds, so an argument that is set
	// where the state has none is compared with the volume itself, read once.
	var current *corev1.PersistentVolumeSpec
	read := false
	live := func() *corev1.PersistentVolumeSpec {
		if !read {
			var id types.String
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
			var diags diag.Diagnostics
			current, diags = r.liveSpec(ctx, id.ValueString())
			resp.Diagnostics.Append(diags...)
			read = true
		}
		return current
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
		if current := live(); current != nil && current.NodeAffinity != nil && current.NodeAffinity.Required != nil &&
			!nodeAffinityEqual(current.NodeAffinity, after) {
			resp.RequiresReplace = append(resp.RequiresReplace, affinity)
			replaced = true
		}
	case !nodeAffinityEqual(before, after):
		resp.RequiresReplace = append(resp.RequiresReplace, affinity)
		replaced = true
	}

	// Kubernetes takes a new claim reference without the bound claim's UID.
	was := persistentVolumeSpecPart(prior, "claim_ref").ClaimRef
	now := persistentVolumeSpecPart(planned, "claim_ref").ClaimRef
	if was == nil && now != nil && !replaced && fullyKnown(ctx, spec["claim_ref"]) {
		if current := live(); current != nil {
			was = current.ClaimRef
		}
	}
	if !replaced && was != nil && now != nil && fullyKnown(ctx, spec["claim_ref"]) && !sameClaim(was, now) {
		resp.Diagnostics.AddAttributeWarning(specPath.AtName("claim_ref"), "Changing the claim reference releases the current claim",
			fmt.Sprintf("The volume is reserved for or bound to claim %s/%s. If that claim is bound to the volume, it loses the volume and Kubernetes marks the claim Lost.", was.Namespace, was.Name))
	}
}

// replacementRejection reads the outcome of a dry run that creates the object
// a plan would put in place of the current one. Terraform deletes the current
// object first, so a create that Kubernetes refuses would only destroy it.
// A validation failure counts: it is certain to repeat at apply. So does a
// name that is taken when the new object is renamed: see takesAnotherName.
// Anything else says nothing about the create (credentials that may only
// read, a namespace or quota that the same apply changes, an admission
// webhook without dry-run support, an unreachable cluster) and never refuses
// a plan.
func replacementRejection(err error, renamed bool) string {
	if apierrors.IsInvalid(err) || renamed && apierrors.IsAlreadyExists(err) {
		return err.Error()
	}
	return ""
}

// takesAnotherName reports whether a replacement gets a name the current
// object does not hold. Deleting the current object does not free that name,
// so it must be free already: the plan reads it, also when the rest of the
// new object cannot be checked, and the dry run reports it when that read is
// refused. newID is empty when the name is not known yet or Kubernetes
// generates it.
func takesAnotherName(currentID, newID string) bool {
	return currentID != "" && newID != "" && newID != currentID
}

// refuseReplacement fails a plan whose replacement Kubernetes does not accept.
func refuseReplacement(diags *diag.Diagnostics, object, reason string) {
	diags.AddError("Kubernetes rejects the replacement of the "+object,
		"This plan replaces the "+object+", and Terraform deletes the current one first. Kubernetes does not accept the new one, so the plan is refused and the current "+object+" is kept: "+reason)
}

// warnUncheckedReplacement reports a replacement whose new object holds
// values that are not known yet, so that the dry run cannot check it.
func warnUncheckedReplacement(diags *diag.Diagnostics, object string) {
	diags.AddWarning("The replacement of the "+object+" could not be checked",
		"This plan replaces the "+object+", and part of the new one is not known until apply, so Kubernetes could not check it first. If Kubernetes rejects the new one, the current "+object+" is deleted and not re-created.")
}

// planReplacementPreflight refuses a plan that replaces the volume with one
// Kubernetes does not accept, or with one whose name another volume holds.
func (r *PersistentVolumeV1) planReplacementPreflight(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var plan, state PersistentVolumeV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		return
	}
	name := plan.Metadata[0].Name
	unknown := !fullyKnown(ctx, plan.Spec) || !fullyKnown(ctx, plan.Metadata[0].Labels) || !fullyKnown(ctx, plan.Metadata[0].Annotations) || name.IsUnknown()
	renamed := !name.IsUnknown() && takesAnotherName(state.ID.ValueString(), name.ValueString())
	if unknown && !renamed {
		warnUncheckedReplacement(&resp.Diagnostics, volumeObject)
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
		if _, err := conn.CoreV1().PersistentVolumes().Get(ctx, name.ValueString(), metav1.GetOptions{}); err == nil {
			refuseReplacement(&resp.Diagnostics, volumeObject, fmt.Sprintf("a persistent volume named %q already exists.", name.ValueString()))
			return
		}
	}
	if unknown {
		warnUncheckedReplacement(&resp.Diagnostics, volumeObject)
		return
	}
	metadata, diags := common.ExpandBaseMetadata(ctx, plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	spec, err := kubernetes.ExpandPersistentVolumeSpec(persistentVolumeSpecAdapter().ToSDKv2(plan.Spec))
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("spec"), "Invalid persistent volume", err.Error())
		return
	}
	volumes := conn.CoreV1().PersistentVolumes()
	preview, err := volumes.Create(ctx, &corev1.PersistentVolume{ObjectMeta: metadata, Spec: *spec},
		metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	err = sameNamePreview(err, renamed, func(generateName string) error {
		unnamed := *metadata.DeepCopy()
		unnamed.Name, unnamed.GenerateName = "", generateName
		var retryErr error
		preview, retryErr = volumes.Create(ctx, &corev1.PersistentVolume{ObjectMeta: unnamed, Spec: *spec},
			metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		return retryErr
	})
	if reason := replacementRejection(err, renamed); reason != "" {
		refuseReplacement(&resp.Diagnostics, volumeObject, reason)
		return
	}
	if err == nil {
		if dropped := attributesClassDropped(spec.VolumeAttributesClassName, preview.Spec.VolumeAttributesClassName, volumeObject); dropped != nil {
			refuseReplacement(&resp.Diagnostics, volumeObject, dropped.Error())
			return
		}
	}
	// The plan is the user's to approve; say what it costs for storage.
	if claim := persistentVolumeSpecPart(state.Spec, "claim_ref").ClaimRef; claim != nil {
		resp.Diagnostics.AddWarning("Replacing a persistent volume that a claim refers to",
			fmt.Sprintf("This plan deletes the persistent volume and creates a new one. Claim %s/%s, if it is bound to the volume, loses it. Use lifecycle { prevent_destroy = true } on a volume that must never be replaced.", claim.Namespace, claim.Name))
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

// liveSpec reads the spec of the volume in Kubernetes, nil when the volume no
// longer exists.
func (r *PersistentVolumeV1) liveSpec(ctx context.Context, name string) (*corev1.PersistentVolumeSpec, diag.Diagnostics) {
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
		diags.AddError("Error reading persistent volume", "Adding node_affinity or claim_ref to a persistent volume reads the volume to compare it with what Kubernetes holds: "+err.Error())
		return nil, diags
	}
	return &volume.Spec, diags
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

// attributeChanges reports whether the plan holds a known string at the path
// that differs from the state's.
func attributeChanges(ctx context.Context, req resource.ModifyPlanRequest, at path.Path) bool {
	var planned, prior types.String
	if req.Plan.GetAttribute(ctx, at, &planned).HasError() || req.State.GetAttribute(ctx, at, &prior).HasError() {
		return false
	}
	return !planned.IsUnknown() && planned.ValueString() != prior.ValueString()
}
