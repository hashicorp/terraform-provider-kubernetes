// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
				MarkdownDescription: "A write-only map of the secret data.",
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
				Validators: []validator.Map{
					configMapBase64Validator{},
				},
			},
			"binary_data_wo": schema.MapAttribute{
				MarkdownDescription: "A write-only map of the secret data in base64 encoding. Use this for binary data.",
				ElementType:         types.StringType,
				Optional:            true,
				WriteOnly:           true,
				Validators: []validator.Map{
					mapvalidator.ConflictsWith(path.MatchRoot("binary_data")),
					mapvalidator.AlsoRequires(path.MatchRoot("binary_data_wo_revision")),
					configMapBase64Validator{},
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
				// The API stores "" as Opaque, so "" would plan a replacement on every run.
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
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

// ValidateConfig implements [resource.ResourceWithValidateConfig] (see secretValidateDataMaps).
func (r *SecretV1) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(secretValidateDataMaps(ctx, req.Config)...)
}

// secretValidateDataMaps checks the combinations of the four data maps that Kubernetes cannot
// hold consistently, because all of them end up in the one data field of the Secret:
//
//   - A write-only map next to a normal one (data with binary_data_wo, binary_data with
//     data_wo). While a write-only revision is set, data and binary_data cannot be refreshed
//     from the Secret (its keys cannot be told apart from the write-only ones), so the normal
//     map would be neither read back nor kept apart from the write-only keys.
//   - The same key in data and binary_data, or in data_wo and binary_data_wo: the Secret keeps
//     one value per key. A null element counts, as it is part of the configuration.
//
// A map that is unknown is not checked here; ModifyPlan checks it again, when Terraform plans
// with the values known at apply.
func secretValidateDataMaps(ctx context.Context, config tfsdk.Config) diag.Diagnostics {
	var diags diag.Diagnostics
	var data, binaryData, dataWO, binaryDataWO types.Map
	diags.Append(config.GetAttribute(ctx, path.Root("data"), &data)...)
	diags.Append(config.GetAttribute(ctx, path.Root("binary_data"), &binaryData)...)
	diags.Append(config.GetAttribute(ctx, path.Root("data_wo"), &dataWO)...)
	diags.Append(config.GetAttribute(ctx, path.Root("binary_data_wo"), &binaryDataWO)...)
	if diags.HasError() {
		return diags
	}

	if secretMapSet(data) && secretMapSet(binaryDataWO) {
		diags.AddAttributeError(path.Root("binary_data_wo"), "Write-only and normal data cannot be mixed",
			`"binary_data_wo" cannot be used together with "data". Use "data_wo" instead of "data", `+
				`or "binary_data" instead of "binary_data_wo", or keep the values in two Secrets.`)
	}
	if secretMapSet(binaryData) && secretMapSet(dataWO) {
		diags.AddAttributeError(path.Root("data_wo"), "Write-only and normal data cannot be mixed",
			`"data_wo" cannot be used together with "binary_data". Use "binary_data_wo" instead of `+
				`"binary_data", or "data" instead of "data_wo", or keep the values in two Secrets.`)
	}
	diags.Append(secretValidateDistinctKeys(data, binaryData, "data", "binary_data")...)
	diags.Append(secretValidateDistinctKeys(dataWO, binaryDataWO, "data_wo", "binary_data_wo")...)
	return diags
}

// secretMapSet reports whether m is configured and known. An unknown map is checked again in
// ModifyPlan once Terraform plans with the value known at apply (it may turn out null).
func secretMapSet(m types.Map) bool {
	return !m.IsNull() && !m.IsUnknown()
}

// secretValidateDistinctKeys reports the keys that are in both maps. Nothing is reported while
// either map is null or unknown.
func secretValidateDistinctKeys(a, b types.Map, aName, bName string) diag.Diagnostics {
	var diags diag.Diagnostics
	if a.IsNull() || a.IsUnknown() || b.IsNull() || b.IsUnknown() {
		return diags
	}
	bElements := b.Elements()
	var shared []string
	for k := range a.Elements() {
		if _, ok := bElements[k]; ok {
			shared = append(shared, k)
		}
	}
	if len(shared) == 0 {
		return diags
	}
	sort.Strings(shared)
	diags.AddAttributeError(path.Root(bName), "Duplicate Secret data key",
		fmt.Sprintf("These keys are set in both %q and %q: %s. A Secret holds one value per key; set each key in one map only.",
			aName, bName, strings.Join(shared, ", ")))
	return diags
}

// ModifyPlan implements [resource.ResourceWithModifyPlan].
//
// It repeats secretValidateDataMaps and the base64 check, for values that were unknown when the
// configuration was validated. Then, because Kubernetes forbids mutating a Secret's data or
// clearing immutable once immutable is true, any change to immutable, configured data,
// binary_data, or write-only revisions while immutable is true in state requires replacing the
// Secret. Metadata-only updates remain in-place.
func (r *SecretV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	resp.Diagnostics.Append(secretValidateDataMaps(ctx, req.Config)...)
	// The base64 validator skipped values that were unknown when the configuration was
	// validated.
	var binaryData, binaryDataWO types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("binary_data"), &binaryData)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("binary_data_wo"), &binaryDataWO)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(secretValidateBase64(binaryData, "binary_data")...)
		resp.Diagnostics.Append(secretValidateBase64(binaryDataWO, "binary_data_wo")...)
	}
	if resp.Diagnostics.HasError() || req.State.Raw.IsNull() {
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

// secretDataPlanModifier plans data when it is omitted from the configuration; a configured
// data is planned as configured.
//
// data is Optional+Computed: with data omitted, state holds the Secret's keys (for example the
// token a kubernetes.io/service-account-token Secret gets from its controller). The framework
// would plan such a value unknown in every update, which shows a data change on, say, a label
// change and makes everything that reads data (a for_each over its keys) unknown too. So the
// prior value is planned, except where the apply changes it:
//
//   - A write-only revision unknown at plan time: unknown, as the revision is either set at apply
//     (data null) or not (data kept or read back).
//   - A write-only revision above 0: null. While it is set, the Secret's data mixes in write-only
//     values and is not read, so no data is kept in state (switching from data to data_wo clears
//     the old values from state).
//   - Create: left unknown; Create reads the Secret's keys back.
//   - A stored write-only revision that the configuration removes: unknown. Update rewrites
//     /data without the write-only keys and reads data back from the Secret.
//   - A key of data that moves into binary_data (secretKeyMovesToBinaryData): unknown, as the
//     key leaves data once it is read back.
type secretDataPlanModifier struct{}

func (m secretDataPlanModifier) Description(_ context.Context) string {
	return "Keeps the prior data when data is not configured, unless the apply changes the Secret's keys; null while a write-only revision is set."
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
	binaryDataWORev := secretGetRevision(ctx, req.Config, "binary_data_wo_revision", &diags)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	switch {
	case dataWORev.IsUnknown() || binaryDataWORev.IsUnknown():
		resp.PlanValue = types.MapUnknown(types.StringType)
		return
	case dataWORev.ValueInt64() > 0 || binaryDataWORev.ValueInt64() > 0:
		resp.PlanValue = types.MapNull(types.StringType)
		return
	case req.State.Raw.IsNull():
		return
	}

	// No revision is configured: one stored above 0 is being removed.
	storedDataWORev := secretGetRevision(ctx, req.State, "data_wo_revision", &diags)
	storedBinaryDataWORev := secretGetRevision(ctx, req.State, "binary_data_wo_revision", &diags)
	moves, moveDiags := secretKeyMovesToBinaryData(ctx, req.Config, req.StateValue)
	diags.Append(moveDiags...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if storedDataWORev.ValueInt64() > 0 || storedBinaryDataWORev.ValueInt64() > 0 || moves {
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

// secretKeyMovesToBinaryData reports whether a key of priorData is configured in binary_data,
// or binary_data is unknown while priorData has keys. Read files binary_data's keys under
// binary_data only, so such a key leaves data after the apply. A null element in binary_data
// is not sent to the Secret and does not move the key; an unknown one does.
func secretKeyMovesToBinaryData(ctx context.Context, config tfsdk.Config, priorData types.Map) (bool, diag.Diagnostics) {
	prior := secretStringMap(priorData)
	if len(prior) == 0 {
		return false, nil
	}
	var binaryData types.Map
	diags := config.GetAttribute(ctx, path.Root("binary_data"), &binaryData)
	if diags.HasError() {
		return false, diags
	}
	if binaryData.IsUnknown() {
		return true, diags
	}
	for k, v := range binaryData.Elements() {
		if _, inData := prior[k]; inData && !v.IsNull() {
			return true, diags
		}
	}
	return false, diags
}
