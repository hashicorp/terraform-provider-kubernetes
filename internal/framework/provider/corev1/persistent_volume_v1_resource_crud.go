// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	k8sclient "k8s.io/client-go/kubernetes"
)

func (r *PersistentVolumeV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan PersistentVolumeV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid persistent volume plan", "Exactly one metadata block is required.")
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, persistentVolumeCreateTimeout)
	resp.Diagnostics.Append(diags...)
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandBaseMetadata(ctx, plan.Metadata[0])
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	spec, err := kubernetes.ExpandPersistentVolumeSpec(persistentVolumeSpecAdapter().ToSDKv2(plan.Spec))
	if err != nil {
		resp.Diagnostics.AddError("Invalid persistent volume", err.Error())
		return
	}
	volumes := conn.CoreV1().PersistentVolumes()
	volume, err := volumes.Create(ctx, &corev1.PersistentVolume{ObjectMeta: metadata, Spec: *spec}, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating persistent volume", err.Error())
		return
	}
	if err := attributesClassDropped(spec.VolumeAttributesClassName, volume.Spec.VolumeAttributesClassName, "persistent volume"); err != nil {
		resp.Diagnostics.AddError("Error creating persistent volume", err.Error())
	}
	// Record the volume before waiting, so a failed wait leaves it in state.
	resp.Diagnostics.Append(persistentVolumeWriteResult(ctx, &resp.State, req.Plan, plan, volume)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeIdentity(volume.Name))...)
	if resp.Diagnostics.HasError() {
		return
	}

	waiter := retry.StateChangeConf{
		Target:  []string{string(corev1.VolumeAvailable), string(corev1.VolumeBound)},
		Pending: []string{string(corev1.VolumePending)},
		Timeout: timeout,
		Refresh: func() (interface{}, string, error) {
			current, err := volumes.Get(ctx, volume.Name, metav1.GetOptions{})
			if err != nil {
				return nil, "", err
			}
			return current, string(current.Status.Phase), nil
		},
	}
	available, err := waiter.WaitForStateContext(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for persistent volume to be available", err.Error())
		return
	}
	resp.Diagnostics.Append(persistentVolumeWriteResult(ctx, &resp.State, req.Plan, plan, available.(*corev1.PersistentVolume))...)
}

func (r *PersistentVolumeV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state PersistentVolumeV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	conn, filters, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	volume, err := conn.CoreV1().PersistentVolumes().Get(ctx, state.ID.ValueString(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		resp.Diagnostics.Append(setMissingIdentity(ctx, resp.Identity, persistentVolumeIdentity(state.ID.ValueString()))...)
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading persistent volume", err.Error())
		return
	}
	warnTerminating(&resp.Diagnostics, volumeObject, volume.ObjectMeta)
	var prior common.MetadataBase
	if len(state.Metadata) == 1 {
		prior = state.Metadata[0]
	}
	metadata, diags := common.FlattenBaseMetadata(ctx, volume.ObjectMeta, prior, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	state.Metadata = []common.MetadataBase{metadata}
	// node_affinity is a block, so it follows the configuration: one that only
	// Kubernetes set is not recorded. An import has no spec yet and records it.
	if persistentVolumeOmitsNodeAffinity(state.Spec) {
		volume.Spec.NodeAffinity = nil
	}
	state.Spec, diags = persistentVolumeSpecAdapter().FromSDKv2(kubernetes.FlattenPersistentVolumeSpec(volume.Spec), state.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeIdentity(volume.Name))...)
}

func (r *PersistentVolumeV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state PersistentVolumeV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid persistent volume plan", "Exactly one metadata block is required.")
		return
	}
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	volume, err := updatePersistentVolume(ctx, conn, state, plan)
	if err != nil {
		resp.Diagnostics.AddError("Error updating persistent volume", err.Error())
		return
	}
	resp.Diagnostics.Append(persistentVolumeWriteResult(ctx, &resp.State, req.Plan, plan, volume)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeIdentity(volume.Name))...)
}

func updatePersistentVolume(ctx context.Context, conn *k8sclient.Clientset, state, plan PersistentVolumeV1Model) (*corev1.PersistentVolume, error) {
	adapter := persistentVolumeSpecAdapter()
	prior, err := kubernetes.ExpandPersistentVolumeSpec(adapter.ToSDKv2(state.Spec))
	if err != nil {
		return nil, err
	}
	planned, err := kubernetes.ExpandPersistentVolumeSpec(adapter.ToSDKv2(plan.Spec))
	if err != nil {
		return nil, err
	}
	name := state.ID.ValueString()
	volumes := conn.CoreV1().PersistentVolumes()
	volume, err := volumes.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	ops := common.MetadataPatchOpsAgainstLive("/metadata/",
		common.MetadataModel{MetadataBase: state.Metadata[0]}, common.MetadataModel{MetadataBase: plan.Metadata[0]}, volume.ObjectMeta)
	ops = append(ops, persistentVolumeSpecPatch(prior, planned, &volume.Spec)...)
	if len(ops) == 0 {
		return volume, nil
	}
	data, err := ops.MarshalJSON()
	if err != nil {
		return nil, err
	}
	volume, err = volumes.Patch(ctx, name, k8stypes.JSONPatchType, data, metav1.PatchOptions{})
	if err != nil {
		return nil, err
	}
	return volume, attributesClassDropped(planned.VolumeAttributesClassName, volume.Spec.VolumeAttributesClassName, "persistent volume")
}

// persistentVolumeSpecPatch changes the fields the plan changes. The volume
// source and mode are immutable and replace the volume instead. An "add" also
// replaces a field that is already set.
func persistentVolumeSpecPatch(prior, planned, live *corev1.PersistentVolumeSpec) kubernetes.PatchOperations {
	var ops kubernetes.PatchOperations
	set := func(changed bool, field string, value interface{}) {
		if changed {
			ops = append(ops, &kubernetes.AddOperation{Path: "/spec/" + field, Value: value})
		}
	}
	different := func(a, b interface{}) bool { return !apiequality.Semantic.DeepEqual(a, b) }
	set(different(prior.Capacity, planned.Capacity), "capacity", planned.Capacity)
	set(different(prior.AccessModes, planned.AccessModes), "accessModes", planned.AccessModes)
	set(prior.PersistentVolumeReclaimPolicy != planned.PersistentVolumeReclaimPolicy, "persistentVolumeReclaimPolicy", planned.PersistentVolumeReclaimPolicy)
	set(prior.StorageClassName != planned.StorageClassName, "storageClassName", planned.StorageClassName)
	set(different(prior.MountOptions, planned.MountOptions), "mountOptions", planned.MountOptions)
	set(planned.VolumeAttributesClassName != nil && different(prior.VolumeAttributesClassName, planned.VolumeAttributesClassName), "volumeAttributesClassName", planned.VolumeAttributesClassName)
	// Kubernetes cannot remove node affinity, and an omitted claim reference
	// keeps the one in place: both are only ever set. A node affinity the
	// volume already has is not sent again, since Kubernetes rejects any
	// change to it, even to the order of its values.
	set(planned.NodeAffinity != nil && !nodeAffinityEqual(prior.NodeAffinity, planned.NodeAffinity) &&
		!nodeAffinityEqual(live.NodeAffinity, planned.NodeAffinity), "nodeAffinity", planned.NodeAffinity)
	// A claim reference is sent without the claim's UID, and Kubernetes then
	// treats a bound claim as lost. A reference the volume already has, set by
	// the claim that bound it, is therefore not sent again.
	set(planned.ClaimRef != nil && different(prior.ClaimRef, planned.ClaimRef) &&
		!sameClaim(live.ClaimRef, planned.ClaimRef), "claimRef", planned.ClaimRef)
	return ops
}

func sameClaim(a, b *corev1.ObjectReference) bool {
	return a != nil && b != nil && a.Namespace == b.Namespace && a.Name == b.Name
}

func (r *PersistentVolumeV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state PersistentVolumeV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, persistentVolumeDeleteTimeout)
	defer cancel()
	name := state.ID.ValueString()
	volumes := conn.CoreV1().PersistentVolumes()
	err := volumes.Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting persistent volume", err.Error())
		return
	}
	err = retry.RetryContext(ctx, persistentVolumeDeleteTimeout, func() *retry.RetryError {
		volume, err := volumes.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return retry.NonRetryableError(err)
		}
		return retry.RetryableError(fmt.Errorf("Persistent volume %s still exists (%s)", name, volume.Status.Phase))
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for persistent volume deletion", err.Error())
	}
}

// warnTerminating reports an object Kubernetes has marked for deletion but
// still holds, as after an interrupted destroy: a plan shows no change for it.
func warnTerminating(diags *diag.Diagnostics, object string, metadata metav1.ObjectMeta) {
	if metadata.DeletionTimestamp == nil {
		return
	}
	diags.AddWarning("The "+object+" is being deleted",
		fmt.Sprintf("Kubernetes marked %s for deletion at %s and removes it once its finalizers %v are cleared, for example when nothing uses it any more.",
			metadata.Name, metadata.DeletionTimestamp.UTC().Format(time.RFC3339), metadata.Finalizers))
}

func persistentVolumeOmitsNodeAffinity(spec types.List) bool {
	if len(spec.Elements()) != 1 {
		return false
	}
	object, ok := spec.Elements()[0].(types.Object)
	if !ok {
		return false
	}
	affinity, ok := object.Attributes()["node_affinity"].(types.List)
	return ok && !affinity.IsUnknown() && len(affinity.Elements()) == 0
}

// persistentVolumeWriteResult records the plan after a write, with the values
// Kubernetes chose for those the plan left unknown.
func persistentVolumeWriteResult(ctx context.Context, state *tfsdk.State, plan tfsdk.Plan, model PersistentVolumeV1Model, volume *corev1.PersistentVolume) diag.Diagnostics {
	return common.SetWriteResult(ctx, state, plan, func(actual *tfsdk.State) diag.Diagnostics {
		model.ID = types.StringValue(volume.Name)
		if len(model.Metadata) == 0 {
			model.Metadata = []common.MetadataBase{{}}
		}
		model.Metadata[0].Name = types.StringValue(volume.Name)
		model.Metadata[0].UID = types.StringValue(string(volume.UID))
		model.Metadata[0].ResourceVersion = types.StringValue(volume.ResourceVersion)
		model.Metadata[0].Generation = types.Int64Value(volume.Generation)
		spec, diags := persistentVolumeSpecAdapter().FromSDKv2(kubernetes.FlattenPersistentVolumeSpec(volume.Spec), model.Spec)
		model.Spec = spec
		return append(diags, actual.Set(ctx, &model)...)
	})
}
