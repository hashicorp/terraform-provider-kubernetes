// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	v1 "k8s.io/api/core/v1"
)

// Schema implements [resource.Resource].
func (r *SecretV1) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The resource provides mechanisms to inject containers with sensitive information, such as passwords, while keeping containers agnostic of Kubernetes. Secrets can be used to store sensitive information either as individual properties or coarse-grained entries like entire files or JSON blobs. The resource will by default create a secret which is available to any pod in the specified (or default) namespace.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique ID for this terraform resource",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"data": schema.MapAttribute{
				MarkdownDescription: "A map of the secret data.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				Sensitive:           true,
				PlanModifiers: []planmodifier.Map{
					secretDataPlanModifier{},
				},
			},
			"data_wo_revision": schema.Int64Attribute{
				MarkdownDescription: `The current revision of the write-only "data_wo" attribute. Incrementing this integer value will cause Terraform to update the write-only value.`,
				Optional:            true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
					int64validator.AlsoRequires(path.MatchRoot("data_wo")),
				},
			},
			"data_wo": schema.MapAttribute{
				MarkdownDescription: "A map write-only of the secret data.",
				ElementType:         types.StringType,
				Optional:            true,
				WriteOnly:           true,
				Validators: []validator.Map{
					mapvalidator.ConflictsWith(path.MatchRoot("data")),
					mapvalidator.AlsoRequires(path.MatchRoot("data_wo_revision")),
				},
			},
			"binary_data": schema.MapAttribute{
				MarkdownDescription: "A map of the secret data in base64 encoding. Use this for binary data.",
				ElementType:         types.StringType,
				Optional:            true,
				Sensitive:           true,
				// No base64 validator: SDKv2 reports invalid base64 at apply time, and a
				// plan-time check would be a behaviour change.
			},
			"binary_data_wo": schema.MapAttribute{
				MarkdownDescription: "A write-only map of the secret data in base64 encoding. Use this for binary data.",
				ElementType:         types.StringType,
				Optional:            true,
				WriteOnly:           true,
				Validators: []validator.Map{
					mapvalidator.ConflictsWith(path.MatchRoot("binary_data")),
					mapvalidator.AlsoRequires(path.MatchRoot("binary_data_wo_revision")),
				},
			},
			"binary_data_wo_revision": schema.Int64Attribute{
				MarkdownDescription: `The current revision of the write-only "binary_data_wo" attribute. Incrementing this integer value will cause Terraform to update the write-only value.`,
				Optional:            true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
					int64validator.AlsoRequires(path.MatchRoot("binary_data_wo")),
				},
			},
			"immutable": schema.BoolAttribute{
				MarkdownDescription: "Ensures that data stored in the Secret cannot be updated (only object metadata can be modified).",
				Optional:            true,
				// SDKv2 has no Default here, but its type system stores an unset bool as
				// false, and Read writes false for a Secret without immutable. A default of
				// false keeps that state, and makes an omitted immutable plan the same as
				// immutable = false.
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Type of secret",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(string(v1.SecretTypeOpaque)),
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"wait_for_service_account_token": schema.BoolAttribute{
				MarkdownDescription: "Terraform will wait for the service account token to be created.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.NamespacedMetadataSchema("secret", true),
			// SDKv2 declares only a Create timeout, so only create is user-settable.
			// timeouts.BlockAll would add read/update/delete and change the schema.
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true}),
		},
	}
}

// ModifyPlan implements [resource.ResourceWithModifyPlan].
//
// Kubernetes forbids mutating a Secret's data or clearing immutable once immutable is true,
// so any change to immutable, configured data, binary_data, or write-only revisions while
// immutable is true in state requires replacing the Secret. Metadata-only updates remain
// in-place.
func (r *SecretV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var stateImmutable types.Bool
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("immutable"), &stateImmutable)...)
	if resp.Diagnostics.HasError() || !stateImmutable.ValueBool() {
		return
	}

	var planImmutable types.Bool
	var configData, stateData, planData types.Map
	var stateBinaryData, planBinaryData types.Map
	var stateDataWORev, planDataWORev types.Int64
	var stateBinaryDataWORev, planBinaryDataWORev types.Int64

	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("immutable"), &planImmutable)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("data"), &configData)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("data"), &stateData)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("data"), &planData)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("binary_data"), &stateBinaryData)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("binary_data"), &planBinaryData)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("data_wo_revision"), &stateDataWORev)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("data_wo_revision"), &planDataWORev)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("binary_data_wo_revision"), &stateBinaryDataWORev)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("binary_data_wo_revision"), &planBinaryDataWORev)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if planImmutable.IsUnknown() || !planImmutable.ValueBool() {
		resp.RequiresReplace.Append(path.Root("immutable"))
	}
	if !configData.IsNull() && secretMapChanged(stateData, planData) {
		resp.RequiresReplace.Append(path.Root("data"))
	}
	if secretMapChanged(stateBinaryData, planBinaryData) {
		resp.RequiresReplace.Append(path.Root("binary_data"))
	}
	if planDataWORev.IsUnknown() || secretRevisionChanged(stateDataWORev, planDataWORev) {
		resp.RequiresReplace.Append(path.Root("data_wo_revision"))
	}
	if planBinaryDataWORev.IsUnknown() || secretRevisionChanged(stateBinaryDataWORev, planBinaryDataWORev) {
		resp.RequiresReplace.Append(path.Root("binary_data_wo_revision"))
	}
}

// secretMapChanged reports whether planVal differs from stateVal as a Kubernetes Secret data
// map (null and {} are equal, null elements are ignored, any unknown value counts as changed).
func secretMapChanged(stateVal, planVal types.Map) bool {
	if planVal.IsUnknown() {
		return true
	}
	for _, v := range planVal.Elements() {
		if v.IsUnknown() {
			return true
		}
	}
	return !secretStringMapsEqual(stateVal, planVal)
}

// secretDataPlanModifier plans data when it is omitted from configuration.
//
// data is Optional+Computed (server-populated for kubernetes.io/service-account-token Secrets).
// When the user configures data explicitly, the framework plans the configured value as-is.
// When data is omitted:
//   - If a write-only revision is unknown, data is planned unknown so the plan stays consistent
//     whether the revision resolves to >= 1 (null) or null (refreshed from the Secret).
//   - If a write-only revision is active (> 0), data is planned null — avoiding "(known after
//     apply)" on create and clearing stale data from state when switching from data to data_wo.
//   - Otherwise on create, data stays unknown so Create reads back server-populated keys or {}.
//   - Otherwise on update, data keeps its prior state unless Update will refresh it from the
//     Secret (a prior write-only revision is removed, or a prior data key moves to binary_data).
type secretDataPlanModifier struct{}

func (m secretDataPlanModifier) Description(_ context.Context) string {
	return "Plans data as null when a write-only revision is active, or preserves prior state when data is omitted."
}

func (m secretDataPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m secretDataPlanModifier) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}

	var diags diag.Diagnostics
	dataWORev := secretGetRevision(ctx, req.Config, "data_wo_revision", &diags)
	binDataWORev := secretGetRevision(ctx, req.Config, "binary_data_wo_revision", &diags)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if dataWORev.IsUnknown() || binDataWORev.IsUnknown() {
		resp.PlanValue = types.MapUnknown(types.StringType)
		return
	}

	if dataWORev.ValueInt64() > 0 || binDataWORev.ValueInt64() > 0 {
		resp.PlanValue = types.MapNull(types.StringType)
		return
	}

	if req.State.Raw.IsNull() {
		return
	}

	refreshed, diags := secretOmittedDataRefreshedByApply(ctx, req.Config, req.State, req.StateValue)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if refreshed {
		resp.PlanValue = types.MapUnknown(types.StringType)
		return
	}
	resp.PlanValue = req.StateValue
}

// secretAttributeGetter is what tfsdk.Config and tfsdk.State have in common.
type secretAttributeGetter interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

func secretGetRevision(ctx context.Context, from secretAttributeGetter, attribute string, diags *diag.Diagnostics) types.Int64 {
	var revision types.Int64
	diags.Append(from.GetAttribute(ctx, path.Root(attribute), &revision)...)
	return revision
}

// secretOmittedDataRefreshedByApply reports whether, with data omitted and no write-only
// revision active in configuration, Update will refresh data from the Secret to a value that
// can differ from priorData:
//
//   - A prior write-only revision (> 0 in state) is being removed, so Update writes /data and
//     refreshes data from the Secret.
//   - binary_data changes and a binary_data key is in priorData (moving a key from data to
//     binary_data), or binary_data is unknown while priorData is non-empty.
func secretOmittedDataRefreshedByApply(ctx context.Context, config tfsdk.Config, state tfsdk.State, priorData types.Map) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	for _, attribute := range []string{"data_wo_revision", "binary_data_wo_revision"} {
		stored := secretGetRevision(ctx, state, attribute, &diags)
		if diags.HasError() {
			return false, diags
		}
		if stored.ValueInt64() > 0 {
			return true, diags
		}
	}

	prior := secretStringMap(priorData)
	if len(prior) == 0 {
		return false, diags
	}
	var configuredBinary, storedBinary types.Map
	diags.Append(config.GetAttribute(ctx, path.Root("binary_data"), &configuredBinary)...)
	diags.Append(state.GetAttribute(ctx, path.Root("binary_data"), &storedBinary)...)
	if diags.HasError() {
		return false, diags
	}
	if configuredBinary.IsUnknown() {
		return true, diags
	}
	for k, v := range configuredBinary.Elements() {
		if _, ok := prior[k]; ok && v.IsUnknown() {
			return true, diags
		}
	}
	if secretStringMapsEqual(storedBinary, configuredBinary) {
		return false, diags
	}
	for k, v := range configuredBinary.Elements() {
		if _, ok := prior[k]; ok && !secretNullElement(v) {
			return true, diags
		}
	}
	return false, diags
}
