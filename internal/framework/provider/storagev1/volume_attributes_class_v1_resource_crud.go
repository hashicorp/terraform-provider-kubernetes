// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	k8sclient "k8s.io/client-go/kubernetes"
)

const volumeAttributesClassDeleteTimeout = 5 * time.Minute

// client returns the Kubernetes client and metadata filters of the configured
// provider.
func (r *VolumeAttributesClassV1) client() (k8sclient.Interface, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(r.SDKv2Meta)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
		return nil, nil, diags
	}
	return conn, filters, diags
}

// unserved names the cause when a NotFound comes from a cluster that does not
// serve the API, which only Kubernetes 1.34 and later do.
func unserved(conn k8sclient.Interface, err error) error {
	return common.NotServed(conn.Discovery(), volumeAttributesClassAPIVersion, "volumeattributesclasses",
		"VolumeAttributesClass requires Kubernetes 1.34 or later", err)
}

// afterWrite records the values Kubernetes assigned to the stored class.
func (m *VolumeAttributesClassModel) afterWrite(class *storagev1.VolumeAttributesClass) {
	m.ID = types.StringValue(class.Name)
	common.PopulateMetadataFromResponse(&m.Metadata[0], class.ObjectMeta)
}

func (r *VolumeAttributesClassV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan VolumeAttributesClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	metadata, diags := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	class := &storagev1.VolumeAttributesClass{ObjectMeta: metadata, DriverName: plan.DriverName.ValueString()}
	resp.Diagnostics.Append(plan.Parameters.ElementsAs(ctx, &class.Parameters, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	class, err := conn.StorageV1().VolumeAttributesClasses().Create(ctx, class, metav1.CreateOptions{})
	if err = unserved(conn, err); err != nil {
		resp.Diagnostics.AddError("Error creating VolumeAttributesClass", err.Error())
		return
	}
	plan.afterWrite(class)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, volumeAttributesClassIdentity(class.Name))...)
}

func (r *VolumeAttributesClassV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state VolumeAttributesClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, volumeAttributesClassIdentity(name))...)
	conn, filters, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	class, err := conn.StorageV1().VolumeAttributesClasses().Get(ctx, name, metav1.GetOptions{})
	err = unserved(conn, err)
	if apierrors.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading VolumeAttributesClass", err.Error())
		return
	}
	state.ID = types.StringValue(class.Name)
	state.Metadata, diags = common.FlattenMetadata(ctx, class.ObjectMeta, state.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	state.DriverName = types.StringValue(class.DriverName)
	state.Parameters, diags = types.MapValueFrom(ctx, types.StringType, class.Parameters)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes labels and annotations, the only fields of a class that
// Kubernetes lets change.
func (r *VolumeAttributesClassV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state VolumeAttributesClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.ID.ValueString()
	classes := conn.StorageV1().VolumeAttributesClasses()
	class, err := classes.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error updating VolumeAttributesClass", err.Error())
		return
	}
	if ops := common.MetadataPatchOpsAgainstLive("/metadata/", state.Metadata[0], plan.Metadata[0], class.ObjectMeta); len(ops) > 0 {
		patch, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("Error updating VolumeAttributesClass", err.Error())
			return
		}
		class, err = classes.Patch(ctx, name, k8stypes.JSONPatchType, patch, metav1.PatchOptions{})
		if err != nil {
			resp.Diagnostics.AddError("Error updating VolumeAttributesClass", err.Error())
			return
		}
	}
	plan.afterWrite(class)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, volumeAttributesClassIdentity(class.Name))...)
}

// Delete waits until the class is gone, so that a replacement can reuse its
// name. Kubernetes keeps a deleted class, through the vac-protection
// finalizer, for as long as a PersistentVolume or claim refers to it.
func (r *VolumeAttributesClassV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state VolumeAttributesClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, volumeAttributesClassDeleteTimeout)
	resp.Diagnostics.Append(diags...)
	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	name := state.ID.ValueString()
	classes := conn.StorageV1().VolumeAttributesClasses()
	err := unserved(conn, classes.Delete(ctx, name, metav1.DeleteOptions{}))
	if apierrors.IsNotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting VolumeAttributesClass", err.Error())
		return
	}
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		_, err := classes.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for VolumeAttributesClass deletion",
			fmt.Sprintf("VolumeAttributesClass %q still exists: %s. Kubernetes removes a deleted class once no PersistentVolume or PersistentVolumeClaim refers to it.", name, err))
	}
}
