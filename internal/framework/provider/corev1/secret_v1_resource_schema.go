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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	v1 "k8s.io/api/core/v1"
)

const secretImmutableRequiresReplaceDescription = "Replaces the Secret when this value changes while immutable is true in state."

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
					secretRequiresReplaceIfImmutableMap(true),
				},
			},
			"data_wo_revision": schema.Int64Attribute{
				MarkdownDescription: `The current revision of the write-only "data_wo" attribute. Incrementing this integer value will cause Terraform to update the write-only value.`,
				Optional:            true,
				// Computed only so that secretWORevisionPlanModifier can keep SDKv2's stored 0
				// once the revision is removed from the configuration.
				Computed: true,
				PlanModifiers: []planmodifier.Int64{
					secretWORevisionPlanModifier{},
				},
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
					// SDKv2 RequiredWith: data_wo must be set when the revision is.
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
				},
			},
			"binary_data": schema.MapAttribute{
				MarkdownDescription: "A map of the secret data in base64 encoding. Use this for binary data.",
				ElementType:         types.StringType,
				Optional:            true,
				Sensitive:           true,
				// No base64 validator: SDKv2 reports invalid base64 at apply time, and a
				// plan-time check would be a behaviour change.
				PlanModifiers: []planmodifier.Map{
					secretRequiresReplaceIfImmutableMap(false),
				},
			},
			"binary_data_wo": schema.MapAttribute{
				MarkdownDescription: "A write-only map of the secret data in base64 encoding. Use this for binary data.",
				ElementType:         types.StringType,
				Optional:            true,
				WriteOnly:           true,
				Validators: []validator.Map{
					mapvalidator.ConflictsWith(path.MatchRoot("binary_data")),
				},
			},
			"binary_data_wo_revision": schema.Int64Attribute{
				MarkdownDescription: `The current revision of the write-only "binary_data_wo" attribute. Incrementing this integer value will cause Terraform to update the write-only value.`,
				Optional:            true,
				// Computed only so that secretWORevisionPlanModifier can keep SDKv2's stored 0
				// once the revision is removed from the configuration.
				Computed: true,
				PlanModifiers: []planmodifier.Int64{
					secretWORevisionPlanModifier{},
				},
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
					// SDKv2 RequiredWith: binary_data_wo must be set when the revision is.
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
				PlanModifiers: []planmodifier.Bool{
					// SDKv2 CustomizeDiff: an immutable Secret is replaced when immutable
					// changes. RequiresReplaceIf only calls this when plan and state differ.
					boolplanmodifier.RequiresReplaceIf(
						func(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
							resp.RequiresReplace = req.StateValue.ValueBool()
						},
						secretImmutableRequiresReplaceDescription,
						secretImmutableRequiresReplaceDescription,
					),
				},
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
// It turns a plan that changes nothing into an empty plan, as SDKv2's diff was. The framework
// marks every Computed attribute without a configuration value unknown (metadata
// resource_version and generation here) as soon as the proposed state differs from the prior
// state, before the attribute plan modifiers run. When those modifiers then plan the prior
// value for everything (secretDataPlanModifier keeping data while a write-only revision is
// set, for example a changed data next to binary_data_wo_revision), the unknowns would still
// plan an update that SDKv2 never planned. So, when the plan equals the prior state apart from
// those two unknowns, the prior state is planned.
func (r *SecretV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Nothing to compare on create, and nothing to plan on destroy.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	// This only ever narrows a plan to the prior state, so a plan that cannot be decoded into
	// the model is left as it is, without an error: for example an unknown metadata block (a
	// dynamic block whose for_each is known only at apply time), which the model's metadata
	// slice cannot hold.
	var plan, state SecretV1Model
	if diags := req.Plan.Get(ctx, &plan); diags.HasError() {
		return
	}
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || len(plan.Metadata) != 1 || len(state.Metadata) != 1 {
		return
	}

	// Copy the metadata element: plan.Metadata shares its array with the request.
	metadata := plan.Metadata[0]
	if metadata.ResourceVersion.IsUnknown() {
		metadata.ResourceVersion = state.Metadata[0].ResourceVersion
	}
	if metadata.Generation.IsUnknown() {
		metadata.Generation = state.Metadata[0].Generation
	}
	plan.Metadata = []common.NamespacedMetadataModel{metadata}

	candidate := tfsdk.Plan{Schema: req.Plan.Schema, Raw: req.Plan.Raw.Copy()}
	if diags := candidate.Set(ctx, &plan); diags.HasError() {
		return
	}
	if candidate.Raw.Equal(req.State.Raw) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
}

// secretDataPlanModifier plans data the way SDKv2 diffed it.
//
//   - data is Optional+Computed. SDKv2 never diffs a Computed attribute that is not in the
//     configuration, so an omitted data keeps its prior value, null included. The framework
//     would otherwise mark it unknown on every update.
//   - The exceptions are the applies after which SDKv2's Read stored a data that differs from
//     the prior one (secretOmittedDataRefreshedByApply). SDKv2's legacy type system let it
//     store that value although it planned the prior one; a framework provider must store what
//     it planned, so data is planned unknown there and Update reads it from the Secret.
//   - SDKv2's DiffSuppressFunc hides every data difference while data_wo_revision or
//     binary_data_wo_revision is above 0 (see secretWriteOnlyRevisionSet). Terraform accepts
//     the prior value in place of the configured one only when the prior value is not null, so
//     a data set next to a revision on a Secret whose stored data is null is planned as
//     configured.
type secretDataPlanModifier struct{}

func (m secretDataPlanModifier) Description(_ context.Context) string {
	return "Keeps the prior data when data is not configured, or while a write-only revision is set."
}

func (m secretDataPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m secretDataPlanModifier) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	// Nothing to keep on create, and nothing to plan on destroy.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	if req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
		refreshed, diags := secretOmittedDataRefreshedByApply(ctx, req.Config, req.State, req.StateValue)
		resp.Diagnostics.Append(diags...)
		if refreshed && !resp.Diagnostics.HasError() {
			// Update reads it back from the Secret (flattenSecretV1), as SDKv2's Read did.
			resp.PlanValue = types.MapUnknown(types.StringType)
		}
		return
	}

	if req.StateValue.IsNull() {
		return
	}

	suppress, diags := secretWriteOnlyRevisionSet(ctx, req.Config, req.State)
	resp.Diagnostics.Append(diags...)
	if !suppress || resp.Diagnostics.HasError() {
		return
	}
	replaced, diags := secretImmutableDataChanged(ctx, req.State, req.ConfigValue, req.StateValue)
	resp.Diagnostics.Append(diags...)
	if !replaced {
		resp.PlanValue = req.StateValue
	}
}

// secretImmutableDataChanged reports whether SDKv2's CustomizeDiff replaced the Secret for a
// data or binary_data change: immutable is true in state and the new value differs from the
// stored one as d.HasChange saw it (null and {} are equal, null values are ignored, an unknown
// value is a change). That HasChange reads the configuration, not the diff, so SDKv2 replaced
// the Secret even for a data change its DiffSuppressFunc hid while a write-only revision is set.
func secretImmutableDataChanged(ctx context.Context, state tfsdk.State, newValue, stateValue types.Map) (bool, diag.Diagnostics) {
	var immutable types.Bool
	diags := state.GetAttribute(ctx, path.Root("immutable"), &immutable)
	if diags.HasError() || !immutable.ValueBool() {
		return false, diags
	}
	if newValue.IsUnknown() {
		return true, diags
	}
	for _, v := range newValue.Elements() {
		if v.IsUnknown() {
			return true, diags
		}
	}
	return !secretStringMapsEqual(newValue, stateValue), diags
}

// secretWORevisionPlanModifier plans data_wo_revision and binary_data_wo_revision as SDKv2
// stored them when they are not configured.
//
// SDKv2 stores null for a revision that was never set, and 0 once a set revision is removed
// from the configuration; it sees no difference between 0 and null afterwards. A plain Optional
// attribute would plan null against that stored 0, a one-time update after upgrading that
// SDKv2 never planned. So, with no revision configured: plan null while nothing is stored
// (create, import, never set), and 0 otherwise (removing 3 plans 3 -> 0, as SDKv2 did).
type secretWORevisionPlanModifier struct{}

func (m secretWORevisionPlanModifier) Description(_ context.Context) string {
	return "Plans null while no revision was ever stored, and 0 once a stored revision is removed from the configuration."
}

func (m secretWORevisionPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m secretWORevisionPlanModifier) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	// Nothing to plan on destroy; a configured (or unknown) revision is planned as configured.
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}

	if req.StateValue.IsNull() {
		resp.PlanValue = types.Int64Null()
		return
	}
	resp.PlanValue = types.Int64Value(0)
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

// secretWriteOnlyRevisionSet reports whether data_wo_revision or binary_data_wo_revision is
// above 0 as SDKv2's data DiffSuppressFunc saw it. That function calls d.Get, which merges the
// configuration over the prior state: a revision in the configuration wins, and a revision
// removed from the configuration still reads its stored value (so the plan that removes it
// still suppresses data).
//
// A revision unknown at plan time counts as set. Its validator (at least 1) leaves it two
// values at apply: 1 or more, which suppresses data, or null, which reads the stored revision.
// SDKv2's d.Get read the unknown as 0, so its first plan showed the configured data, but the
// plan it applied, made with the value known, suppressed it. A framework provider may not move
// a known planned data between those two plans ("Provider produced inconsistent final plan"),
// so the first plan already keeps the prior data, as the applied plan does in the usual case.
// Only an unknown revision that turns out null, on a Secret with no stored revision, still
// plans differently at apply.
func secretWriteOnlyRevisionSet(ctx context.Context, config tfsdk.Config, state tfsdk.State) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	for _, attribute := range []string{"binary_data_wo_revision", "data_wo_revision"} {
		revision := secretGetRevision(ctx, config, attribute, &diags)
		if revision.IsNull() && !state.Raw.IsNull() {
			revision = secretGetRevision(ctx, state, attribute, &diags)
		}
		if diags.HasError() {
			return false, diags
		}
		if revision.IsUnknown() || revision.ValueInt64() > 0 {
			return true, diags
		}
	}
	return false, diags
}

// secretOmittedDataRefreshedByApply reports whether, with data omitted from the configuration,
// SDKv2's Read at the end of this update stored a data that can differ from the prior one
// (priorData). SDKv2's Read refreshes data only when no write-only revision is above 0 after
// the apply, so nothing is reported while a configured revision is above 0. Otherwise:
//
//   - A revision above 0 in state is being removed. SDKv2's Update rewrote /data (from the
//     write-only map, if still configured) and its Read then stored the Secret's keys, where
//     state held data that Read had not refreshed while the revision was set. A configured
//     revision unknown at plan time counts as possibly removed: at apply it is either 1 or more
//     (the prior data stays) or null (data is refreshed). Planning unknown now is consistent
//     with both; planning the prior data would fail the null case with "Provider produced
//     inconsistent final plan".
//   - binary_data changes and a binary_data key is in the prior data (a key moved from data to
//     binary_data, its value possibly unknown), or binary_data is unknown while the prior data
//     is not empty. SDKv2's Read removed every binary_data key from data.
func secretOmittedDataRefreshedByApply(ctx context.Context, config tfsdk.Config, state tfsdk.State, priorData types.Map) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	revisionStored := false
	for _, attribute := range []string{"data_wo_revision", "binary_data_wo_revision"} {
		configured := secretGetRevision(ctx, config, attribute, &diags)
		stored := secretGetRevision(ctx, state, attribute, &diags)
		if diags.HasError() || (!configured.IsUnknown() && configured.ValueInt64() > 0) {
			return false, diags
		}
		// Null, 0 or unknown: a stored revision above 0 is (or may be) removed.
		revisionStored = revisionStored || stored.ValueInt64() > 0
	}
	if revisionStored {
		return true, diags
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
	// A prior data key configured in binary_data with a value known only at apply time: the
	// comparison below cannot see it (secretStringMap drops unknown values), but the plan made
	// at apply time, with the value known, sees the moved key. Planning unknown now keeps the
	// two plans consistent.
	for k, v := range configuredBinary.Elements() {
		if _, ok := prior[k]; ok && v.IsUnknown() {
			return true, diags
		}
	}
	if secretStringMapsEqual(storedBinary, configuredBinary) {
		return false, diags
	}
	for k, v := range configuredBinary.Elements() {
		// A null value is not a binary_data key for SDKv2 (its shim drops it).
		if _, ok := prior[k]; ok && !secretNullElement(v) {
			return true, diags
		}
	}
	return false, diags
}

// secretRequiresReplaceIfImmutableMap ports SDKv2's CustomizeDiff for data and binary_data:
// while immutable is true in state, a change replaces the Secret (secretImmutableDataChanged).
//
// SDKv2's HasChange sees no change between null and an empty map (its type system has no
// difference between them), nor for a null value inside the map (its shim drops the key), so
// neither does this; the framework still plans the state-only update between them, but never
// a replacement.
//
// For data, HasChange also saw no change for an omitted data (Optional+Computed is not diffed
// when it is not configured, so it reads the stored value), which configuredOnly covers; the
// framework may still plan a data change there (see secretDataPlanModifier), and that must not
// replace the Secret. A configured data is compared even while a write-only revision is set:
// SDKv2's HasChange read the configuration, not the diff its DiffSuppressFunc had hidden.
func secretRequiresReplaceIfImmutableMap(configuredOnly bool) planmodifier.Map {
	return mapplanmodifier.RequiresReplaceIf(
		func(ctx context.Context, req planmodifier.MapRequest, resp *mapplanmodifier.RequiresReplaceIfFuncResponse) {
			if configuredOnly && req.ConfigValue.IsNull() {
				return
			}
			replace, diags := secretImmutableDataChanged(ctx, req.State, req.PlanValue, req.StateValue)
			resp.Diagnostics.Append(diags...)
			resp.RequiresReplace = replace && !resp.Diagnostics.HasError()
		},
		secretImmutableRequiresReplaceDescription,
		secretImmutableRequiresReplaceDescription,
	)
}
