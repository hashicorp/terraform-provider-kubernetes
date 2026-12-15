// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package batchv1

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common/podspec"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	batchapi "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	_ resource.ResourceWithModifyPlan = (*JobV1)(nil)
	_ resource.ResourceWithModifyPlan = (*CronJobV1)(nil)
)

var jobTemplatePath = path.Root("spec").AtListIndex(0).AtName("template")

// jobPlanReadTimeout bounds the read of the live Job while planning.
const jobPlanReadTimeout = 30 * time.Second

func (r *JobV1) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	if noOpPlan(req, resp) {
		return
	}
	at := tftypes.NewAttributePath().WithAttributeName("spec").WithElementKeyInt(0).WithAttributeName("template")
	planned, plannedOK := valueAt(resp.Plan.Raw, at)
	prior, priorOK := valueAt(req.State.Raw, at)
	templateChanged := plannedOK && priorOK && !planned.Equal(prior)
	controllerPath := path.Root("spec").AtListIndex(0).AtName("managed_by")
	var priorController, configuredController types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, controllerPath, &priorController)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, controllerPath, &configuredController)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Legacy null state does not establish which controller owns the live Job.
	// Changes from known controller state already require replacement in the schema.
	adoptingController := priorController.IsNull() && !configuredController.IsNull() && !configuredController.IsUnknown()
	if !templateChanged && !adoptingController {
		return
	}
	// Decide against the Job as it is now: state written without a refresh can
	// be stale, and the API comparison reads a zero value as unset, so it cannot
	// see a removed block that Kubernetes holds with zero values. The state
	// stands in for a Job that no longer exists; Update then reports it as missing.
	job, filters, liveDiags := r.liveJob(ctx, req.State)
	resp.Diagnostics.Append(liveDiags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if adoptingController && job != nil {
		controller := batchapi.JobControllerName
		if job.Spec.ManagedBy != nil {
			controller = *job.Spec.ManagedBy
		}
		if controller != configuredController.ValueString() {
			resp.RequiresReplace = append(resp.RequiresReplace, controllerPath)
		}
	}
	if !templateChanged {
		return
	}
	apiDefaulted := apiDefaultedStrings(ctx, req.Plan.Schema)
	initialized, keyDiags := req.Private.GetKey(ctx, podTemplateMetadataOwnershipInitialized)
	resp.Diagnostics.Append(keyDiags...)
	owned := string(initialized) == "true"
	replace, diags := jobTemplateChanged(ctx, req.Config.Raw, resp.Plan.Raw, req.State.Raw, apiDefaulted, owned)
	if job != nil {
		if replace {
			if live, ok := liveState(ctx, job, req.State, filters); ok {
				replace, diags = jobTemplateChanged(ctx, req.Config.Raw, resp.Plan.Raw, live, apiDefaulted, owned)
			}
		}
		replace = replace || !jobTemplateSpecSatisfied(ctx, job, resp.Plan)
	}
	resp.Diagnostics.Append(diags...)
	if replace {
		resp.RequiresReplace = append(resp.RequiresReplace, jobTemplatePath)
	}
}

// liveJob reads the Job for planning. It returns nil when the Job no longer exists.
func (r *JobV1) liveJob(ctx context.Context, state tfsdk.State) (*batchapi.Job, kubernetes.MetadataFilters, diag.Diagnostics) {
	var id types.String
	diags := state.GetAttribute(ctx, path.Root("id"), &id)
	if diags.HasError() {
		return nil, nil, diags
	}
	namespace, name, err := kubernetes.IdParts(id.ValueString())
	if err != nil {
		diags.AddError("Invalid Job ID", err.Error())
		return nil, nil, diags
	}
	clients, filters, d := r.sdkv2Meta()
	diags.Append(d...)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
		return nil, nil, diags
	}
	ctx, cancel := context.WithTimeout(ctx, jobPlanReadTimeout)
	defer cancel()
	job, err := conn.BatchV1().Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil, diags
	}
	if err != nil {
		diags.AddError("Error reading Job",
			fmt.Sprintf("Planning a change to the specification of Job %q requires reading it from Kubernetes: %s", id.ValueString(), err))
		return nil, nil, diags
	}
	return job, filters, diags
}

// liveState is the state a refresh would record for the Job.
func liveState(ctx context.Context, job *batchapi.Job, state tfsdk.State, filters kubernetes.MetadataFilters) (tftypes.Value, bool) {
	var model JobV1Model
	if state.Get(ctx, &model).HasError() || flattenJob(ctx, job, &model, filters, true).HasError() {
		return tftypes.Value{}, false
	}
	live := tfsdk.State{Schema: state.Schema}
	if live.Set(ctx, &model).HasError() {
		return tftypes.Value{}, false
	}
	return live.Raw, true
}

// jobTemplateSpecSatisfied reports whether the Job's pod spec, which an update
// leaves as it is, already satisfies the planned one.
func jobTemplateSpecSatisfied(ctx context.Context, job *batchapi.Job, plan tfsdk.Plan) bool {
	at := jobTemplatePath.AtListIndex(0).AtName("spec")
	var planned types.List
	if plan.GetAttribute(ctx, at, &planned).HasError() {
		return true
	}
	flattened, diags := flattenPodSpec(ctx, job.Spec.Template.Spec, planned, true, false, at)
	return diags.HasError() || podspec.Satisfies(flattened, planned)
}

func (r *CronJobV1) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	noOpPlan(req, resp)
}

func noOpPlan(req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) bool {
	plan, unchanged, err := common.NoOpPlan(req.Config.Raw, req.Plan.Raw, req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Unable to normalize plan", err.Error())
		return false
	}
	if unchanged {
		resp.Plan.Raw = plan
	}
	return unchanged
}

// Kubernetes does not allow a Job's pod template to change, so any configured
// change the API would receive replaces the Job. Unless owned, state's template
// labels and annotations may hold keys admission added; dropping one only
// updates state.
func jobTemplateChanged(ctx context.Context, configRaw, planRaw, stateRaw tftypes.Value, apiDefaulted func(*tftypes.AttributePath) bool, owned bool) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	at := tftypes.NewAttributePath().WithAttributeName("spec").WithElementKeyInt(0).WithAttributeName("template")
	config, configOK := valueAt(configRaw, at)
	plan, planOK := valueAt(planRaw, at)
	state, stateOK := valueAt(stateRaw, at)
	if !configOK || !planOK || !stateOK || plan.Equal(state) {
		return false, diags
	}
	resolved, ok := resolveUnconfigured(at, config, plan, state, apiDefaulted)
	if !ok {
		return true, diags
	}
	typ := jobSpecType().AttrTypes["template"]
	before, err := typ.ValueFromTerraform(ctx, state)
	if err != nil {
		diags.AddError("Unable to compare Job pod template", err.Error())
		return false, diags
	}
	after, err := typ.ValueFromTerraform(ctx, resolved)
	if err != nil {
		diags.AddError("Unable to compare Job pod template", err.Error())
		return false, diags
	}
	previous, d := expandPodTemplate(ctx, before, true, nil, jobTemplatePath)
	if d.HasError() {
		return false, diags
	}
	desired, d := expandPodTemplate(ctx, after, true, nil, jobTemplatePath)
	if d.HasError() {
		return true, diags
	}
	if !owned {
		keepPlannedKeys(previous.Labels, desired.Labels)
		keepPlannedKeys(previous.Annotations, desired.Annotations)
	}
	return !podTemplatesEqual(previous, desired), diags
}

func keepPlannedKeys(prior, planned map[string]string) {
	for key := range prior {
		if _, ok := planned[key]; !ok {
			delete(prior, key)
		}
	}
}

// Job Create and Update set this private state key: their state holds only the
// configured pod template labels and annotations, not keys admission added.
const podTemplateMetadataOwnershipInitialized = "pod_template_metadata_ownership_initialized"

// podTemplatesEqual reports whether a Job holding the template have already
// has want, as the API would store them.
func podTemplatesEqual(have, want corev1.PodTemplateSpec) bool {
	have, want = *have.DeepCopy(), *want.DeepCopy()
	for _, template := range []*corev1.PodTemplateSpec{&have, &want} {
		for _, key := range jobGeneratedLabels {
			delete(template.Labels, key)
		}
		clearUnsetFalse(&template.Spec)
		podspec.NormalizeFeatureDefaults(&template.Spec)
	}
	return payloadsEqual(have, want)
}

// clearUnsetFalse clears the pointer booleans for which false means unset. The
// others default to true, or, like runAsNonRoot, are checked by Pod Security.
func clearUnsetFalse(spec *corev1.PodSpec) {
	unset := func(b **bool) {
		if *b != nil && !**b {
			*b = nil
		}
	}
	unset(&spec.ShareProcessNamespace)
	for _, containers := range [][]corev1.Container{spec.InitContainers, spec.Containers} {
		for i := range containers {
			if sc := containers[i].SecurityContext; sc != nil {
				unset(&sc.Privileged)
				unset(&sc.ReadOnlyRootFilesystem)
			}
		}
	}
}

// payloadsEqual compares objects as the API receives them: absent, null and
// empty values are equal and quantities have one spelling.
func payloadsEqual(a, b any) bool {
	x, errA := prunedJSON(a)
	y, errB := prunedJSON(b)
	return errA == nil && errB == nil && reflect.DeepEqual(x, y)
}

func prunedJSON(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return prune(out), nil
}

func prune(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for key, child := range t {
			if pruned := prune(child); pruned == nil {
				delete(t, key)
			} else {
				t[key] = pruned
			}
		}
		if len(t) == 0 {
			return nil
		}
	case []any:
		if len(t) == 0 {
			return nil
		}
		for i := range t {
			t[i] = prune(t[i])
		}
	}
	return v
}

// apiDefaultedStrings reports the strings the API fills when empty: those
// Optional and Computed without a default.
func apiDefaultedStrings(ctx context.Context, s any) func(*tftypes.AttributePath) bool {
	resourceSchema, _ := s.(schema.Schema)
	return func(at *tftypes.AttributePath) bool {
		attribute, err := resourceSchema.AttributeAtTerraformPath(ctx, at)
		str, ok := attribute.(schema.StringAttribute)
		return err == nil && ok && str.Optional && str.Computed && str.Default == nil
	}
}

// resolveUnconfigured replaces unknown values, and API-defaulted strings
// configured as "", with their prior values so payload comparison ignores
// server-populated values. It reports false when a configured value is unknown.
func resolveUnconfigured(at *tftypes.AttributePath, config, plan, state tftypes.Value, apiDefaulted func(*tftypes.AttributePath) bool) (tftypes.Value, bool) {
	if !config.IsKnown() {
		return plan, false
	}
	prior := state
	if !state.IsKnown() || state.IsNull() {
		prior = plan
	}
	switch {
	case config.IsNull() && !plan.IsKnown():
		return prior, true
	case config.IsNull() && isScalar(plan.Type()) && state.IsNull() && isZero(plan):
		// Older state can lack a field that now defaults to zero.
		return state, true
	case config.IsNull():
		// A value removed from the configuration is removed, not inherited.
		return plan, true
	case config.Equal(tftypes.NewValue(tftypes.String, "")) && apiDefaulted(at):
		return prior, prior.IsKnown()
	case !plan.IsKnown():
		return plan, false
	case plan.IsNull():
		return plan, true
	}
	switch typ := plan.Type().(type) {
	case tftypes.Object:
		var configured, planned, previous map[string]tftypes.Value
		if config.As(&configured) != nil || plan.As(&planned) != nil {
			return plan, false
		}
		if state.IsKnown() && !state.IsNull() && state.As(&previous) != nil {
			return plan, false
		}
		out := make(map[string]tftypes.Value, len(planned))
		for name, value := range planned {
			before, ok := previous[name]
			if !ok {
				before = tftypes.NewValue(value.Type(), nil)
			}
			resolved, ok := resolveUnconfigured(at.WithAttributeName(name), configured[name], value, before, apiDefaulted)
			if !ok {
				return plan, false
			}
			out[name] = resolved
		}
		return tftypes.NewValue(typ, out), true
	case tftypes.List:
		var configured, planned, previous []tftypes.Value
		if config.As(&configured) != nil || plan.As(&planned) != nil {
			return plan, false
		}
		if state.IsKnown() && !state.IsNull() && state.As(&previous) != nil {
			return plan, false
		}
		out := make([]tftypes.Value, len(planned))
		byName := containerList(at)
		for i, value := range planned {
			before, conf := tftypes.NewValue(value.Type(), nil), tftypes.NewValue(value.Type(), nil)
			switch {
			case byName:
				before = containerNamed(previous, value, before)
			case i < len(previous):
				before = previous[i]
			}
			if i < len(configured) {
				conf = configured[i]
			}
			resolved, ok := resolveUnconfigured(at.WithElementKeyInt(i), conf, value, before, apiDefaulted)
			if !ok {
				return plan, false
			}
			out[i] = resolved
		}
		return tftypes.NewValue(typ, out), true
	}
	return plan, plan.IsFullyKnown()
}

// containerList reports whether at is a container or init_container list,
// whose elements are matched by name rather than by position.
func containerList(at *tftypes.AttributePath) bool {
	steps := at.Steps()
	if len(steps) == 0 {
		return false
	}
	name, ok := steps[len(steps)-1].(tftypes.AttributeName)
	return ok && (name == "container" || name == "init_container")
}

// containerNamed returns the element of previous with the name of value, or
// fallback when there is none.
func containerNamed(previous []tftypes.Value, value, fallback tftypes.Value) tftypes.Value {
	name := func(v tftypes.Value) (tftypes.Value, bool) {
		var attributes map[string]tftypes.Value
		if !v.IsKnown() || v.IsNull() || v.As(&attributes) != nil {
			return tftypes.Value{}, false
		}
		n, ok := attributes["name"]
		return n, ok && n.IsKnown() && !n.IsNull()
	}
	want, ok := name(value)
	if !ok {
		return fallback
	}
	for _, candidate := range previous {
		if have, ok := name(candidate); ok && have.Equal(want) {
			return candidate
		}
	}
	return fallback
}

func isZero(value tftypes.Value) bool {
	return value.Equal(tftypes.NewValue(tftypes.String, "")) || value.Equal(tftypes.NewValue(tftypes.Bool, false)) ||
		value.Equal(tftypes.NewValue(tftypes.Number, 0))
}

func isScalar(typ tftypes.Type) bool {
	switch typ.(type) {
	case tftypes.Object, tftypes.List, tftypes.Set, tftypes.Map, tftypes.Tuple:
		return false
	}
	return true
}

func valueAt(root tftypes.Value, at *tftypes.AttributePath) (tftypes.Value, bool) {
	found, _, err := tftypes.WalkAttributePath(root, at)
	if err != nil {
		return tftypes.Value{}, false
	}
	value, ok := found.(tftypes.Value)
	return value, ok
}

// For these integers, changing between null and zero does not change the API object.
type zeroEquivalentInt64RequiresReplace struct{}

func (zeroEquivalentInt64RequiresReplace) Description(context.Context) string {
	return "Changes require replacement; null and zero are equivalent."
}

func (m zeroEquivalentInt64RequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (zeroEquivalentInt64RequiresReplace) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	zero := types.Int64Value(0)
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) ||
		((req.PlanValue.IsNull() || req.PlanValue.Equal(zero)) && (req.StateValue.IsNull() || req.StateValue.Equal(zero))) {
		return
	}
	resp.RequiresReplace = true
}

type zeroEquivalentStringRequiresReplace struct{}

func (zeroEquivalentStringRequiresReplace) Description(context.Context) string {
	return "Changes require replacement; null and an empty string are equivalent."
}

func (m zeroEquivalentStringRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (zeroEquivalentStringRequiresReplace) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) ||
		(req.PlanValue.ValueString() == "" && !req.PlanValue.IsUnknown() && req.StateValue.ValueString() == "") {
		return
	}
	resp.RequiresReplace = true
}

// An empty value defers to the API default, so it never replaces.
type apiDefaultedStringRequiresReplace struct{}

func (apiDefaultedStringRequiresReplace) Description(context.Context) string {
	return "Changes require replacement; an empty value keeps the Kubernetes default."
}

func (m apiDefaultedStringRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (apiDefaultedStringRequiresReplace) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) ||
		req.PlanValue.Equal(types.StringValue("")) {
		return
	}
	resp.RequiresReplace = true
}

// Only the number of blocks is compared here; child attributes have their own replacement
// rules.
type listSizeRequiresReplace struct{}

func (listSizeRequiresReplace) Description(context.Context) string {
	return "Adding or removing the block requires replacement."
}

func (m listSizeRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (listSizeRequiresReplace) PlanModifyList(_ context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.IsUnknown() || req.StateValue.IsUnknown() {
		return
	}
	resp.RequiresReplace = len(req.PlanValue.Elements()) != len(req.StateValue.Elements())
}

// The selector replaces the object when the selector Kubernetes would receive
// changes, not when only its representation does.
type jobSelectorRequiresReplace struct{}

func (jobSelectorRequiresReplace) Description(context.Context) string {
	return "Changes to the selector require replacement."
}

func (m jobSelectorRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (jobSelectorRequiresReplace) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	resp.RequiresReplace = !fullyKnown(ctx, req.PlanValue) ||
		!payloadsEqual(expandLabelSelector(req.StateValue), expandLabelSelector(req.PlanValue))
}

// Kubernetes rejects any change to a Job's pod failure policy.
type jobPolicyRequiresReplace struct{}

func (jobPolicyRequiresReplace) Description(context.Context) string {
	return "Changes to the pod failure policy require replacement."
}

func (m jobPolicyRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (jobPolicyRequiresReplace) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	resp.RequiresReplace = !fullyKnown(ctx, req.PlanValue) ||
		!payloadsEqual(expandPodFailurePolicy(req.StateValue), expandPodFailurePolicy(req.PlanValue))
}

func fullyKnown(ctx context.Context, value attr.Value) bool {
	raw, err := value.ToTerraformValue(ctx)
	return err == nil && raw.IsFullyKnown()
}

// Omitting a previously managed controller restores the built-in controller.
// ModifyPlan checks the live controller when adopting it from legacy null state.
type jobManagedByRequiresReplace struct{}

func (jobManagedByRequiresReplace) Description(context.Context) string {
	return "Changing the Job controller requires replacement."
}
func (m jobManagedByRequiresReplace) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (jobManagedByRequiresReplace) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	if req.StateValue.IsNull() && !req.PlanValue.IsUnknown() {
		return // ModifyPlan compares adoption against the live controller.
	}
	effective := func(v types.String) string {
		if v.IsNull() {
			return "kubernetes.io/job-controller"
		}
		return v.ValueString()
	}
	resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.IsUnknown() || effective(req.PlanValue) != effective(req.StateValue)
}

// backoffLimitPerIndexDefault plans the API default of backoff_limit, MaxInt32,
// when it is omitted and an Indexed job sets backoff_limit_per_index above
// zero: the schema default of 6 only applies without per-index limits. A Job
// created by an earlier version that stored 6 keeps it while its per-index
// limit is unchanged, so it shows no diff.
type backoffLimitPerIndexDefault struct{}

func (backoffLimitPerIndexDefault) Description(context.Context) string {
	return "Defaults to 2147483647 when an Indexed job sets backoff_limit_per_index above zero, and to 6 otherwise."
}

func (m backoffLimitPerIndexDefault) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (backoffLimitPerIndexDefault) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.ConfigValue.IsNull() {
		return
	}
	perIndexPath := req.Path.ParentPath().AtName("backoff_limit_per_index")
	var perIndex, priorPerIndex types.Int64
	var mode types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, perIndexPath, &perIndex)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, req.Path.ParentPath().AtName("completion_mode"), &mode)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if perIndex.IsUnknown() || mode.IsUnknown() {
		resp.PlanValue = types.Int64Unknown()
		return
	}
	// backoff_limit_per_index is sent only for an Indexed job.
	if perIndex.ValueInt64() <= 0 || mode.ValueString() != "Indexed" {
		return
	}
	if !req.State.Raw.IsNull() && req.StateValue.Equal(types.Int64Value(6)) {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, perIndexPath, &priorPerIndex)...)
		if !resp.Diagnostics.HasError() && priorPerIndex.Equal(perIndex) {
			resp.PlanValue = req.StateValue
			return
		}
	}
	resp.PlanValue = types.Int64Value(math.MaxInt32)
}
