// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package podspec

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	sdkschema "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
)

// Each owner forces replacement exactly where its SDKv2 resource declared ForceNew.
// SDKv2 is read through its deprecated unversioned names, the ones it still
// registers; kubernetes_cron_job is batch/v1beta1, whose job template is the
// same jobSpecFields schema as the v1 resource.
func TestReplacementMatchesSDKv2(t *testing.T) {
	sdk := kubernetes.Provider().ResourcesMap
	template := []string{"spec", "template", "spec"}
	for name, tc := range map[string]struct {
		options Options
		sdk     string
		at      []string
	}{
		"deployment":   {Deployment(), "kubernetes_deployment", template},
		"daemon_set":   {DaemonSet(), "kubernetes_daemonset", template},
		"stateful_set": {StatefulSet(), "kubernetes_stateful_set", template},
		"pod":          {Pod(), "kubernetes_pod", []string{"spec"}},
		"job":          {Job(), "kubernetes_job", template},
		"cron_job":     {CronJob(), "kubernetes_cron_job", []string{"spec", "job_template", "spec", "template", "spec"}},
	} {
		t.Run(name, func(t *testing.T) {
			legacy := sdk[tc.sdk].Schema[tc.at[0]]
			for _, step := range tc.at[1:] {
				legacy = legacy.Elem.(*sdkschema.Resource).Schema[step]
			}
			want := map[string]bool{}
			sdkForceNew("spec", legacy, want)
			// Framework-only, and replaced on change like the claim template fields beside it.
			want["spec.volume.ephemeral.volume_claim_template.spec.volume_attributes_class_name"] = true
			if !tc.options.Immutable {
				// A workload's pod template is mutable; SDKv2 still forced replacement here.
				for path := range want {
					if strings.HasPrefix(path, "spec.volume.ephemeral.") || strings.Contains(path, ".match_fields") || path == "spec.volume.azure_file.secret_namespace" {
						want[path] = false
					}
				}
			}
			if tc.options.Immutable {
				// SDKv2 omitted ForceNew here, but the API rejects the change.
				want["spec.dns_config.searches"] = true
				// These features are exposed only by the Framework resources.
				want["spec.host_users"] = true
				want["spec.container.security_context.proc_mount"] = true
				want["spec.init_container.security_context.proc_mount"] = true
				// The image object handles changes to its source and presence;
				// computed child values do not replace it on their own.
				want["spec.volume.image"] = true
				want["spec.volume.image.reference"] = false
				want["spec.volume.image.pull_policy"] = false
				for _, field := range []string{"set_hostname_as_fqdn", "hostname_override", "resources", "resources.limits", "resources.requests", "resource_claims", "scheduling_gates", "volume.projected.sources.cluster_trust_bundle", "volume.projected.sources.pod_certificate", "security_context.app_armor_profile", "security_context.supplemental_groups_policy", "security_context.se_linux_change_policy"} {
					want["spec."+field] = true
				}
				for _, affinity := range []string{"pod_affinity", "pod_anti_affinity"} {
					for _, term := range []string{"required_during_scheduling_ignored_during_execution", "preferred_during_scheduling_ignored_during_execution.pod_affinity_term"} {
						for _, keys := range []string{"match_label_keys", "mismatch_label_keys"} {
							want["spec.affinity."+affinity+"."+term+"."+keys] = true
						}
					}
				}
				for _, container := range []string{"container", "init_container"} {
					for _, field := range []string{"resources.claims", "resize_policy", "restart_policy_rules", "env.value_from.file_key_ref", "security_context.app_armor_profile", "security_context.windows_options", "volume_mount.recursive_read_only", "liveness_probe.termination_grace_period_seconds", "startup_probe.termination_grace_period_seconds", "lifecycle.pre_stop.sleep", "lifecycle.post_start.sleep"} {
						want["spec."+container+"."+field] = true
					}
					for _, handler := range []string{"liveness_probe", "readiness_probe", "startup_probe"} {
						want["spec."+container+"."+handler+".tcp_socket.host"] = true
					}
				}
			}

			spec := For(tc.options).Spec
			got := map[string]bool{"spec": hasReplacement(spec.PlanModifiers)}
			frameworkReplacement("spec", spec.NestedObject.Attributes, spec.NestedObject.Blocks, got)
			for path := range union(want, got) {
				if want[path] != got[path] {
					t.Errorf("%s: replacement = %t, SDKv2 ForceNew = %t", path, got[path], want[path])
				}
			}
			var restartPolicy defaults.StringResponse
			spec.NestedObject.Attributes["restart_policy"].(schema.StringAttribute).Default.DefaultString(context.Background(), defaults.StringRequest{}, &restartPolicy)
			if want := legacy.Elem.(*sdkschema.Resource).Schema["restart_policy"].Default; restartPolicy.PlanValue.ValueString() != want {
				t.Errorf("restart_policy default = %s, SDKv2 = %v", restartPolicy.PlanValue, want)
			}
		})
	}
}

func sdkForceNew(path string, s *sdkschema.Schema, out map[string]bool) {
	out[path] = s.ForceNew
	if r, ok := s.Elem.(*sdkschema.Resource); ok {
		for name, child := range r.Schema {
			sdkForceNew(path+"."+name, child, out)
		}
	}
}

// Lists of objects that SDKv2 modelled as blocks carry their children's
// replacement on the list itself.
func frameworkReplacement(path string, attributes map[string]schema.Attribute, blocks map[string]schema.Block, out map[string]bool) {
	for name, attribute := range attributes {
		p := path + "." + name
		switch a := attribute.(type) {
		case schema.ListAttribute:
			object, ok := a.ElementType.(types.ObjectType)
			if !ok {
				out[p] = hasReplacement(a.PlanModifiers)
				continue
			}
			out[p] = false
			for child := range object.AttrTypes {
				out[p+"."+child] = hasReplacement(a.PlanModifiers)
			}
		case schema.ListNestedAttribute:
			out[p] = hasReplacement(a.PlanModifiers)
			frameworkReplacement(p, a.NestedObject.Attributes, nil, out)
		case schema.SingleNestedAttribute:
			out[p] = hasReplacement(a.PlanModifiers)
			frameworkReplacement(p, a.Attributes, nil, out)
		default:
			out[p] = podObjectRequiresStructuralReplacement(schema.NestedBlockObject{Attributes: map[string]schema.Attribute{name: attribute}})
		}
	}
	for name, block := range blocks {
		b := block.(schema.ListNestedBlock)
		p := path + "." + name
		out[p] = slices.ContainsFunc(b.PlanModifiers, func(m planmodifier.List) bool {
			_, structural := m.(podListStructureRequiresReplace)
			return structural
		})
		frameworkReplacement(p, b.NestedObject.Attributes, b.NestedObject.Blocks, out)
	}
}

func hasReplacement[T any](modifiers []T) bool {
	return slices.ContainsFunc(modifiers, func(m T) bool {
		_, inherited := any(m).(podListInheritedRequiresReplace)
		return !inherited && podModifiersRequireReplacement([]T{m})
	})
}

func union(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// SDKv2 stored omitted scalars as zero values, so moving between zero and
// null must not replace an immutable pod spec.
func TestReplacementIgnoresZeroValues(t *testing.T) {
	modifier := podStringRequiresReplace{stringplanmodifier.RequiresReplace()}
	for _, tc := range []struct {
		state, plan types.String
		replace     bool
	}{
		{types.StringValue(""), types.StringNull(), false},
		{types.StringNull(), types.StringValue(""), false},
		{types.StringValue("a"), types.StringNull(), true},
		{types.StringValue("a"), types.StringValue("b"), true},
	} {
		req := planmodifier.StringRequest{StateValue: tc.state, PlanValue: tc.plan, ConfigValue: tc.plan}
		req.State.Raw = tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
		req.Plan.Raw = req.State.Raw
		var resp planmodifier.StringResponse
		modifier.PlanModifyString(context.Background(), req, &resp)
		if resp.RequiresReplace != tc.replace {
			t.Errorf("%s -> %s: replace = %t, want %t", tc.state, tc.plan, resp.RequiresReplace, tc.replace)
		}
	}
}

func TestAPIDefaultedPointerReplacement(t *testing.T) {
	for name, tc := range map[string]struct {
		state, config, plan attr.Value
		replace             bool
	}{
		"host users omitted":      {types.BoolNull(), types.BoolNull(), types.BoolUnknown(), false},
		"host users true default": {types.BoolNull(), types.BoolValue(true), types.BoolValue(true), false},
		"host users false":        {types.BoolNull(), types.BoolValue(false), types.BoolValue(false), true},
		"host users restored":     {types.BoolValue(false), types.BoolValue(true), types.BoolValue(true), true},
		"host users retained":     {types.BoolValue(false), types.BoolNull(), types.BoolValue(false), false},
		"host users unknown":      {types.BoolValue(true), types.BoolUnknown(), types.BoolUnknown(), true},
		"proc mount omitted":      {types.StringNull(), types.StringNull(), types.StringUnknown(), false},
		"proc mount Default":      {types.StringNull(), types.StringValue("Default"), types.StringValue("Default"), false},
		"proc mount Unmasked":     {types.StringNull(), types.StringValue("Unmasked"), types.StringValue("Unmasked"), true},
		"proc mount restored":     {types.StringValue("Unmasked"), types.StringValue("Default"), types.StringValue("Default"), true},
		"proc mount retained":     {types.StringValue("Unmasked"), types.StringNull(), types.StringValue("Unmasked"), false},
		"proc mount unknown":      {types.StringValue("Default"), types.StringUnknown(), types.StringUnknown(), true},
	} {
		t.Run(name, func(t *testing.T) {
			raw := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
			state, plan := tfsdk.State{Raw: raw}, tfsdk.Plan{Raw: raw}
			var replace bool
			switch value := tc.plan.(type) {
			case types.Bool:
				var response planmodifier.BoolResponse
				podHostUsersRequiresReplace{}.PlanModifyBool(context.Background(), planmodifier.BoolRequest{
					State: state, Plan: plan, StateValue: tc.state.(types.Bool), ConfigValue: tc.config.(types.Bool), PlanValue: value,
				}, &response)
				replace = response.RequiresReplace
			case types.String:
				var response planmodifier.StringResponse
				podProcMountRequiresReplace{}.PlanModifyString(context.Background(), planmodifier.StringRequest{
					State: state, Plan: plan, StateValue: tc.state.(types.String), ConfigValue: tc.config.(types.String), PlanValue: value,
				}, &response)
				replace = response.RequiresReplace
			}
			if replace != tc.replace {
				t.Fatalf("replace = %t, want %t", replace, tc.replace)
			}
		})
	}
}

func TestImageVolumeObjectPlan(t *testing.T) {
	attributes := map[string]attr.Type{"reference": types.StringType, "pull_policy": types.StringType}
	image := func(reference string, policy types.String) types.Object {
		return types.ObjectValueMust(attributes, map[string]attr.Value{"reference": types.StringValue(reference), "pull_policy": policy})
	}
	absent, unresolved := types.ObjectNull(attributes), types.ObjectUnknown(attributes)
	current := image("example.com/data:v1", types.StringValue("IfNotPresent"))
	for name, tc := range map[string]struct {
		state, config, plan types.Object
		replace             bool
	}{
		"absent":          {absent, absent, absent, false},
		"added":           {absent, current, current, true},
		"removed":         {current, absent, absent, true},
		"unchanged":       {current, current, current, false},
		"reference":       {current, image("example.com/data:v2", types.StringNull()), image("example.com/data:v2", types.StringUnknown()), true},
		"policy":          {current, image("example.com/data:v1", types.StringValue("Never")), image("example.com/data:v1", types.StringValue("Never")), true},
		"computed policy": {current, image("example.com/data:v1", types.StringNull()), image("example.com/data:v1", types.StringUnknown()), false},
		"unknown policy":  {current, image("example.com/data:v1", types.StringUnknown()), image("example.com/data:v1", types.StringUnknown()), true},
		"unknown object":  {current, unresolved, unresolved, true},
	} {
		t.Run(name, func(t *testing.T) {
			raw := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
			request := planmodifier.ObjectRequest{State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw},
				StateValue: tc.state, ConfigValue: tc.config, PlanValue: tc.plan}
			var response planmodifier.ObjectResponse
			podOptionalObjectRequiresReplace{}.PlanModifyObject(context.Background(), request, &response)
			if response.Diagnostics.HasError() || response.RequiresReplace != tc.replace {
				t.Fatalf("replace = %t, want %t; diagnostics = %v", response.RequiresReplace, tc.replace, response.Diagnostics)
			}
		})
	}
}

// Pod-level resources replace an immutable owner when added or removed; a
// respelled quantity is left to the quantity maps.
func TestPodResourcesPresencePlan(t *testing.T) {
	attributes := map[string]attr.Type{"limits": types.MapType{ElemType: types.StringType}, "requests": types.MapType{ElemType: types.StringType}}
	resources := func(cpu string) types.Object {
		limits := types.MapValueMust(types.StringType, map[string]attr.Value{"cpu": types.StringValue(cpu)})
		return types.ObjectValueMust(attributes, map[string]attr.Value{"limits": limits, "requests": types.MapUnknown(types.StringType)})
	}
	absent := types.ObjectNull(attributes)
	for name, tc := range map[string]struct {
		state, plan types.Object
		replace     bool
	}{
		"absent":    {absent, absent, false},
		"added":     {absent, resources("1"), true},
		"removed":   {resources("1"), absent, true},
		"respelled": {resources("1"), resources("1000m"), false},
		"unknown":   {resources("1"), types.ObjectUnknown(attributes), true},
	} {
		raw := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
		var response planmodifier.ObjectResponse
		podObjectPresenceRequiresReplace{}.PlanModifyObject(context.Background(), planmodifier.ObjectRequest{
			State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw}, StateValue: tc.state, PlanValue: tc.plan}, &response)
		if response.RequiresReplace != tc.replace {
			t.Errorf("%s: replace = %t, want %t", name, response.RequiresReplace, tc.replace)
		}
	}
}

func TestNewPodFeatureSchemas(t *testing.T) {
	for name, options := range map[string]Options{"pod": Pod(), "deployment": Deployment(), "daemonset": DaemonSet(), "statefulset": StatefulSet(), "job": Job(), "cronjob": CronJob()} {
		t.Run(name, func(t *testing.T) {
			object := builder{o: options}.podSpecObject()
			hostUsers := object.Attributes["host_users"].(schema.BoolAttribute)
			if !hostUsers.Optional || !hostUsers.Computed || hostUsers.Default != nil {
				t.Fatal("host_users must use an API default")
			}
			for _, kind := range []string{"container", "init_container"} {
				container := object.Blocks[kind].(schema.ListNestedBlock).NestedObject
				security := container.Blocks["security_context"].(schema.ListNestedBlock).NestedObject
				procMount := security.Attributes["proc_mount"].(schema.StringAttribute)
				if !procMount.Optional || !procMount.Computed || procMount.Default != nil {
					t.Fatal("proc_mount must use an API default")
				}
				for _, field := range []string{"app_armor_profile", "windows_options"} {
					object := security.Attributes[field].(schema.SingleNestedAttribute)
					if !object.Optional || object.Computed || hasReplacement(object.PlanModifiers) != options.Immutable {
						t.Fatalf("unexpected %s schema", field)
					}
				}
				readiness := container.Blocks["readiness_probe"].(schema.ListNestedBlock).NestedObject
				if _, ok := readiness.Attributes["termination_grace_period_seconds"]; ok {
					t.Fatal("readiness probes do not support a grace period")
				}
				for _, probe := range []string{"liveness_probe", "readiness_probe", "startup_probe"} {
					if _, ok := container.Blocks[probe].(schema.ListNestedBlock).NestedObject.Attributes["sleep"]; ok {
						t.Fatal("sleep is a lifecycle action, not a probe")
					}
				}
			}
			volume := object.Blocks["volume"].(schema.ListNestedBlock).NestedObject
			image := volume.Attributes["image"].(schema.SingleNestedAttribute)
			reference := image.Attributes["reference"].(schema.StringAttribute)
			if !image.Optional || image.Computed || reference.Required == options.Template || reference.Computed != options.Template || hasReplacement(image.PlanModifiers) != options.Immutable {
				t.Fatal("image source presence, reference or replacement rules do not match its owner")
			}
		})
	}
}

// An omitted legacy resources value and an explicitly empty object describe
// the same Kubernetes zero value. Real quantity edits remain child decisions.
func TestResourcesObjectPlan(t *testing.T) {
	ctx := context.Background()
	typesByName := map[string]attr.Type{"limits": types.MapType{ElemType: types.StringType}, "requests": types.MapType{ElemType: types.StringType}}
	resources := func(limits, requests types.Map) types.Object {
		return types.ObjectValueMust(typesByName, map[string]attr.Value{"limits": limits, "requests": requests})
	}
	null, unknown := types.MapNull(types.StringType), types.MapUnknown(types.StringType)
	empty := types.MapValueMust(types.StringType, map[string]attr.Value{})
	cpu := types.MapValueMust(types.StringType, map[string]attr.Value{"cpu": types.StringValue("100m")})
	absent, unresolved := types.ObjectNull(typesByName), types.ObjectUnknown(typesByName)
	for name, tc := range map[string]struct {
		state, config, plan types.Object
		replace             bool
		want                types.Object
	}{
		"null prior zero config":       {absent, resources(null, null), resources(unknown, unknown), false, resources(empty, empty)},
		"zero prior zero config":       {resources(empty, empty), resources(null, null), resources(unknown, unknown), false, resources(empty, empty)},
		"null child maps preserved":    {resources(null, null), resources(null, null), resources(unknown, unknown), false, resources(null, null)},
		"null limits preserved":        {resources(null, empty), resources(null, null), resources(unknown, unknown), false, resources(null, empty)},
		"null requests preserved":      {resources(empty, null), resources(null, null), resources(unknown, unknown), false, resources(empty, null)},
		"explicit empty limits":        {resources(null, null), resources(empty, null), resources(empty, unknown), false, resources(empty, null)},
		"explicit empty requests":      {resources(null, null), resources(null, empty), resources(unknown, empty), false, resources(null, empty)},
		"explicit empty maps":          {resources(null, null), resources(empty, empty), resources(empty, empty), false, resources(empty, empty)},
		"known maps retained":          {absent, resources(empty, null), resources(empty, unknown), false, resources(empty, empty)},
		"limits set handled by child":  {absent, resources(cpu, null), resources(cpu, unknown), false, resources(cpu, unknown)},
		"unknown configured object":    {absent, unresolved, unresolved, true, unresolved},
		"unknown map handled by child": {absent, resources(unknown, null), resources(unknown, unknown), false, resources(unknown, unknown)},
		"omitted config":               {resources(empty, empty), absent, resources(empty, empty), false, resources(empty, empty)},
		"populated prior preserved":    {resources(cpu, empty), resources(null, null), resources(cpu, unknown), false, resources(cpu, unknown)},
	} {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.ObjectRequest{StateValue: tc.state, ConfigValue: tc.config, PlanValue: tc.plan}
			req.State.Raw = tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
			req.Plan.Raw = req.State.Raw
			resp := planmodifier.ObjectResponse{PlanValue: tc.plan}
			podResourcesRequiresReplace{}.PlanModifyObject(ctx, req, &resp)
			if resp.RequiresReplace != tc.replace || !resp.PlanValue.Equal(tc.want) {
				t.Fatalf("replace = %t, plan = %s; want %t, %s", resp.RequiresReplace, resp.PlanValue, tc.replace, tc.want)
			}
			for _, create := range []bool{true, false} {
				guarded := req
				if create {
					guarded.State.Raw = tftypes.NewValue(tftypes.Object{}, nil)
				} else {
					guarded.Plan.Raw = tftypes.NewValue(tftypes.Object{}, nil)
				}
				resp := planmodifier.ObjectResponse{PlanValue: tc.plan}
				podResourcesRequiresReplace{}.PlanModifyObject(ctx, guarded, &resp)
				if resp.RequiresReplace || !resp.PlanValue.Equal(tc.plan) {
					t.Fatal("create/destroy changed by resources modifier")
				}
			}
		})
	}
}

// Core accepts a planned map equal to the configuration or the prior state,
// never a mixture, so respelled quantities are kept only all at once.
func TestQuantityMapKeepsPriorSpellingWholesale(t *testing.T) {
	quantities := func(kv ...string) types.Map {
		values := map[string]attr.Value{}
		for i := 0; i < len(kv); i += 2 {
			values[kv[i]] = types.StringValue(kv[i+1])
		}
		return types.MapValueMust(types.StringType, values)
	}
	prior := quantities("cpu", "500m", "memory", "1Gi")
	for name, tc := range map[string]struct {
		plan, want types.Map
	}{
		"all equivalent":  {quantities("cpu", "0.5", "memory", "1024Mi"), prior},
		"one changed":     {quantities("cpu", "0.5", "memory", "2Gi"), quantities("cpu", "0.5", "memory", "2Gi")},
		"key added":       {quantities("cpu", "0.5", "memory", "1Gi", "storage", "1Gi"), quantities("cpu", "0.5", "memory", "1Gi", "storage", "1Gi")},
		"key removed":     {quantities("cpu", "0.5"), quantities("cpu", "0.5")},
		"identical":       {prior, prior},
		"null configured": {types.MapNull(types.StringType), types.MapNull(types.StringType)},
	} {
		t.Run(name, func(t *testing.T) {
			resp := planmodifier.MapResponse{PlanValue: tc.plan}
			podQuantityMapPlanModifier{}.PlanModifyMap(context.Background(), planmodifier.MapRequest{StateValue: prior, PlanValue: tc.plan}, &resp)
			if !resp.PlanValue.Equal(tc.want) {
				t.Errorf("planned %s, want %s", resp.PlanValue, tc.want)
			}
		})
	}
}

// "" and null both mean "unset" for an API-defaulted string. A write keeps the
// planned "" so the result matches the plan; a read records the live value.
func TestKeepUnsetString(t *testing.T) {
	for _, tc := range []struct {
		baseline types.String
		api      string
		refresh  bool
		keep     bool
	}{
		{types.StringValue(""), "IfNotPresent", false, true},
		{types.StringValue(""), "IfNotPresent", true, false},
		{types.StringValue(""), "", false, true},
		{types.StringNull(), "", false, true},
		{types.StringNull(), "", true, true},
		{types.StringNull(), "Always", true, false},
		{types.StringValue("Always"), "IfNotPresent", false, false},
		{types.StringUnknown(), "IfNotPresent", false, false},
	} {
		if got := podKeepUnsetString(tc.baseline, tc.api, tc.refresh); got != tc.keep {
			t.Errorf("baseline %s, API %q, refresh %t: keep = %t, want %t", tc.baseline, tc.api, tc.refresh, got, tc.keep)
		}
	}
}

// Admission can set a bare Pod's priority class, so the Pod records it like
// other API-defaulted strings; a template keeps its "" default.
func TestPriorityClassNameComputed(t *testing.T) {
	for name, tc := range map[string]struct {
		options  Options
		computed bool
	}{
		"pod":        {Pod(), true},
		"deployment": {Deployment(), false},
		"job":        {Job(), false},
	} {
		b := For(tc.options)
		attribute := b.Spec.NestedObject.Attributes["priority_class_name"].(schema.StringAttribute)
		if b.computed["spec.priority_class_name"] != tc.computed || (attribute.Default == nil) != tc.computed {
			t.Errorf("%s: priority_class_name API-computed = %t, want %t", name, b.computed["spec.priority_class_name"], tc.computed)
		}
	}
}

// A bare Pod records a toleration of a built-in taint only when its baseline
// holds an equal one, since Kubernetes adds such tolerations on its own.
func TestBuiltInTolerations(t *testing.T) {
	ctx := context.Background()
	at := path.Root("spec")
	toleration := func(key string, seconds int64) corev1.Toleration {
		return corev1.Toleration{Key: key, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: &seconds}
	}
	notReady := toleration(corev1.TaintNodeNotReady, 100)
	user := corev1.Toleration{Key: "example.com/foo", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule}
	live := corev1.PodSpec{
		Containers:  []corev1.Container{{Name: "app", Image: "pause"}},
		Tolerations: []corev1.Toleration{notReady, toleration(corev1.TaintNodeUnreachable, 300), user},
	}
	// baseline flattens tolerations through a template, which records them all.
	baseline := func(tolerations ...corev1.Toleration) types.List {
		spec := *live.DeepCopy()
		spec.Tolerations = tolerations
		list, diags := For(Deployment()).FlattenSpec(ctx, spec, types.ListNull(For(Deployment()).ObjectType()), at)
		if diags.HasError() {
			t.Fatal(diags)
		}
		return list
	}
	// unknownSeconds is the configured baseline with the not-ready toleration_seconds unknown, as planned.
	unknownSeconds := func() types.List {
		list := baseline(notReady, user)
		spec := list.Elements()[0].(types.Object).Attributes()
		tolerations := spec["toleration"].(types.List).Elements()
		first := tolerations[0].(types.Object).Attributes()
		first["toleration_seconds"] = types.StringUnknown()
		tolerations[0] = types.ObjectValueMust(tolerations[0].(types.Object).AttributeTypes(ctx), first)
		spec["toleration"] = types.ListValueMust(tolerations[0].Type(ctx), tolerations)
		return types.ListValueMust(list.ElementType(ctx), []attr.Value{types.ObjectValueMust(list.Elements()[0].(types.Object).AttributeTypes(ctx), spec)})
	}()
	for name, tc := range map[string]struct {
		options  Options
		baseline types.List
		refresh  bool
		want     []string
	}{
		"configured":      {Pod(), baseline(notReady, user), false, []string{"node.kubernetes.io/not-ready=100", "example.com/foo="}},
		"other seconds":   {Pod(), baseline(toleration(corev1.TaintNodeNotReady, 200), user), false, []string{"example.com/foo="}},
		"unknown seconds": {Pod(), unknownSeconds, false, []string{"node.kubernetes.io/not-ready=100", "example.com/foo="}},
		"no baseline":     {Pod(), types.ListNull(For(Pod()).ObjectType()), false, []string{"example.com/foo="}},
		"template":        {Deployment(), types.ListNull(For(Deployment()).ObjectType()), false, []string{"node.kubernetes.io/not-ready=100", "node.kubernetes.io/unreachable=300", "example.com/foo="}},
		"refresh":         {Pod(), baseline(notReady), true, []string{"node.kubernetes.io/not-ready=100", "example.com/foo="}},
	} {
		t.Run(name, func(t *testing.T) {
			flatten := For(tc.options).FlattenSpec
			if tc.refresh {
				flatten = For(tc.options).RefreshSpec
			}
			got, diags := flatten(ctx, live, tc.baseline, at)
			if diags.HasError() {
				t.Fatal(diags)
			}
			var keys []string
			for _, element := range got.Elements()[0].(types.Object).Attributes()["toleration"].(types.List).Elements() {
				attributes := element.(types.Object).Attributes()
				keys = append(keys, attributes["key"].(types.String).ValueString()+"="+attributes["toleration_seconds"].(types.String).ValueString())
			}
			if !slices.Equal(keys, tc.want) {
				t.Errorf("tolerations = %v, want %v", keys, tc.want)
			}
		})
	}
}

// A configured block holding only zero values is kept when Kubernetes returns
// none: always after a write, and on a read only where Kubernetes cannot hold
// such a block, so removing one out of band shows as drift.
func TestZeroValueBlockReadBack(t *testing.T) {
	ctx := context.Background()
	b := For(Deployment())
	at := path.Root("spec")
	live := corev1.PodSpec{Containers: []corev1.Container{{
		Name:            "app",
		Image:           "nginx",
		SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr.To(false)},
	}}}
	baseline, diags := b.FlattenSpec(ctx, live, types.ListNull(b.ObjectType()), at)
	if diags.HasError() {
		t.Fatal(diags)
	}
	live.Containers[0].SecurityContext = nil
	for _, tc := range []struct {
		name    string
		flatten func(context.Context, corev1.PodSpec, types.List, path.Path) (types.List, diag.Diagnostics)
		kept    bool
	}{
		{"write", b.FlattenSpec, true},
		{"read", b.RefreshSpec, false},
	} {
		got, diags := tc.flatten(ctx, live, baseline, at)
		if diags.HasError() {
			t.Fatal(diags)
		}
		container := got.Elements()[0].(types.Object).Attributes()["container"].(types.List).Elements()[0]
		kept := len(container.(types.Object).Attributes()["security_context"].(types.List).Elements()) == 1
		if kept != tc.kept {
			t.Errorf("%s: container security_context kept = %t, want %t", tc.name, kept, tc.kept)
		}
	}
	for key, want := range map[string]bool{
		"spec.security_context":           true,
		"spec.dns_config":                 true,
		"spec.container.security_context": false,
		"spec.container.resources":        false,
	} {
		if b.zeroAbsent[key] != want {
			t.Errorf("%s: zero block equivalent to absent = %t, want %t", key, b.zeroAbsent[key], want)
		}
	}
}

func TestSatisfies(t *testing.T) {
	block := types.ObjectType{AttrTypes: map[string]attr.Type{"value": types.BoolType}}
	list := func(values ...attr.Value) types.List {
		elements := make([]attr.Value, len(values))
		for i, value := range values {
			elements[i] = types.ObjectValueMust(block.AttrTypes, map[string]attr.Value{"value": value})
		}
		return types.ListValueMust(block, elements)
	}
	for name, test := range map[string]struct {
		actual, planned attr.Value
		want            bool
	}{
		"equal":                  {list(types.BoolValue(false)), list(types.BoolValue(false)), true},
		"empty matches null":     {list(), types.ListNull(block), true},
		"unknown matches value":  {list(types.BoolValue(true)), list(types.BoolUnknown()), true},
		"different value":        {list(types.BoolValue(true)), list(types.BoolValue(false)), false},
		"block the plan removes": {list(types.BoolValue(false)), list(), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Satisfies(test.actual, test.planned); got != test.want {
				t.Fatalf("Satisfies = %t, want %t", got, test.want)
			}
		})
	}
}

// A write preserves planned null resources when Kubernetes reports only its
// zero value. A refresh records the API object, including empty quantity maps.
func TestAbsentResourcesWriteBack(t *testing.T) {
	ctx := context.Background()
	b := For(Job())
	at := path.Root("spec")
	live := corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "busybox"}}}
	full, diags := b.FlattenSpec(ctx, live, types.ListNull(b.ObjectType()), at)
	if diags.HasError() {
		t.Fatal(diags)
	}
	spec := full.Elements()[0].(types.Object)
	containers := spec.Attributes()["container"].(types.List)
	container := containers.Elements()[0].(types.Object)
	resources := container.Attributes()["resources"].(types.Object)
	with := func(object types.Object, name string, value attr.Value) types.Object {
		attributes := object.Attributes()
		attributes[name] = value
		return types.ObjectValueMust(object.AttributeTypes(ctx), attributes)
	}
	container = with(container, "resources", types.ObjectNull(resources.AttributeTypes(ctx)))
	spec = with(spec, "container", types.ListValueMust(containers.ElementType(ctx), []attr.Value{container}))
	baseline := types.ListValueMust(full.ElementType(ctx), []attr.Value{spec})

	limited := *live.DeepCopy()
	limited.Containers[0].Resources.Limits = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}
	for _, tc := range []struct {
		name    string
		flatten func(context.Context, corev1.PodSpec, types.List, path.Path) (types.List, diag.Diagnostics)
		live    corev1.PodSpec
		want    bool
	}{
		{"write", b.FlattenSpec, live, true},
		{"read", b.RefreshSpec, live, false},
		{"write with limits", b.FlattenSpec, limited, false},
	} {
		got, diags := tc.flatten(ctx, tc.live, baseline, at)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if Satisfies(got, baseline) != tc.want {
			t.Errorf("%s: satisfies planned null resources = %t, want %t", tc.name, !tc.want, tc.want)
		}
	}
	for key, want := range map[string]bool{
		"spec.container.resources":        false,
		"spec.init_container.resources":   false,
		"spec.security_context":           false,
		"spec.container.security_context": false,
	} {
		if b.absentZero[key] != want {
			t.Errorf("%s: absent block held as zero = %t, want %t", key, b.absentZero[key], want)
		}
	}
}

// Adding a pod-spec element replaces a workload only when it holds a value that
// forces replacement for that owner. As in SDKv2, an unknown value, such as a
// dynamic block over a value known only after apply, replaces only when the
// unknown node is itself ForceNew.
func TestAddedElementReplacement(t *testing.T) {
	ctx := context.Background()
	object := func(typ attr.Type, set map[string]attr.Value) types.Object {
		t := typ.(types.ObjectType)
		values := map[string]attr.Value{}
		for name, typ := range t.AttrTypes {
			if v, ok := set[name]; ok {
				values[name] = v
				continue
			}
			values[name], _ = typ.ValueFromTerraform(ctx, tftypes.NewValue(typ.TerraformType(ctx), nil))
		}
		return types.ObjectValueMust(t.AttrTypes, values)
	}
	elem := func(parent attr.Type, name string) attr.Type {
		return parent.(types.ObjectType).AttrTypes[name].(types.ListType).ElemType
	}
	one := func(typ attr.Type, set map[string]attr.Value) types.List {
		return types.ListValueMust(typ, []attr.Value{object(typ, set)})
	}
	volume := func(b builder) schema.NestedBlockObject { return b.podVolumeObject() }
	affinity := func(b builder) schema.NestedBlockObject { return b.podAffinityObject() }
	// nodeTerms builds node_affinity.required_during_scheduling_ignored_during_execution.
	nodeTerms := func(a attr.Type, terms func(term attr.Type) types.List) map[string]attr.Value {
		node := elem(a, "node_affinity")
		required := elem(node, "required_during_scheduling_ignored_during_execution")
		return map[string]attr.Value{"node_affinity": one(node, map[string]attr.Value{
			"required_during_scheduling_ignored_during_execution": one(required, map[string]attr.Value{
				"node_selector_term": terms(elem(required, "node_selector_term")),
			}),
		})}
	}
	for name, tc := range map[string]struct {
		options Options
		object  func(builder) schema.NestedBlockObject
		element func(typ attr.Type) map[string]attr.Value
		replace bool
	}{
		"config_map with unknown items": {DaemonSet(), volume, func(v attr.Type) map[string]attr.Value {
			cm := elem(v, "config_map")
			return map[string]attr.Value{"name": types.StringValue("v"), "config_map": one(cm, map[string]attr.Value{
				"name": types.StringValue("cm"), "items": types.ListUnknown(elem(cm, "items")),
			})}
		}, false},
		"unknown azure_file": {DaemonSet(), volume, func(v attr.Type) map[string]attr.Value {
			return map[string]attr.Value{"name": types.StringValue("v"), "azure_file": types.ListUnknown(elem(v, "azure_file"))}
		}, false},
		"unknown secret_namespace": {DaemonSet(), volume, func(v attr.Type) map[string]attr.Value {
			return map[string]attr.Value{"name": types.StringValue("v"), "azure_file": one(elem(v, "azure_file"), map[string]attr.Value{
				"secret_name": types.StringValue("s"), "share_name": types.StringValue("s"), "secret_namespace": types.StringUnknown(),
			})}
		}, false},
		"unknown empty_dir on a template": {DaemonSet(), volume, func(v attr.Type) map[string]attr.Value {
			return map[string]attr.Value{"name": types.StringValue("v"), "empty_dir": types.ListUnknown(elem(v, "empty_dir"))}
		}, false},
		"image volume on a Pod": {Pod(), volume, func(v attr.Type) map[string]attr.Value {
			image := v.(types.ObjectType).AttrTypes["image"]
			return map[string]attr.Value{"name": types.StringValue("v"), "image": object(image, map[string]attr.Value{"reference": types.StringValue("example.com/data:v1")})}
		}, true},
		"image volume on a template": {Deployment(), volume, func(v attr.Type) map[string]attr.Value {
			image := v.(types.ObjectType).AttrTypes["image"]
			return map[string]attr.Value{"name": types.StringValue("v"), "image": object(image, map[string]attr.Value{"reference": types.StringValue("example.com/data:v1")})}
		}, false},
		"unknown node_selector_term": {Deployment(), affinity, func(a attr.Type) map[string]attr.Value {
			return nodeTerms(a, types.ListUnknown)
		}, false},
		"unknown match_fields": {Deployment(), affinity, func(a attr.Type) map[string]attr.Value {
			return nodeTerms(a, func(term attr.Type) types.List {
				return one(term, map[string]attr.Value{"match_fields": types.ListUnknown(elem(term, "match_fields"))})
			})
		}, false},
		"known match_expressions": {Deployment(), affinity, func(a attr.Type) map[string]attr.Value {
			return nodeTerms(a, func(term attr.Type) types.List {
				expression := elem(term, "match_expressions")
				return one(term, map[string]attr.Value{"match_expressions": one(expression, map[string]attr.Value{
					"key": types.StringValue("k"), "operator": types.StringValue("Exists"),
				})})
			})
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			parent := tc.object(builder{o: tc.options})
			typ := parent.Type()
			req := planmodifier.ListRequest{
				StateValue: types.ListValueMust(typ, nil),
				PlanValue:  types.ListValueMust(typ, []attr.Value{object(typ, tc.element(typ))}),
			}
			req.State.Raw = tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
			req.Plan.Raw = req.State.Raw
			var resp planmodifier.ListResponse
			podListInheritedRequiresReplace{object: parent}.PlanModifyList(ctx, req, &resp)
			if resp.RequiresReplace != tc.replace {
				t.Errorf("replace = %t, want %t", resp.RequiresReplace, tc.replace)
			}
			req.StateValue, req.PlanValue = req.PlanValue, req.StateValue
			resp = planmodifier.ListResponse{}
			podListInheritedRequiresReplace{object: parent}.PlanModifyList(ctx, req, &resp)
			if resp.RequiresReplace != tc.replace {
				t.Errorf("removal replace = %t, want %t", resp.RequiresReplace, tc.replace)
			}
		})
	}
}

// As in SDKv2, a replacing collection that is unknown until apply replaces.
func TestCollectionSizeReplacement(t *testing.T) {
	element := types.ObjectType{AttrTypes: map[string]attr.Type{"key": types.StringType}}
	list := func(n int) types.List {
		elements := make([]attr.Value, n)
		for i := range elements {
			elements[i] = types.ObjectValueMust(element.AttrTypes, map[string]attr.Value{"key": types.StringValue("k")})
		}
		return types.ListValueMust(element, elements)
	}
	for name, tc := range map[string]struct {
		state, plan types.List
		replace     bool
	}{
		"same size":     {list(1), list(1), false},
		"added":         {list(0), list(1), true},
		"removed":       {list(1), types.ListNull(element), true},
		"unknown":       {list(1), types.ListUnknown(element), true},
		"unknown prior": {types.ListUnknown(element), list(1), false},
	} {
		t.Run(name, func(t *testing.T) {
			req := planmodifier.ListRequest{StateValue: tc.state, PlanValue: tc.plan}
			req.State.Raw = tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
			req.Plan.Raw = req.State.Raw
			var resp planmodifier.ListResponse
			podListStructureRequiresReplace{}.PlanModifyList(context.Background(), req, &resp)
			if resp.RequiresReplace != tc.replace {
				t.Errorf("replace = %t, want %t", resp.RequiresReplace, tc.replace)
			}
		})
	}
}

// Strings Kubernetes stores as numbers keep their configured spelling.
func TestNumberSpellingPaths(t *testing.T) {
	b := For(Pod())
	for _, key := range []string{
		"spec.security_context.run_as_user",
		"spec.container.security_context.run_as_group",
		"spec.toleration.toleration_seconds",
		"spec.container.liveness_probe.http_get.port",
		"spec.volume.secret.default_mode",
		"spec.volume.config_map.items.mode",
	} {
		if b.spelling[key] == nil {
			t.Errorf("%s: spelling not kept", key)
		}
	}
	if b.spelling["spec.container.image"] != nil {
		t.Error("spec.container.image: spelling kept")
	}
}

// As in SDKv2, a pod security_context holding only zero values is sent with
// runAsNonRoot = false when its configuration sets a bool or a nested block.
// Without a configuration it is unset, as plan predictions compare it.
func TestZeroSecurityContextPayload(t *testing.T) {
	ctx := context.Background()
	b := For(Pod())
	at := path.Root("spec")
	// block is one element of typ with every attribute null except set; a nil
	// value in set stands for one such element of a nested block.
	var block func(typ attr.Type, set map[string]attr.Value) types.List
	block = func(typ attr.Type, set map[string]attr.Value) types.List {
		object := typ.(types.ObjectType)
		values := map[string]attr.Value{}
		for name, child := range object.AttrTypes {
			values[name], _ = child.ValueFromTerraform(ctx, tftypes.NewValue(child.TerraformType(ctx), nil))
			if value, ok := set[name]; ok && value == nil {
				values[name] = block(child.(types.ListType).ElemType, nil)
			} else if ok {
				values[name] = value
			}
		}
		return types.ListValueMust(object, []attr.Value{types.ObjectValueMust(object.AttrTypes, values)})
	}
	zero := corev1.PodSecurityContext{RunAsNonRoot: ptr.To(false)}
	noGroups := types.SetValueMust(types.Int64Type, nil)
	for _, tc := range []struct {
		name   string
		live   corev1.PodSecurityContext
		config map[string]attr.Value // nil: no configuration
		want   *bool
	}{
		{"empty block", zero, map[string]attr.Value{}, nil},
		{"empty supplemental groups", zero, map[string]attr.Value{"supplemental_groups": noGroups}, nil},
		{"empty run_as_user", zero, map[string]attr.Value{"run_as_user": types.StringValue("")}, nil},
		{"run_as_non_root false", zero, map[string]attr.Value{"run_as_non_root": types.BoolValue(false)}, ptr.To(false)},
		{"false with empty groups", zero, map[string]attr.Value{"run_as_non_root": types.BoolValue(false), "supplemental_groups": noGroups}, ptr.To(false)},
		{"empty se_linux_options", zero, map[string]attr.Value{"se_linux_options": nil}, ptr.To(false)},
		{"run_as_non_root true", corev1.PodSecurityContext{RunAsNonRoot: ptr.To(true)}, map[string]attr.Value{"run_as_non_root": types.BoolValue(true)}, ptr.To(true)},
		{"run_as_user set", corev1.PodSecurityContext{RunAsUser: ptr.To(int64(1000))}, map[string]attr.Value{"run_as_user": types.StringValue("1000")}, ptr.To(false)},
		{"no configuration", zero, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "pause"}}, SecurityContext: &tc.live}
			plan, diags := b.FlattenSpec(ctx, live, types.ListNull(b.ObjectType()), at)
			if diags.HasError() {
				t.Fatal(diags)
			}
			var config *tfsdk.Config
			if tc.config != nil {
				spec := plan.Elements()[0].(types.Object)
				attributes := spec.Attributes()
				attributes["security_context"] = block(attributes["security_context"].(types.List).ElementType(ctx), tc.config)
				configured := types.ListValueMust(plan.ElementType(ctx), []attr.Value{types.ObjectValueMust(spec.AttributeTypes(ctx), attributes)})
				raw, err := types.ObjectValueMust(map[string]attr.Type{"spec": plan.Type(ctx)}, map[string]attr.Value{"spec": configured}).ToTerraformValue(ctx)
				if err != nil {
					t.Fatal(err)
				}
				config = &tfsdk.Config{Schema: schema.Schema{Blocks: map[string]schema.Block{"spec": b.Spec}}, Raw: raw}
			}
			got, diags := b.ExpandSpec(ctx, plan, config, at)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if !reflect.DeepEqual(got.SecurityContext.RunAsNonRoot, tc.want) {
				t.Errorf("runAsNonRoot = %v, want %v", got.SecurityContext.RunAsNonRoot, tc.want)
			}
		})
	}
}

func TestSDKPodSpecResourcesAdapter(t *testing.T) {
	container := map[string]interface{}{"name": "app", "resources": map[string]interface{}{"limits": map[string]interface{}{"cpu": "500m"}, "requests": map[string]interface{}{}}}
	spec := []interface{}{map[string]interface{}{"container": []interface{}{container}, "init_container": []interface{}{container}}}
	before, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	expanded, err := expandSDKPodSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Containers[0].Resources.Limits.Cpu().String() != "500m" || expanded.InitContainers[0].Resources.Limits.Cpu().String() != "500m" {
		t.Fatal("resources omitted by SDK adapter")
	}
	after, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("adapter mutated caller input")
	}
	flat, err := flattenSDKPodSpec(*expanded)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"container", "init_container"} {
		got := flat[0].(map[string]interface{})[kind].([]interface{})[0].(map[string]interface{})["resources"]
		if _, ok := got.(map[string]interface{}); !ok {
			t.Fatalf("%s.resources remains %T", kind, got)
		}
	}
}

func TestAppArmorProfileValidation(t *testing.T) {
	ctx := context.Background()
	a := builder{o: Pod()}.podAppArmorAttribute()
	for _, tc := range []struct {
		typ     string
		profile types.String
		invalid bool
	}{
		{"Localhost", types.StringValue("example"), false},
		{"Localhost", types.StringNull(), true},
		{"RuntimeDefault", types.StringNull(), false},
		{"RuntimeDefault", types.StringValue("example"), true},
		{"Unconfined", types.StringValue("example"), true},
	} {
		value := types.ObjectValueMust(map[string]attr.Type{"type": types.StringType, "localhost_profile": types.StringType}, map[string]attr.Value{"type": types.StringValue(tc.typ), "localhost_profile": tc.profile})
		var response validator.ObjectResponse
		for _, v := range a.Validators {
			v.ValidateObject(ctx, validator.ObjectRequest{ConfigValue: value, Path: path.Root("app_armor_profile")}, &response)
		}
		if response.Diagnostics.HasError() != tc.invalid {
			t.Fatalf("%s/%s: %v", tc.typ, tc.profile, response.Diagnostics)
		}
	}
}

// Kubernetes accepts a single dot, a trailing dot and underscores in DNS search paths.
func TestDNSSearchRule(t *testing.T) {
	for search, valid := range map[string]bool{
		"example.com": true, ".": true, "example.com.": true, "_tcp.example.com": true,
		"": false, "Example.com": false, "bad..name": false,
	} {
		var resp validator.StringResponse
		podStringRule("dns-search").ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue(search)}, &resp)
		if got := !resp.Diagnostics.HasError(); got != valid {
			t.Errorf("%q valid = %t, want %t", search, got, valid)
		}
	}
}

// Kubernetes accepts hostnameOverride only as a DNS subdomain of at most 64
// characters, off the host network and without setHostnameAsFQDN.
func TestHostnameOverrideValidation(t *testing.T) {
	ctx := context.Background()
	b := For(Deployment())
	s := schema.Schema{Blocks: map[string]schema.Block{"spec": b.Spec}}
	at := path.Root("spec").AtListIndex(0).AtName("hostname_override")
	for raw, valid := range map[string]bool{
		`"override.example","host_network":false,"set_hostname_as_fqdn":false`: true,
		`"override","host_network":true`:                                       false,
		`"override","set_hostname_as_fqdn":true`:                               false,
		`"Override"`:                                                           false,
		`"` + strings.Repeat("a", 63) + `.b"`:                                  false,
	} {
		config, err := (&tfprotov6.RawState{JSON: []byte(`{"spec":[{"hostname_override":` + raw + `}]}`)}).Unmarshal(s.Type().TerraformType(ctx))
		if err != nil {
			t.Fatal(err)
		}
		req := validator.StringRequest{Path: at, Config: tfsdk.Config{Schema: s, Raw: config}}
		var resp validator.StringResponse
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, at, &req.ConfigValue)...)
		for _, v := range b.Spec.NestedObject.Attributes["hostname_override"].(schema.StringAttribute).Validators {
			v.ValidateString(ctx, req, &resp)
		}
		if got := !resp.Diagnostics.HasError(); got != valid {
			t.Errorf("%s valid = %t, want %t: %v", raw, got, valid, resp.Diagnostics)
		}
	}
}
