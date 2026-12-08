// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type backendTLSPolicyModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *backendTLSPolicySpec            `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type backendTLSPolicyDataModel struct {
	ID       types.String                    `tfsdk:"id"`
	Metadata []common.NamespacedMetadataBase `tfsdk:"metadata"`
	Spec     *backendTLSPolicySpec           `tfsdk:"spec"`
	Status   types.Object                    `tfsdk:"status"`
}

type backendTLSPolicySpec struct {
	TargetRefs types.List   `tfsdk:"target_refs"`
	Validation types.Object `tfsdk:"validation"`
	Options    types.Map    `tfsdk:"options"`
}

type backendTLSPolicyTargetRef struct {
	Group       types.String `tfsdk:"group"`
	Kind        types.String `tfsdk:"kind"`
	Name        types.String `tfsdk:"name"`
	SectionName types.String `tfsdk:"section_name"`
}

type backendTLSPolicyValidation struct {
	CACertificateRefs       types.List   `tfsdk:"ca_certificate_refs"`
	WellKnownCACertificates types.String `tfsdk:"well_known_ca_certificates"`
	Hostname                types.String `tfsdk:"hostname"`
	SubjectAltNames         types.List   `tfsdk:"subject_alt_names"`
}

type backendTLSPolicyCAReference struct {
	Group types.String `tfsdk:"group"`
	Kind  types.String `tfsdk:"kind"`
	Name  types.String `tfsdk:"name"`
}

type backendTLSPolicySubjectAltName struct {
	Type     types.String `tfsdk:"type"`
	Hostname types.String `tfsdk:"hostname"`
	URI      types.String `tfsdk:"uri"`
}

type backendTLSPolicyAncestorStatus struct {
	AncestorRef    types.Object `tfsdk:"ancestor_ref"`
	ControllerName types.String `tfsdk:"controller_name"`
	Conditions     types.List   `tfsdk:"conditions"`
}

type backendTLSPolicyStatus struct {
	Ancestors types.List `tfsdk:"ancestors"`
}

func (s backendTLSPolicySpec) expand(ctx context.Context) (gatewayv1.BackendTLSPolicySpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, backendTLSPolicySpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.BackendTLSPolicySpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown BackendTLSPolicy specification", "BackendTLSPolicy expansion requires a fully known specification.")
		return gatewayv1.BackendTLSPolicySpec{}, diags
	}

	var out gatewayv1.BackendTLSPolicySpec
	var targetRefs []backendTLSPolicyTargetRef
	diags.Append(s.TargetRefs.ElementsAs(ctx, &targetRefs, false)...)
	if diags.HasError() {
		return gatewayv1.BackendTLSPolicySpec{}, diags
	}
	out.TargetRefs = make([]gatewayv1.LocalPolicyTargetReferenceWithSectionName, 0, len(targetRefs))
	for _, ref := range targetRefs {
		target := gatewayv1.LocalPolicyTargetReferenceWithSectionName{
			LocalPolicyTargetReference: gatewayv1.LocalPolicyTargetReference{
				Group: gatewayv1.Group(ref.Group.ValueString()),
				Kind:  gatewayv1.Kind(ref.Kind.ValueString()),
				Name:  gatewayv1.ObjectName(ref.Name.ValueString()),
			},
		}
		if !ref.SectionName.IsNull() {
			sectionName := gatewayv1.SectionName(ref.SectionName.ValueString())
			target.SectionName = &sectionName
		}
		out.TargetRefs = append(out.TargetRefs, target)
	}

	var validation backendTLSPolicyValidation
	if !gatewayDecode(ctx, s.Validation, &validation, &diags) {
		return gatewayv1.BackendTLSPolicySpec{}, diags
	}
	out.Validation, diags = validation.expand(ctx)
	if diags.HasError() {
		return gatewayv1.BackendTLSPolicySpec{}, diags
	}

	if !s.Options.IsNull() {
		var options map[string]string
		diags.Append(s.Options.ElementsAs(ctx, &options, false)...)
		if diags.HasError() {
			return gatewayv1.BackendTLSPolicySpec{}, diags
		}
		out.Options = make(map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue, len(options))
		for key, option := range options {
			out.Options[gatewayv1.AnnotationKey(key)] = gatewayv1.AnnotationValue(option)
		}
	}

	return out, diags
}

func (v backendTLSPolicyValidation) expand(ctx context.Context) (gatewayv1.BackendTLSPolicyValidation, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := gatewayv1.BackendTLSPolicyValidation{Hostname: gatewayv1.PreciseHostname(v.Hostname.ValueString())}

	if !v.CACertificateRefs.IsNull() {
		var refs []backendTLSPolicyCAReference
		diags.Append(v.CACertificateRefs.ElementsAs(ctx, &refs, false)...)
		if diags.HasError() {
			return gatewayv1.BackendTLSPolicyValidation{}, diags
		}
		out.CACertificateRefs = make([]gatewayv1.LocalObjectReference, 0, len(refs))
		for _, ref := range refs {
			out.CACertificateRefs = append(out.CACertificateRefs, gatewayv1.LocalObjectReference{
				Group: gatewayv1.Group(ref.Group.ValueString()),
				Kind:  gatewayv1.Kind(ref.Kind.ValueString()),
				Name:  gatewayv1.ObjectName(ref.Name.ValueString()),
			})
		}
	}
	if !v.WellKnownCACertificates.IsNull() {
		wellKnown := gatewayv1.WellKnownCACertificatesType(v.WellKnownCACertificates.ValueString())
		out.WellKnownCACertificates = &wellKnown
	}
	if !v.SubjectAltNames.IsNull() {
		var names []backendTLSPolicySubjectAltName
		diags.Append(v.SubjectAltNames.ElementsAs(ctx, &names, false)...)
		if diags.HasError() {
			return gatewayv1.BackendTLSPolicyValidation{}, diags
		}
		out.SubjectAltNames = make([]gatewayv1.SubjectAltName, 0, len(names))
		for _, name := range names {
			out.SubjectAltNames = append(out.SubjectAltNames, gatewayv1.SubjectAltName{
				Type:     gatewayv1.SubjectAltNameType(name.Type.ValueString()),
				Hostname: gatewayv1.Hostname(name.Hostname.ValueString()),
				URI:      gatewayv1.AbsoluteURI(name.URI.ValueString()),
			})
		}
	}

	return out, diags
}

func flattenBackendTLSPolicySpec(ctx context.Context, spec gatewayv1.BackendTLSPolicySpec, prior *backendTLSPolicySpec) (backendTLSPolicySpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(backendTLSPolicySpecTypes())
	if prior != nil {
		priorValue = gatewayObject(ctx, backendTLSPolicySpecTypes(), *prior, &diags)
	}

	targetRefs := make([]backendTLSPolicyTargetRef, 0, len(spec.TargetRefs))
	for _, ref := range spec.TargetRefs {
		target := backendTLSPolicyTargetRef{
			Group: types.StringValue(string(ref.Group)), Kind: types.StringValue(string(ref.Kind)), Name: types.StringValue(string(ref.Name)),
			SectionName: types.StringNull(),
		}
		if ref.SectionName != nil {
			target.SectionName = types.StringValue(string(*ref.SectionName))
		}
		targetRefs = append(targetRefs, target)
	}

	specTypes := backendTLSPolicySpecTypes()
	validationTypes := specTypes["validation"].(types.ObjectType).AttrTypes
	validationPrior := gatewayPriorObject(priorValue, "validation", validationTypes)
	caRefType := types.ObjectType{AttrTypes: backendTLSPolicyCAReferenceTypes()}
	caRefsPrior := gatewayPriorList(validationPrior, "ca_certificate_refs", caRefType)
	caRefs := make([]backendTLSPolicyCAReference, 0, len(spec.Validation.CACertificateRefs))
	for _, ref := range spec.Validation.CACertificateRefs {
		caRefs = append(caRefs, backendTLSPolicyCAReference{
			Group: types.StringValue(string(ref.Group)), Kind: types.StringValue(string(ref.Kind)), Name: types.StringValue(string(ref.Name)),
		})
	}

	wellKnown := types.StringNull()
	if spec.Validation.WellKnownCACertificates != nil {
		wellKnown = types.StringValue(string(*spec.Validation.WellKnownCACertificates))
	}
	subjectAltNamesPrior := gatewayPriorList(validationPrior, "subject_alt_names", types.ObjectType{AttrTypes: backendTLSPolicySubjectAltNameTypes()})
	subjectAltNames := make([]backendTLSPolicySubjectAltName, 0, len(spec.Validation.SubjectAltNames))
	for _, name := range spec.Validation.SubjectAltNames {
		subjectAltName := backendTLSPolicySubjectAltName{
			Type: types.StringValue(string(name.Type)), Hostname: types.StringNull(), URI: types.StringNull(),
		}
		if name.Hostname != "" {
			subjectAltName.Hostname = types.StringValue(string(name.Hostname))
		}
		if name.URI != "" {
			subjectAltName.URI = types.StringValue(string(name.URI))
		}
		subjectAltNames = append(subjectAltNames, subjectAltName)
	}

	validation := backendTLSPolicyValidation{
		CACertificateRefs:       gatewayPreserveEmptyList(gatewayObjects(ctx, backendTLSPolicyCAReferenceTypes(), caRefs, &diags), caRefsPrior),
		WellKnownCACertificates: wellKnown,
		Hostname:                types.StringValue(string(spec.Validation.Hostname)),
		SubjectAltNames:         gatewayPreserveEmptyList(gatewayObjects(ctx, backendTLSPolicySubjectAltNameTypes(), subjectAltNames, &diags), subjectAltNamesPrior),
	}
	validationValue := gatewayObject(ctx, validationTypes, validation, &diags)

	options := make(map[string]string, len(spec.Options))
	for key, option := range spec.Options {
		options[string(key)] = string(option)
	}

	return backendTLSPolicySpec{
		TargetRefs: gatewayObjects(ctx, backendTLSPolicyTargetRefTypes(), targetRefs, &diags),
		Validation: validationValue,
		Options:    gatewayMap(ctx, options, gatewayPriorAttribute(priorValue, "options"), &diags),
	}, diags
}

func backendTLSPolicyTargetRefTypes() map[string]attr.Type {
	return backendTLSPolicySpecTypes()["target_refs"].(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

func backendTLSPolicyCAReferenceTypes() map[string]attr.Type {
	validationTypes := backendTLSPolicySpecTypes()["validation"].(types.ObjectType).AttrTypes
	return validationTypes["ca_certificate_refs"].(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

func backendTLSPolicySubjectAltNameTypes() map[string]attr.Type {
	validationTypes := backendTLSPolicySpecTypes()["validation"].(types.ObjectType).AttrTypes
	return validationTypes["subject_alt_names"].(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

func flattenBackendTLSPolicyStatus(ctx context.Context, status gatewayv1.PolicyStatus) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	ancestors := make([]backendTLSPolicyAncestorStatus, 0, len(status.Ancestors))
	for _, ancestor := range status.Ancestors {
		ancestorRef := gatewayObject(ctx, gatewayRouteParentRefTypes, flattenGatewayRouteParentRef(ancestor.AncestorRef), &diags)
		flattenedStatus, statusDiags := flattenStatus(ctx, gatewayv1.GatewayClassStatus{Conditions: ancestor.Conditions})
		diags.Append(statusDiags...)
		if statusDiags.HasError() {
			continue
		}
		conditions, ok := flattenedStatus.Attributes()["conditions"].(types.List)
		if !ok {
			diags.AddError("Error flattening BackendTLSPolicy status", "The shared status flattener did not return conditions.")
			continue
		}
		ancestors = append(ancestors, backendTLSPolicyAncestorStatus{
			AncestorRef: ancestorRef, ControllerName: types.StringValue(string(ancestor.ControllerName)), Conditions: conditions,
		})
	}
	return gatewayObject(ctx, backendTLSPolicyStatusTypes, backendTLSPolicyStatus{
		Ancestors: gatewayObjects(ctx, backendTLSPolicyAncestorStatusTypes, ancestors, &diags),
	}, &diags), diags
}

func validateBackendTLSPolicySpec(ctx context.Context, spec backendTLSPolicySpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateBackendTLSPolicyTargetRefs(ctx, spec.TargetRefs, &diags)
	// gatewayDecode reports failure when its diagnostics hold any error, so decode
	// with separate diagnostics; otherwise a target_refs error would hide these checks.
	var decodeDiags diag.Diagnostics
	var validation backendTLSPolicyValidation
	if gatewayDecode(ctx, spec.Validation, &validation, &decodeDiags) {
		validateBackendTLSPolicyValidation(validation, &diags)
		validateBackendTLSPolicySubjectAltNames(ctx, validation.SubjectAltNames, &diags)
	}
	diags.Append(decodeDiags...)
	return diags
}

func validateBackendTLSPolicyTargetRefs(ctx context.Context, values types.List, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	refs := make([]backendTLSPolicyTargetRef, 0, len(values.Elements()))
	for _, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var ref backendTLSPolicyTargetRef
		refDiags := object.As(ctx, &ref, basetypes.ObjectAsOptions{})
		diags.Append(refDiags...)
		if refDiags.HasError() {
			continue
		}
		if ref.Group.IsUnknown() || ref.Kind.IsUnknown() || ref.Name.IsUnknown() || ref.SectionName.IsUnknown() ||
			ref.Group.IsNull() || ref.Kind.IsNull() || ref.Name.IsNull() {
			continue
		}
		refs = append(refs, ref)
	}

	targetsMatch := func(left, right backendTLSPolicyTargetRef) bool {
		return left.Group.ValueString() == right.Group.ValueString() &&
			left.Kind.ValueString() == right.Kind.ValueString() && left.Name.ValueString() == right.Name.ValueString()
	}
	section := func(ref backendTLSPolicyTargetRef) (bool, string) {
		if ref.SectionName.IsNull() || ref.SectionName.ValueString() == "" {
			return false, ""
		}
		return true, ref.SectionName.ValueString()
	}
	sectionsMatch := func(left, right backendTLSPolicyTargetRef) bool {
		leftSet, leftValue := section(left)
		rightSet, rightValue := section(right)
		return leftSet == rightSet && (!leftSet || leftValue == rightValue)
	}

	invalidConsistency, invalidUniqueness := false, false
	for leftIndex := range refs {
		for rightIndex := leftIndex + 1; rightIndex < len(refs); rightIndex++ {
			if !targetsMatch(refs[leftIndex], refs[rightIndex]) {
				continue
			}
			leftSet, _ := section(refs[leftIndex])
			rightSet, _ := section(refs[rightIndex])
			if leftSet != rightSet {
				invalidConsistency = true
			}
		}
		matches := 0
		for rightIndex := range refs {
			if targetsMatch(refs[leftIndex], refs[rightIndex]) && sectionsMatch(refs[leftIndex], refs[rightIndex]) {
				matches++
			}
		}
		if matches != 1 {
			invalidUniqueness = true
		}
	}
	if invalidConsistency {
		diags.AddAttributeError(
			path.Root("spec").AtName("target_refs"),
			"Invalid BackendTLSPolicy target references",
			"When two or more target_refs entries refer to the same target, every one of them must set section_name.",
		)
	}
	if invalidUniqueness {
		diags.AddAttributeError(
			path.Root("spec").AtName("target_refs"),
			"Invalid BackendTLSPolicy target references",
			"section_name must be unique when two or more target_refs entries refer to the same target.",
		)
	}
}

func validateBackendTLSPolicyValidation(validation backendTLSPolicyValidation, diags *diag.Diagnostics) {
	if validation.CACertificateRefs.IsUnknown() || validation.WellKnownCACertificates.IsUnknown() {
		return
	}
	caRefsSet := !validation.CACertificateRefs.IsNull() && len(validation.CACertificateRefs.Elements()) > 0
	wellKnownSet := !validation.WellKnownCACertificates.IsNull() && validation.WellKnownCACertificates.ValueString() != ""
	if caRefsSet && wellKnownSet {
		diags.AddAttributeError(
			path.Root("spec").AtName("validation"),
			"Invalid BackendTLSPolicy validation",
			"validation must not contain both ca_certificate_refs and well_known_ca_certificates.",
		)
	}
	if !caRefsSet && !wellKnownSet {
		diags.AddAttributeError(
			path.Root("spec").AtName("validation"),
			"Invalid BackendTLSPolicy validation",
			"validation must specify either ca_certificate_refs or well_known_ca_certificates.",
		)
	}
}

func validateBackendTLSPolicySubjectAltNames(ctx context.Context, values types.List, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	listPath := path.Root("spec").AtName("validation").AtName("subject_alt_names")
	for index, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var name backendTLSPolicySubjectAltName
		nameDiags := object.As(ctx, &name, basetypes.ObjectAsOptions{})
		diags.Append(nameDiags...)
		if nameDiags.HasError() || name.Type.IsNull() || name.Type.IsUnknown() {
			continue
		}
		switch name.Type.ValueString() {
		case "Hostname":
			if !name.Hostname.IsUnknown() && (name.Hostname.IsNull() || name.Hostname.ValueString() == "") {
				diags.AddAttributeError(
					listPath.AtListIndex(index).AtName("hostname"),
					"Missing BackendTLSPolicy subject alternative name member",
					"A Hostname subject alternative name must set hostname.",
				)
			}
			if !name.URI.IsUnknown() && !name.URI.IsNull() && name.URI.ValueString() != "" {
				diags.AddAttributeError(
					listPath.AtListIndex(index).AtName("uri"),
					"Unexpected BackendTLSPolicy subject alternative name member",
					fmt.Sprintf("uri must not be set when the type is %s.", name.Type.ValueString()),
				)
			}
		case "URI":
			if !name.Hostname.IsUnknown() && !name.Hostname.IsNull() && name.Hostname.ValueString() != "" {
				diags.AddAttributeError(
					listPath.AtListIndex(index).AtName("hostname"),
					"Unexpected BackendTLSPolicy subject alternative name member",
					fmt.Sprintf("hostname must not be set when the type is %s.", name.Type.ValueString()),
				)
			}
			if !name.URI.IsUnknown() && (name.URI.IsNull() || name.URI.ValueString() == "") {
				diags.AddAttributeError(
					listPath.AtListIndex(index).AtName("uri"),
					"Missing BackendTLSPolicy subject alternative name member",
					"A URI subject alternative name must set uri.",
				)
			}
		}
	}
}
