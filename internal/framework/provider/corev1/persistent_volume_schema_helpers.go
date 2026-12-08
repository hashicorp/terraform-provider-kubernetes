// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/ptr"
)

// The persistent volume and claim schemas keep the SDKv2 state values: an
// optional scalar holds its SDKv2 default or zero value when omitted, and an
// omitted map or set keeps the empty value SDKv2 may have stored.

func pvRequiredString(description string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{Description: description, Required: true, Validators: validators}
}

func pvString(description, fallback string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Description: description,
		Optional:    true,
		Computed:    true,
		Default:     stringdefault.StaticString(fallback),
		Validators:  validators,
	}
}

// pvAssignedString is an optional string that Kubernetes fills in when it is
// omitted or empty.
func pvAssignedString(description string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Description:   description,
		Optional:      true,
		Computed:      true,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), common.EmptyStringKeepsState{}},
		Validators:    validators,
	}
}

// pvReplaceOnChange replaces the object when the string changes. Null and ""
// both mean unset, as in SDKv2, so one never replaces the other.
func pvReplaceOnChange(a schema.StringAttribute, object string) schema.StringAttribute {
	const description = "Replaces the object when the value changes. An empty string and null both mean unset."
	a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			if req.PlanValue.IsUnknown() {
				warnUnknownImmutable(&resp.Diagnostics, req.Path, object)
				return
			}
			resp.RequiresReplace = req.PlanValue.ValueString() != req.StateValue.ValueString()
		}, description, description))
	return a
}

// pvMetadata applies the rule for unknown values to the name, the namespace
// and generate_name of a metadata block, which replace the object as well.
func pvMetadata(block schema.ListNestedBlock, object string) schema.ListNestedBlock {
	for _, name := range []string{"name", "namespace", "generate_name"} {
		a, ok := block.NestedObject.Attributes[name].(schema.StringAttribute)
		if !ok {
			continue
		}
		a.PlanModifiers = nil
		if a.Computed {
			a.PlanModifiers = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
		}
		block.NestedObject.Attributes[name] = pvReplaceOnChange(a, object)
	}
	return block
}

// warnUnknownImmutable reports an argument Kubernetes does not let change
// whose planned value is not known yet. A volume or claim is never replaced
// for a value that may turn out unchanged: Terraform then refuses an apply
// that would need the replacement, and the next plan shows it.
func warnUnknownImmutable(diags *diag.Diagnostics, at path.Path, object string) {
	diags.AddAttributeWarning(at, "Value is not known until apply",
		"Kubernetes does not allow changing this argument of an existing "+object+". If the value turns out different, the apply fails without changing the "+object+", and the next plan replaces it.")
}

func pvBool(description string, fallback bool) schema.BoolAttribute {
	return schema.BoolAttribute{Description: description, Optional: true, Computed: true, Default: booldefault.StaticBool(fallback)}
}

func pvRequiredInt(description string) schema.Int64Attribute {
	return schema.Int64Attribute{Description: description, Required: true}
}

func pvInt(description string, fallback int64) schema.Int64Attribute {
	return schema.Int64Attribute{Description: description, Optional: true, Computed: true, Default: int64default.StaticInt64(fallback)}
}

func pvMap(description string, modifiers ...planmodifier.Map) schema.MapAttribute {
	return schema.MapAttribute{
		Description:   description,
		Optional:      true,
		Computed:      true,
		ElementType:   types.StringType,
		Default:       mapdefault.StaticValue(types.MapNull(types.StringType)),
		PlanModifiers: append(modifiers, common.EmptyMapCompatibility{}),
	}
}

func pvRequiredSet(description string, validators ...validator.Set) schema.SetAttribute {
	return schema.SetAttribute{Description: description, Required: true, ElementType: types.StringType, Validators: validators}
}

func pvSet(description string) schema.SetAttribute {
	return schema.SetAttribute{
		Description:   description,
		Optional:      true,
		Computed:      true,
		ElementType:   types.StringType,
		Default:       setdefault.StaticValue(types.SetNull(types.StringType)),
		PlanModifiers: []planmodifier.Set{common.EmptySetCompatibility{}},
	}
}

// pvBlock mirrors an SDKv2 list block; maximum 0 means unbounded. The
// description states the cardinality, which a Framework block schema cannot.
func pvBlock(description string, required bool, maximum int, object schema.NestedBlockObject) schema.ListNestedBlock {
	block := schema.ListNestedBlock{NestedObject: object}
	hint := ""
	if required {
		block.Validators = append(block.Validators, listvalidator.IsRequired(), listvalidator.SizeAtLeast(1))
		hint = "At least 1 item(s) are required."
	}
	if maximum > 0 {
		block.Validators = append(block.Validators, listvalidator.SizeAtMost(maximum))
		hint = fmt.Sprintf("At most %d item(s) are allowed.", maximum)
		if required && maximum == 1 {
			hint = "Exactly 1 item(s) are allowed."
		}
	}
	block.Description = strings.TrimSpace(description + " " + hint)
	return block
}

// attributesClassDropped reports a planned volume_attributes_class_name that
// Kubernetes did not keep, as happens without the VolumeAttributesClass feature;
// the next plan would otherwise show the same change again.
func attributesClassDropped(planned, actual *string, object string) error {
	if planned == nil || *planned == "" || ptr.Deref(actual, "") == *planned {
		return nil
	}
	return fmt.Errorf("Kubernetes did not keep volume_attributes_class_name %q of the %s. It requires Kubernetes 1.34 or later, or the VolumeAttributesClass feature gate on Kubernetes 1.29 to 1.33.", *planned, object)
}

// claimSpecDropped reports a data source or volume attributes class of the
// claim that Kubernetes did not keep as requested.
func claimSpecDropped(expected, actual *corev1.PersistentVolumeClaimSpec) error {
	if !sameTypedReference(expected.DataSource, actual.DataSource) || expected.DataSourceRef != nil && !apiequality.Semantic.DeepEqual(expected.DataSourceRef, actual.DataSourceRef) {
		return fmt.Errorf("Kubernetes did not keep the data source of the %s as requested, so its volume would not hold the expected data. Check that the API server supports the data source and that admission policies do not change it.", claimObject)
	}
	return attributesClassDropped(expected.VolumeAttributesClassName, actual.VolumeAttributesClassName, claimObject)
}

func sameTypedReference(expected, actual *corev1.TypedLocalObjectReference) bool {
	return expected == nil || apiequality.Semantic.DeepEqual(expected, actual)
}

// sameNamePreview repeats a dry-run create that failed only because the object
// to be replaced holds its name, under a generated name, so that the response
// shows what Kubernetes would keep of the new object.
func sameNamePreview(err error, renamed bool, retry func(generateName string) error) error {
	if !apierrors.IsAlreadyExists(err) || renamed {
		return err
	}
	return retry("tf-preflight-")
}
