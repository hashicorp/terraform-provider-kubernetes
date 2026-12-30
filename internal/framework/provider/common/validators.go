// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/helpers/validatordiag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/api/validate/content"
	apiValidation "k8s.io/apimachinery/pkg/api/validation"
	utilValidation "k8s.io/apimachinery/pkg/util/validation"
)

// Every diagnostic here is built with validatordiag.InvalidAttributeValueDiagnostic, the
// helper the framework's own validators use. The attribute is taken from req.Path rather
// than named in the message, so these validators report correctly wherever they are
// reused. It renders as:
//
//	Invalid Attribute Value
//	Attribute metadata[0].generate_name <reason>, got: "<value>"
var (
	_ validator.String = dnsSubdomainNameValidator{}
	_ validator.String = dnsLabelPrefixValidator{}
	_ validator.Map    = annotationsValidator{}
	_ validator.Map    = labelsValidator{}
	_ validator.List   = emptyListValidator{}
	_ validator.Map    = quantityMapValidator{}
)

// DNSSubdomainNameValidator returns a validator that checks a string is a valid DNS
// subdomain name, as Kubernetes requires for most object names. Ports validateName from
// kubernetes/validators.go.
func DNSSubdomainNameValidator() validator.String {
	return dnsSubdomainNameValidator{}
}

type dnsSubdomainNameValidator struct{}

func (v dnsSubdomainNameValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v dnsSubdomainNameValidator) MarkdownDescription(_ context.Context) string {
	return "must be a valid DNS subdomain name"
}

func (v dnsSubdomainNameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, msg := range apiValidation.NameIsDNSSubdomain(req.ConfigValue.ValueString(), false) {
		resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
			req.Path, msg, req.ConfigValue.String()))
	}
}

// DNSLabelPrefixValidator ports validateGenerateName from kubernetes/validators.go.
func DNSLabelPrefixValidator() validator.String {
	return dnsLabelPrefixValidator{}
}

type dnsLabelPrefixValidator struct{}

func (v dnsLabelPrefixValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v dnsLabelPrefixValidator) MarkdownDescription(_ context.Context) string {
	return "must be a valid DNS label prefix"
}

func (v dnsLabelPrefixValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, msg := range apiValidation.NameIsDNSLabel(req.ConfigValue.ValueString(), true) {
		resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
			req.Path, msg, req.ConfigValue.String()))
	}
}

// AnnotationsValidator Ports validateAnnotations from kubernetes/validators.go.
// Returns a validator that checks every annotation key is a qualified name and every value is non-null.
func AnnotationsValidator() validator.Map {
	return annotationsValidator{}
}

// dataSourceAnnotationsValidator checks annotation keys but accepts null map values. A data
// source does not send its configured metadata to Kubernetes.
func dataSourceAnnotationsValidator() validator.Map {
	return annotationsValidator{allowNullValues: true}
}

type annotationsValidator struct {
	allowNullValues bool
}

func (v annotationsValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v annotationsValidator) MarkdownDescription(_ context.Context) string {
	return "annotation keys must be qualified names"
}

func (v annotationsValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k, raw := range req.ConfigValue.Elements() {
		// Validate a lowercase copy without changing the configured key.
		for _, msg := range utilValidation.IsQualifiedName(strings.ToLower(k)) {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "key "+msg, fmt.Sprintf("%q", k)))
		}

		val, ok := raw.(types.String)
		if !ok {
			continue // unreachable: the schema declares ElementType: types.StringType
		}
		if val.IsUnknown() {
			continue
		}
		// Reject null values before apply: Create cannot convert them, and dropping them on
		// Update would leave state inconsistent with the API.
		if val.IsNull() && !v.allowNullValues {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "value must be a string", val.String()))
		}
	}
}

// LabelsValidator ports validateLabels from kubernetes/validators.go.
// Returns a validator that checks every label key is a qualified name and every value is a non-null, valid label value.
func LabelsValidator() validator.Map {
	return labelsValidator{}
}

// dataSourceLabelsValidator is LabelsValidator without the null-value check, for data
// sources. See dataSourceAnnotationsValidator for why.
func dataSourceLabelsValidator() validator.Map {
	return labelsValidator{allowNullValues: true}
}

type labelsValidator struct {
	allowNullValues bool
}

func (v labelsValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v labelsValidator) MarkdownDescription(_ context.Context) string {
	return "label keys must be qualified names and values must be valid label values"
}

func (v labelsValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k, raw := range req.ConfigValue.Elements() {
		for _, msg := range utilValidation.IsQualifiedName(k) {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "key "+msg, fmt.Sprintf("%q", k)))
		}

		val, ok := raw.(types.String)
		if !ok {
			continue // unreachable: the schema declares ElementType: types.StringType
		}
		if val.IsUnknown() {
			continue
		}
		if val.IsNull() {
			if !v.allowNullValues {
				resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
					req.Path.AtMapKey(k), "value must be a string", val.String()))
			}
			continue
		}
		for _, msg := range utilValidation.IsValidLabelValue(val.ValueString()) {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "value "+msg, val.String()))
		}
	}
}

// RBACNameValidator checks that a name is a Kubernetes path segment rather than a DNS
// subdomain. For example, "system:controller:foo" is a valid RBAC name.
func RBACNameValidator() validator.String {
	return rbacNameValidator{}
}

type rbacNameValidator struct{}

func (v rbacNameValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v rbacNameValidator) MarkdownDescription(_ context.Context) string {
	return "must be a valid path segment name"
}

func (v rbacNameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	for _, msg := range content.IsPathSegmentName(req.ConfigValue.ValueString()) {
		resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
			req.Path, msg, req.ConfigValue.ValueString()))
	}
}

// NotEmptyList rejects a configured empty collection where omission must be expressed as null.
func NotEmptyList() validator.List {
	return emptyListValidator{}
}

type emptyListValidator struct{}

func (v emptyListValidator) Description(_ context.Context) string {
	return "must be omitted or null to leave it unset, not an empty list"
}

func (v emptyListValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v emptyListValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || len(req.ConfigValue.Elements()) != 0 {
		return
	}
	resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(req.Path,
		"must be omitted or null to leave it unset, not an empty list. When it is built from a value that can be absent or empty, use a conditional expression that yields null in that case instead of a dynamic block",
		"[]"))
}

// QuantityMapValidator ports validateResourceList from kubernetes/validators.go: every
// element of the map must parse as a Kubernetes resource quantity. Unknown elements are
// deferred to apply. A null element is rejected, like the metadata map validators do, because
// it has no quantity to send and Create would otherwise fail with a conversion error.
func QuantityMapValidator() validator.Map {
	return quantityMapValidator{}
}

type quantityMapValidator struct{}

func (v quantityMapValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (v quantityMapValidator) MarkdownDescription(_ context.Context) string {
	return "every value must be a valid Kubernetes resource quantity"
}

func (v quantityMapValidator) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k, raw := range req.ConfigValue.Elements() {
		if raw.IsUnknown() {
			continue
		}
		if raw.IsNull() {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "value must be a quantity string", raw.String()))
			continue
		}
		s, ok := raw.(basetypes.StringValuable)
		if !ok {
			continue // unreachable: the schema declares a string-based element type
		}
		sv, diags := s.ToStringValue(ctx)
		if diags.HasError() {
			resp.Diagnostics.Append(diags...)
			continue
		}
		if _, err := k8sresource.ParseQuantity(sv.ValueString()); err != nil {
			resp.Diagnostics.Append(validatordiag.InvalidAttributeValueDiagnostic(
				req.Path.AtMapKey(k), "must be a Kubernetes quantity: "+err.Error(), fmt.Sprintf("%q", sv.ValueString())))
		}
	}
}
