// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package storagev1

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	corev1 "k8s.io/api/core/v1"
	storagev1api "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// defaultDeleteTimeout is what SDKv2 used: the resource declared no Timeouts, so
// d.Timeout(schema.TimeoutDelete) fell back to the SDK default of 20 minutes.
const defaultDeleteTimeout = 20 * time.Minute

func (r *StorageClassV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan StorageClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	objMeta, diags := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	reclaimPolicy := corev1.PersistentVolumeReclaimPolicy(plan.ReclaimPolicy.ValueString())
	volumeBindingMode := storagev1api.VolumeBindingMode(plan.VolumeBindingMode.ValueString())
	allowVolumeExpansion := plan.AllowVolumeExpansion.ValueBool()

	var parameters map[string]string
	if !plan.Parameters.IsNull() && !plan.Parameters.IsUnknown() {
		resp.Diagnostics.Append(plan.Parameters.ElementsAs(ctx, &parameters, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	obj := &storagev1api.StorageClass{
		ObjectMeta:           objMeta,
		Provisioner:          plan.StorageProvisioner.ValueString(),
		ReclaimPolicy:        &reclaimPolicy,
		VolumeBindingMode:    &volumeBindingMode,
		AllowVolumeExpansion: &allowVolumeExpansion,
		Parameters:           parameters,
		MountOptions:         expandMountOptions(ctx, plan.MountOptions),
		AllowedTopologies:    expandAllowedTopologies(ctx, plan.AllowedTopologies),
	}

	out, err := conn.StorageV1().StorageClasses().Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error creating StorageClass",
			fmt.Sprintf("Failed to create StorageClass %q: %s", objMeta.Name, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(out.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, storageClassIdentity(out.Name))...)
}

func (r *StorageClassV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state StorageClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.ID.ValueString()
	out, err := conn.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The framework requires an identity even when Read removes the resource.
			// Terraform before 1.12 sends none (null), and state upgraded from SDKv2
			// carries the all-null identity common.UpgradeIdentity returns; the
			// framework rejects both, so set it from the name in state.
			if resp.Identity != nil && (resp.Identity.Raw.IsNull() || resp.Identity.Raw.IsFullyNull()) {
				resp.Diagnostics.Append(resp.Identity.Set(ctx, storageClassIdentity(name))...)
				if resp.Diagnostics.HasError() {
					return
				}
			}
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"error reading StorageClass",
			fmt.Sprintf("Failed to read StorageClass %q: %s", name, err.Error()),
		)
		return
	}

	// Read uses the API response as the source of truth and filters internal/ignored keys.
	metaFilters := meta.(kubernetes.MetadataFilters)
	flatMeta, diags := common.FlattenMetadata(ctx, out.ObjectMeta, state.Metadata, metaFilters.GetIgnoreAnnotations(), metaFilters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Metadata = flatMeta
	setComputedFields(ctx, &state, out)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, storageClassIdentity(out.Name))...)
}

func (r *StorageClassV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state StorageClassModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	// id is Computed-only with UseStateForUnknown, so state is the authoritative source.
	name := state.ID.ValueString()

	classes := conn.StorageV1().StorageClasses()
	live, err := classes.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error reading StorageClass",
			fmt.Sprintf("Failed to read StorageClass %q: %s", name, err.Error()),
		)
		return
	}

	// Everything else on a StorageClass is immutable or forces replacement. Metadata is
	// patched against the live object so labels and annotations that something else added
	// are kept. allowVolumeExpansion and allowedTopologies are omitempty in the API, so
	// "add" is used: it sets a member whether or not it exists. Each op is sent only when
	// its field changed, as SDKv2 did with d.HasChange.
	ops := common.MetadataPatchOpsAgainstLive("/metadata/", state.Metadata[0], plan.Metadata[0], live.ObjectMeta)
	if !plan.AllowVolumeExpansion.Equal(state.AllowVolumeExpansion) {
		ops = append(ops, &kubernetes.AddOperation{
			Path:  "/allowVolumeExpansion",
			Value: plan.AllowVolumeExpansion.ValueBool(),
		})
	}
	ops = append(ops, patchAllowedTopologies(ctx, state.AllowedTopologies, plan.AllowedTopologies)...)

	out := live
	if len(ops) > 0 {
		// With no ops the plan differs from state only in Terraform-side values (for
		// example "" -> null for generate_name after an upgrade), so no PATCH is sent.
		patchBytes, err := ops.MarshalJSON()
		if err != nil {
			resp.Diagnostics.AddError("failed to marshal patch", err.Error())
			return
		}
		out, err = classes.Patch(ctx, name, k8stypes.JSONPatchType, patchBytes, metav1.PatchOptions{})
		if err != nil {
			resp.Diagnostics.AddError(
				"error updating StorageClass",
				fmt.Sprintf("Failed to patch StorageClass %q: %s", name, err.Error()),
			)
			return
		}
	}

	plan.ID = types.StringValue(out.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, storageClassIdentity(out.Name))...)
}

func (r *StorageClassV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state StorageClassModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	name := state.ID.ValueString()
	err = conn.StorageV1().StorageClasses().Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return
		}
		resp.Diagnostics.AddError(
			"error deleting StorageClass",
			fmt.Sprintf("Failed to delete StorageClass %q: %s", name, err.Error()),
		)
		return
	}

	// Wait for the object to disappear. Without this loop, Terraform removes
	// state immediately after the API call returns, while Kubernetes may still
	// hold the object (e.g. when a finalizer is attached). A same-name
	// recreate in the same apply would then receive 409 AlreadyExists.
	// Mirrors the SDKv2 resourceKubernetesStorageClassV1Delete retry loop.
	waitErr := retry.RetryContext(ctx, defaultDeleteTimeout, func() *retry.RetryError {
		_, getErr := conn.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return nil
		}
		if getErr != nil {
			return retry.NonRetryableError(getErr)
		}
		return retry.RetryableError(fmt.Errorf("StorageClass %q still exists", name))
	})
	if waitErr != nil {
		resp.Diagnostics.AddError(
			"error waiting for StorageClass deletion",
			fmt.Sprintf("StorageClass %q was not removed within the timeout: %s", name, waitErr.Error()),
		)
	}
}

func (r *StorageClassV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := req.ID
	if name == "" {
		var identityData common.ResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identityData.Kind.ValueString() != storageClassKind || identityData.APIVersion.ValueString() != storageClassAPIVersion {
			resp.Diagnostics.AddError("invalid identity import",
				fmt.Sprintf("Expected kind %q and api_version %q, got kind %q and api_version %q.",
					storageClassKind, storageClassAPIVersion, identityData.Kind.ValueString(), identityData.APIVersion.ValueString()))
			return
		}
		name = identityData.Name.ValueString()
		if name == "" {
			resp.Diagnostics.AddError("invalid identity import", "Identity attribute \"name\" must not be empty.")
			return
		}
	}

	// Read fetches the object and populates state and identity.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), name)...)
}

// setComputedFields populates all Computed fields from the Kubernetes API
// response into the model. Called after Create, Read, Update and ImportState.
//
// For optional-only fields (mount_options, allowed_topologies, parameters) we
// must preserve null when the config omitted the field. The Framework requires
// that the post-apply state matches the planned value for optional attributes:
// if the plan had null, the state must also be null — not an empty collection.
// We achieve this by only overwriting those fields when the server actually
// returned non-empty data OR when the model already holds a non-null value
// (meaning the user configured it and we should reflect the server's copy).
func setComputedFields(ctx context.Context, m *StorageClassModel, out *storagev1api.StorageClass) {
	m.StorageProvisioner = types.StringValue(out.Provisioner)

	if out.ReclaimPolicy != nil {
		m.ReclaimPolicy = types.StringValue(string(*out.ReclaimPolicy))
	}
	if out.VolumeBindingMode != nil {
		m.VolumeBindingMode = types.StringValue(string(*out.VolumeBindingMode))
	}
	if out.AllowVolumeExpansion != nil {
		m.AllowVolumeExpansion = types.BoolValue(*out.AllowVolumeExpansion)
	}

	// parameters: reflect server data when present; otherwise ensure a typed null.
	// A zero-value types.Map{} has no element type and causes a decode error when
	// stored to state — e.g. on ImportState where Parameters starts uninitialized.
	if len(out.Parameters) > 0 {
		p, _ := types.MapValueFrom(ctx, types.StringType, out.Parameters)
		m.Parameters = p
	} else {
		// Preserve a non-null empty map if the plan had one (user explicitly configured
		// an empty parameters block), but always ensure a typed value, never zero-value.
		if m.Parameters.IsNull() || m.Parameters.ElementType(ctx) == nil {
			m.Parameters = types.MapNull(types.StringType)
		}
	}

	// mount_options: only write if server returned data or user had it configured.
	// If the user omitted mount_options (null in plan) and the server returns
	// an empty list, leave the model value as-is (null) to avoid the
	// "was null, but now empty set" inconsistency error.
	if len(out.MountOptions) > 0 {
		m.MountOptions = flattenMountOptions(ctx, out.MountOptions)
	} else if !m.MountOptions.IsNull() {
		// User had mount_options set; server echoed empty — reflect as empty set.
		m.MountOptions = flattenMountOptions(ctx, out.MountOptions)
	}
	// else: user omitted mount_options (null) and server returned empty — leave null.

	// allowed_topologies: same null-preservation logic.
	if len(out.AllowedTopologies) > 0 {
		m.AllowedTopologies = flattenAllowedTopologies(ctx, out.AllowedTopologies)
	} else if len(m.AllowedTopologies) > 0 {
		// User had topologies set; server echoed empty — clear.
		m.AllowedTopologies = nil
	}
	// else: user omitted allowed_topologies — leave nil.
}
