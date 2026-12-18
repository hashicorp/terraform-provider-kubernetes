// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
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
	"k8s.io/utils/ptr"
)

const (
	persistentVolumeCreateTimeout = 5 * time.Minute
	persistentVolumeDeleteTimeout = 20 * time.Minute
)

func (r *PersistentVolumeClaimV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan PersistentVolumeClaimV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, persistentVolumeCreateTimeout)
	resp.Diagnostics.Append(diags...)
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	spec, diags := expandNewClaimSpec(ctx, req.Config, plan.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	claims := conn.CoreV1().PersistentVolumeClaims(metadata.Namespace)
	claim, err := claims.Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metadata, Spec: *spec}, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating persistent volume claim", err.Error())
		return
	}
	if err := claimSpecDropped(spec, &claim.Spec); err != nil {
		resp.Diagnostics.AddError("Error creating persistent volume claim", err.Error())
	}
	// Record the claim before waiting, so a failed wait leaves it in state.
	resp.Diagnostics.Append(persistentVolumeClaimWriteResult(ctx, &resp.State, req.Plan, plan, claim)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeClaimIdentity(claim.Namespace, claim.Name))...)
	if resp.Diagnostics.HasError() || !plan.WaitUntilBound.ValueBool() {
		return
	}

	waiter := retry.StateChangeConf{
		Target:  []string{string(corev1.ClaimBound)},
		Pending: []string{string(corev1.ClaimPending)},
		Timeout: timeout,
		Refresh: func() (interface{}, string, error) {
			current, err := claims.Get(ctx, claim.Name, metav1.GetOptions{})
			if err != nil {
				return nil, "", err
			}
			return current, string(current.Status.Phase), nil
		},
	}
	bound, err := waiter.WaitForStateContext(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for persistent volume claim to be bound",
			err.Error()+persistentVolumeClaimWarnings(ctx, conn, claim))
		return
	}
	resp.Diagnostics.Append(persistentVolumeClaimWriteResult(ctx, &resp.State, req.Plan, plan, bound.(*corev1.PersistentVolumeClaim))...)
}

// expandNewClaimSpec expands the spec of a claim being created. A configured
// storage_class_name = "" is sent, so that the claim gets no class, as with
// kubectl; on an existing claim "" keeps the stored class, as in 3.x.
func expandNewClaimSpec(ctx context.Context, config tfsdk.Config, value types.List) (*corev1.PersistentVolumeClaimSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	spec, err := kubernetes.ExpandPersistentVolumeClaimSpec(persistentVolumeClaimSpecAdapter().ToSDKv2(value))
	if err != nil {
		diags.AddAttributeError(path.Root("spec"), "Invalid persistent volume claim", err.Error())
		return nil, diags
	}
	var storageClass types.String
	diags.Append(config.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName("storage_class_name"), &storageClass)...)
	if !storageClass.IsNull() && !storageClass.IsUnknown() && storageClass.ValueString() == "" {
		spec.StorageClassName = ptr.To("")
	}
	return spec, diags
}

// persistentVolumeClaimWarnings returns the latest warning events of the
// claim or, without any, of its volume.
func persistentVolumeClaimWarnings(ctx context.Context, conn *k8sclient.Clientset, claim *corev1.PersistentVolumeClaim) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	warnings, err := kubernetes.GetLastWarningsForObject(ctx, conn, claim.ObjectMeta, "PersistentVolumeClaim", 3)
	if err == nil && len(warnings) == 0 {
		warnings, err = kubernetes.GetLastWarningsForObject(ctx, conn, metav1.ObjectMeta{Name: claim.Spec.VolumeName}, "PersistentVolume", 3)
	}
	if err != nil {
		return fmt.Sprintf("\nCould not retrieve warning events: %s", err)
	}
	return kubernetes.StringifyEvents(warnings)
}

func (r *PersistentVolumeClaimV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state PersistentVolumeClaimV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid persistent volume claim ID", err.Error())
		return
	}
	conn, filters, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	claim, err := conn.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		resp.Diagnostics.Append(setMissingIdentity(ctx, resp.Identity, persistentVolumeClaimIdentity(namespace, name))...)
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading persistent volume claim", err.Error())
		return
	}
	warnTerminating(&resp.Diagnostics, claimObject, claim.ObjectMeta)
	state.Metadata, diags = common.FlattenNamespacedMetadata(ctx, claim.ObjectMeta, state.Metadata,
		filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	state.Spec, diags = persistentVolumeClaimSpecAdapter().FromSDKv2(kubernetes.FlattenPersistentVolumeClaimSpec(claim.Spec), state.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeClaimIdentity(claim.Namespace, claim.Name))...)
}

func (r *PersistentVolumeClaimV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state PersistentVolumeClaimV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		resp.Diagnostics.AddError("Invalid persistent volume claim plan", "Exactly one metadata block is required.")
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid persistent volume claim ID", err.Error())
		return
	}
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	claim, err := updatePersistentVolumeClaim(ctx, conn, namespace, name, state, plan)
	if err != nil {
		resp.Diagnostics.AddError("Error updating persistent volume claim", err.Error())
		return
	}
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, persistentVolumeClaimIdentity(namespace, name))...)
	resp.Diagnostics.Append(persistentVolumeClaimWriteResult(ctx, &resp.State, req.Plan, plan, claim)...)
}

// updatePersistentVolumeClaim patches the metadata, the requests and the
// volume attributes class, the only parts of the spec Kubernetes lets change.
func updatePersistentVolumeClaim(ctx context.Context, conn *k8sclient.Clientset, namespace, name string, state, plan PersistentVolumeClaimV1Model) (*corev1.PersistentVolumeClaim, error) {
	adapter := persistentVolumeClaimSpecAdapter()
	prior, err := kubernetes.ExpandPersistentVolumeClaimSpec(adapter.ToSDKv2(state.Spec))
	if err != nil {
		return nil, err
	}
	planned, err := kubernetes.ExpandPersistentVolumeClaimSpec(adapter.ToSDKv2(plan.Spec))
	if err != nil {
		return nil, err
	}
	claims := conn.CoreV1().PersistentVolumeClaims(namespace)
	claim, err := claims.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	ops := common.MetadataPatchOpsAgainstLive("/metadata/", state.Metadata[0].MetadataModel, plan.Metadata[0].MetadataModel, claim.ObjectMeta)
	if !apiequality.Semantic.DeepEqual(prior.Resources.Requests, planned.Resources.Requests) {
		ops = append(ops, &kubernetes.ReplaceOperation{Path: "/spec/resources/requests", Value: planned.Resources.Requests})
	}
	if planned.VolumeAttributesClassName != nil && !apiequality.Semantic.DeepEqual(prior.VolumeAttributesClassName, planned.VolumeAttributesClassName) {
		ops = append(ops, &kubernetes.AddOperation{Path: "/spec/volumeAttributesClassName", Value: *planned.VolumeAttributesClassName})
	}
	if len(ops) == 0 {
		return claim, nil
	}
	data, err := ops.MarshalJSON()
	if err != nil {
		return nil, err
	}
	claim, err = claims.Patch(ctx, name, k8stypes.JSONPatchType, data, metav1.PatchOptions{})
	if err != nil {
		return nil, err
	}
	return claim, attributesClassDropped(planned.VolumeAttributesClassName, claim.Spec.VolumeAttributesClassName, claimObject)
}

func (r *PersistentVolumeClaimV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state PersistentVolumeClaimV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	namespace, name, err := kubernetes.IdParts(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid persistent volume claim ID", err.Error())
		return
	}
	conn, _, diags := mainClientset(r.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, persistentVolumeDeleteTimeout)
	defer cancel()
	claims := conn.CoreV1().PersistentVolumeClaims(namespace)
	err = claims.Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting persistent volume claim", err.Error())
		return
	}
	err = retry.RetryContext(ctx, persistentVolumeDeleteTimeout, func() *retry.RetryError {
		claim, err := claims.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return retry.NonRetryableError(err)
		}
		return retry.RetryableError(fmt.Errorf("Persistent volume claim %s still exists with finalizers: %v", name, claim.Finalizers))
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for persistent volume claim deletion", err.Error())
	}
}

// persistentVolumeClaimWriteResult records the plan after a write, with the
// values Kubernetes chose for those the plan left unknown.
func persistentVolumeClaimWriteResult(ctx context.Context, state *tfsdk.State, plan tfsdk.Plan, model PersistentVolumeClaimV1Model, claim *corev1.PersistentVolumeClaim) diag.Diagnostics {
	return common.SetWriteResult(ctx, state, plan, func(actual *tfsdk.State) diag.Diagnostics {
		model.ID = types.StringValue(kubernetes.BuildId(claim.ObjectMeta))
		if len(model.Metadata) == 0 {
			model.Metadata = []common.NamespacedMetadataModel{{}}
		}
		common.PopulateNamespacedMetadataFromResponse(&model.Metadata[0], claim.ObjectMeta)
		spec, diags := persistentVolumeClaimSpecAdapter().FromSDKv2(kubernetes.FlattenPersistentVolumeClaimSpec(claim.Spec), model.Spec)
		model.Spec = spec
		return append(diags, actual.Set(ctx, &model)...)
	})
}
