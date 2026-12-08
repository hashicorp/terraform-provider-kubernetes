// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// The attribute types are written out, as for Gateway, because the static
// defaults and the flatteners need them. The framework rejects a default
// whose type differs from its attribute's schema type when it builds the
// provider schema, so drift between these maps and the schema fails
// TestGatewayClassMuxRegistration.
var (
	gatewayRouteParentRefTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType,
		"namespace": types.StringType, "port": types.Int64Type, "section_name": types.StringType,
	}
	gatewayRouteBackendObjectTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType,
		"namespace": types.StringType, "port": types.Int64Type,
	}
	gatewayRouteValueMatchTypes     = map[string]attr.Type{"name": types.StringType, "type": types.StringType, "value": types.StringType}
	gatewayRouteHeaderTypes         = map[string]attr.Type{"name": types.StringType, "value": types.StringType}
	gatewayRouteHeaderModifierTypes = map[string]attr.Type{
		"set":    types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayRouteHeaderTypes}},
		"add":    types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayRouteHeaderTypes}},
		"remove": types.SetType{ElemType: types.StringType},
	}
	gatewayRouteFractionTypes = map[string]attr.Type{"numerator": types.Int64Type, "denominator": types.Int64Type}
	gatewayRouteMirrorTypes   = map[string]attr.Type{
		"backend_ref": types.ObjectType{AttrTypes: gatewayRouteBackendObjectTypes},
		"percent":     types.Int64Type,
		"fraction":    types.ObjectType{AttrTypes: gatewayRouteFractionTypes},
	}
	gatewayRouteParentStatusTypes = map[string]attr.Type{
		"parent_ref":      types.ObjectType{AttrTypes: gatewayRouteParentRefTypes},
		"controller_name": types.StringType,
		"conditions":      types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
	}
	gatewayRouteStatusTypes = map[string]attr.Type{
		"parents": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayRouteParentStatusTypes}},
	}
)

// gatewayRouteParentRef represents one ParentReference; API-defaulted group and
// kind stay typed until expansion so omitted configuration is distinguishable.
type gatewayRouteParentRef struct {
	Group       types.String `tfsdk:"group"`
	Kind        types.String `tfsdk:"kind"`
	Name        types.String `tfsdk:"name"`
	Namespace   types.String `tfsdk:"namespace"`
	Port        types.Int64  `tfsdk:"port"`
	SectionName types.String `tfsdk:"section_name"`
}

// gatewayRouteBackendObject represents a BackendObjectReference shared by route
// backends and request mirrors, including its API-defaulted group and kind.
type gatewayRouteBackendObject struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Port      types.Int64  `tfsdk:"port"`
}

// gatewayRouteValueMatch models header and query-parameter matches while retaining
// their separate names and API-defaulted match types.
type gatewayRouteValueMatch struct {
	Name  types.String `tfsdk:"name"`
	Type  types.String `tfsdk:"type"`
	Value types.String `tfsdk:"value"`
}

// gatewayRouteHeader is one HTTP header set/add operation, kept as a nested object
// so header order and exact spelling survive expansion and flattening.
type gatewayRouteHeader struct {
	Name  types.String `tfsdk:"name"`
	Value types.String `tfsdk:"value"`
}

// gatewayRouteHeaderModifier models the shared request/response modifier shape;
// its set-valued remove list retains Terraform's explicit-empty intent.
type gatewayRouteHeaderModifier struct {
	Set    types.List `tfsdk:"set"`
	Add    types.List `tfsdk:"add"`
	Remove types.Set  `tfsdk:"remove"`
}

// gatewayRouteFraction models mirror traffic as a numerator over the API-defaulted
// denominator, keeping an omitted denominator distinct until expansion.
type gatewayRouteFraction struct {
	Numerator   types.Int64 `tfsdk:"numerator"`
	Denominator types.Int64 `tfsdk:"denominator"`
}

// gatewayRouteMirror models a request-mirror destination and its mutually
// exclusive optional percent/fraction settings.
type gatewayRouteMirror struct {
	BackendRef types.Object `tfsdk:"backend_ref"`
	Percent    types.Int64  `tfsdk:"percent"`
	Fraction   types.Object `tfsdk:"fraction"`
}

// gatewayRouteOptionalPort is an optional port in the inclusive 1-65535 range.
func gatewayRouteOptionalPort() schema.Int64Attribute {
	port := gatewayPort()
	port.Required, port.Optional = false, true
	return port
}

// gatewayRouteInt32 is an optional integer limited to the given range. Fields
// that the API defines as unbounded int32 values use math.MaxInt32 as the
// maximum, so a larger Terraform number cannot wrap when it is converted.
func gatewayRouteInt32(minimum, maximum int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(minimum, maximum)}}
}

// gatewayRouteDefaultInt64 makes an integer optional and computed with the
// static default the API server applies when the field is omitted.
func gatewayRouteDefaultInt64(a schema.Int64Attribute, value int64) schema.Int64Attribute {
	a.Required, a.Optional, a.Computed = false, true, true
	a.Default = int64default.StaticInt64(value)
	return a
}

// gatewayRouteEnum is an optional string limited to the given values.
func gatewayRouteEnum(values ...string) schema.StringAttribute {
	a := gatewayString(false, 0, 0, "")
	a.Validators = []validator.String{stringvalidator.OneOf(values...)}
	return a
}

// gatewayRoutePreciseHostname is a hostname without a wildcard prefix, as used
// by the redirect and rewrite filters.
func gatewayRoutePreciseHostname() schema.StringAttribute {
	return gatewayString(false, 1, 253, "^"+gatewayDNSPattern+"$")
}

// gatewayRouteStringSet is an optional set of strings with a maximum size and
// per-element validators. The CRD declares these lists as sets.
func gatewayRouteStringSet(maximum int, elements ...validator.String) schema.SetAttribute {
	validators := []validator.Set{setvalidator.SizeAtMost(maximum)}
	if len(elements) > 0 {
		validators = append(validators, setvalidator.ValueStringsAre(elements...))
	}
	return schema.SetAttribute{Optional: true, ElementType: types.StringType, Validators: validators}
}

// gatewayRouteBackendObjectAttributes is the BackendObjectReference shape used
// by backend_refs and request_mirror. An omitted group and kind refer to a
// core Service, as the API defaults them.
func gatewayRouteBackendObjectAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	attributes["group"] = gatewayDefaultString(attributes["group"].(schema.StringAttribute), "")
	attributes["kind"] = gatewayDefaultString(attributes["kind"].(schema.StringAttribute), "Service")
	attributes["port"] = gatewayRouteOptionalPort()
	return attributes
}

// gatewayRouteParentRefAttributes is the ParentReference shape. An omitted
// group and kind refer to a Gateway, as the API defaults them.
func gatewayRouteParentRefAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	attributes["group"] = gatewayDefaultString(attributes["group"].(schema.StringAttribute), gatewayv1Group)
	attributes["kind"] = gatewayDefaultString(attributes["kind"].(schema.StringAttribute), "Gateway")
	attributes["port"] = gatewayRouteOptionalPort()
	attributes["section_name"] = gatewayRouteSectionName()
	return attributes
}

// gatewayRouteValueMatchSchema is the header or query parameter match list; the
// two differ only in the maximum value length.
func gatewayRouteValueMatchSchema(valueMax int) schema.ListNestedAttribute {
	typ := gatewayRouteEnum("Exact", "RegularExpression")
	return gatewayList(map[string]schema.Attribute{
		"name":  gatewayString(true, 1, 256, ""),
		"type":  gatewayDefaultString(typ, "Exact"),
		"value": gatewayString(true, 1, valueMax, ""),
	}, false, 0, 16)
}

// gatewayRouteHeaderModifierSchema is shared by the request and response header
// modifier filters.
func gatewayRouteHeaderModifierSchema() schema.SingleNestedAttribute {
	headers := func() schema.ListNestedAttribute {
		return gatewayList(map[string]schema.Attribute{
			"name": gatewayString(true, 1, 256, ""), "value": gatewayString(true, 1, 4096, ""),
		}, false, 0, 16)
	}
	return schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"set": headers(), "add": headers(), "remove": gatewayRouteStringSet(16),
	}}
}

// gatewayRouteSectionName is an optional SectionName, which is a DNS subdomain.
// It is used for parent_refs section_name and for every route rule name.
func gatewayRouteSectionName() schema.StringAttribute {
	return gatewayString(false, 1, 253, "^"+gatewayDNSPattern+"$")
}

// gatewayRouteBackendRefAttributes is the BackendRef shape: a backend object
// plus a weight, which the API defaults to 1. A kind whose backends carry
// filters adds them to the returned map.
func gatewayRouteBackendRefAttributes() map[string]schema.Attribute {
	attributes := gatewayRouteBackendObjectAttributes()
	attributes["weight"] = gatewayRouteDefaultInt64(gatewayRouteInt32(0, 1000000), 1)
	return attributes
}

// gatewayRouteHostnamesSchema is the route hostnames list. Each entry is a
// hostname that may start with a "*." wildcard label.
func gatewayRouteHostnamesSchema() schema.ListAttribute {
	return schema.ListAttribute{Optional: true, ElementType: types.StringType, Validators: []validator.List{
		listvalidator.SizeAtMost(16),
		listvalidator.ValueStringsAre(
			stringvalidator.LengthBetween(1, 253),
			stringvalidator.RegexMatches(regexp.MustCompile(gatewayHostnamePattern), "must be a hostname, optionally prefixed with '*.'"),
		),
	}}
}

// gatewayRouteMirrorSchema is the request_mirror filter member: the backend
// that receives the copied requests, and an optional percent or fraction.
// validateGatewayRouteMirror rejects setting both.
func gatewayRouteMirrorSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"backend_ref": schema.SingleNestedAttribute{Required: true, Attributes: gatewayRouteBackendObjectAttributes()},
		"percent":     gatewayRouteInt32(0, 100),
		"fraction": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"numerator": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(0, math.MaxInt32)}},
			// Framework defaults apply only below a configured object, so
			// the denominator defaults only when fraction is set.
			"denominator": gatewayRouteDefaultInt64(gatewayRouteInt32(1, math.MaxInt32), 100),
		}},
	}}
}

// gatewayRouteExtensionRefSchema is the extension_ref filter member. It is a
// LocalObjectReference, so it is the parameters_ref shape without namespace.
func gatewayRouteExtensionRefSchema() schema.SingleNestedAttribute {
	attributes := gatewayReferenceAttributes(false)
	delete(attributes, "namespace")
	return schema.SingleNestedAttribute{Optional: true, Attributes: attributes}
}

// gatewayRouteInt64Default uses an API fallback for a null optional integer while
// leaving known zero values intact.
func gatewayRouteInt64Default(value types.Int64, fallback int64) int64 {
	if value.IsNull() {
		return fallback
	}
	return value.ValueInt64()
}

// gatewayRouteSetStrings returns sorted strings because Framework set iteration
// does not define API payload order and deterministic expansion eases diffs.
func gatewayRouteSetStrings(ctx context.Context, values types.Set, diags *diag.Diagnostics) []string {
	if values.IsNull() {
		return nil
	}
	var out []string
	diags.Append(values.ElementsAs(ctx, &out, false)...)
	sort.Strings(out)
	return out
}

// gatewayRoutePreserveEmptySet keeps an empty set only when prior state explicitly
// contained one, because the API omits empty set-valued slices on reads.
func gatewayRoutePreserveEmptySet(value types.Set, prior attr.Value) types.Set {
	if len(value.Elements()) == 0 {
		if previous, ok := prior.(types.Set); ok && !previous.IsNull() && !previous.IsUnknown() && len(previous.Elements()) == 0 {
			return types.SetValueMust(value.ElementType(context.Background()), []attr.Value{})
		}
		return types.SetNull(value.ElementType(context.Background()))
	}
	return value
}

// gatewayRouteStringList converts API strings to a typed list and preserves an
// explicitly empty list from prior state rather than treating it as omission.
func gatewayRouteStringList(ctx context.Context, values []string, prior attr.Value, diags *diag.Diagnostics) types.List {
	list, d := types.ListValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return gatewayPreserveEmptyList(list, prior)
}

// gatewayRouteFlattenStringSet converts API strings to a typed set and preserves a
// prior explicit empty set when Kubernetes has omitted the empty slice.
func gatewayRouteFlattenStringSet(ctx context.Context, values []string, prior attr.Value, diags *diag.Diagnostics) types.Set {
	set, d := types.SetValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return gatewayRoutePreserveEmptySet(set, prior)
}

// gatewayRouteOptionalPortNumber converts an optional port. A null value stays
// omitted from the API object.
func gatewayRouteOptionalPortNumber(value types.Int64) *gatewayv1.PortNumber {
	if value.IsNull() {
		return nil
	}
	result := gatewayv1.PortNumber(value.ValueInt64())
	return &result
}

// gatewayRouteOptionalInt32 converts an optional integer. A null value stays
// omitted; the schema bounds the value, so the conversion cannot wrap.
func gatewayRouteOptionalInt32(value types.Int64) *int32 {
	if value.IsNull() {
		return nil
	}
	result := int32(value.ValueInt64())
	return &result
}

// expandGatewayRouteParentRefs converts spec.parent_refs and sends the API
// defaults for group and kind explicitly. A null or empty list returns nil, so
// the field is omitted.
func expandGatewayRouteParentRefs(ctx context.Context, values types.List, diags *diag.Diagnostics) []gatewayv1.ParentReference {
	if values.IsNull() {
		return nil
	}
	var parentRefs []gatewayRouteParentRef
	diags.Append(values.ElementsAs(ctx, &parentRefs, false)...)
	var out []gatewayv1.ParentReference
	for _, parent := range parentRefs {
		group := gatewayv1.Group(gatewayStringDefault(parent.Group, gatewayv1Group))
		kind := gatewayv1.Kind(gatewayStringDefault(parent.Kind, "Gateway"))
		ref := gatewayv1.ParentReference{Group: &group, Kind: &kind, Name: gatewayv1.ObjectName(parent.Name.ValueString())}
		if !parent.Namespace.IsNull() {
			namespace := gatewayv1.Namespace(parent.Namespace.ValueString())
			ref.Namespace = &namespace
		}
		ref.Port = gatewayRouteOptionalPortNumber(parent.Port)
		if !parent.SectionName.IsNull() {
			sectionName := gatewayv1.SectionName(parent.SectionName.ValueString())
			ref.SectionName = &sectionName
		}
		out = append(out, ref)
	}
	return out
}

// expandGatewayRouteHostnames converts spec.hostnames. A null or empty list
// returns nil, so the field is omitted.
func expandGatewayRouteHostnames(ctx context.Context, values types.List, diags *diag.Diagnostics) []gatewayv1.Hostname {
	if values.IsNull() {
		return nil
	}
	var hostnames []string
	diags.Append(values.ElementsAs(ctx, &hostnames, false)...)
	var out []gatewayv1.Hostname
	for _, hostname := range hostnames {
		out = append(out, gatewayv1.Hostname(hostname))
	}
	return out
}

// expandGatewayRouteBackendObject sends the Service defaults for group and
// kind explicitly and leaves an omitted namespace and port absent.
func expandGatewayRouteBackendObject(model gatewayRouteBackendObject) gatewayv1.BackendObjectReference {
	group := gatewayv1.Group(gatewayStringDefault(model.Group, ""))
	kind := gatewayv1.Kind(gatewayStringDefault(model.Kind, "Service"))
	ref := gatewayv1.BackendObjectReference{Group: &group, Kind: &kind, Name: gatewayv1.ObjectName(model.Name.ValueString())}
	if !model.Namespace.IsNull() {
		namespace := gatewayv1.Namespace(model.Namespace.ValueString())
		ref.Namespace = &namespace
	}
	ref.Port = gatewayRouteOptionalPortNumber(model.Port)
	return ref
}

// expandGatewayRouteBackendObjectFrom decodes a backend object attribute and
// expands it. Every field starts null, so a null value expands to the API
// defaults; decode errors are appended to diags.
func expandGatewayRouteBackendObjectFrom(ctx context.Context, value types.Object, diags *diag.Diagnostics) gatewayv1.BackendObjectReference {
	model := gatewayRouteBackendObject{
		Group: types.StringNull(), Kind: types.StringNull(), Name: types.StringNull(),
		Namespace: types.StringNull(), Port: types.Int64Null(),
	}
	gatewayDecode(ctx, value, &model, diags)
	return expandGatewayRouteBackendObject(model)
}

// expandGatewayRouteBackendRef pairs a backend object with its weight, which
// the API defaults to 1 when it is omitted.
func expandGatewayRouteBackendRef(object gatewayRouteBackendObject, weight types.Int64) gatewayv1.BackendRef {
	value := int32(gatewayRouteInt64Default(weight, 1))
	return gatewayv1.BackendRef{BackendObjectReference: expandGatewayRouteBackendObject(object), Weight: &value}
}

// expandGatewayRouteHeaders converts a header modifier set or add list in
// order. A null list returns nil and an empty list returns an empty slice.
func expandGatewayRouteHeaders(ctx context.Context, values types.List, diags *diag.Diagnostics) []gatewayv1.HTTPHeader {
	if values.IsNull() {
		return nil
	}
	var headers []gatewayRouteHeader
	diags.Append(values.ElementsAs(ctx, &headers, false)...)
	out := make([]gatewayv1.HTTPHeader, 0, len(headers))
	for _, header := range headers {
		out = append(out, gatewayv1.HTTPHeader{Name: gatewayv1.HTTPHeaderName(header.Name.ValueString()), Value: header.Value.ValueString()})
	}
	return out
}

// expandGatewayRouteHeaderModifier converts a request or response header
// modifier. It returns nil when the object is null or unknown, or when diags
// holds an error after decoding, including one from an earlier call.
func expandGatewayRouteHeaderModifier(ctx context.Context, value types.Object, diags *diag.Diagnostics) *gatewayv1.HTTPHeaderFilter {
	var model gatewayRouteHeaderModifier
	if !gatewayDecode(ctx, value, &model, diags) {
		return nil
	}
	return &gatewayv1.HTTPHeaderFilter{
		Set: expandGatewayRouteHeaders(ctx, model.Set, diags), Add: expandGatewayRouteHeaders(ctx, model.Add, diags), Remove: gatewayRouteSetStrings(ctx, model.Remove, diags),
	}
}

// expandGatewayRouteMirror converts a request mirror. It returns nil when the
// object is null or unknown, or when diags holds an error after decoding,
// including one from an earlier call. An omitted fraction denominator is sent
// as the API default, 100.
func expandGatewayRouteMirror(ctx context.Context, value types.Object, diags *diag.Diagnostics) *gatewayv1.HTTPRequestMirrorFilter {
	var mirror gatewayRouteMirror
	if !gatewayDecode(ctx, value, &mirror, diags) {
		return nil
	}
	apiMirror := &gatewayv1.HTTPRequestMirrorFilter{BackendRef: expandGatewayRouteBackendObjectFrom(ctx, mirror.BackendRef, diags)}
	apiMirror.Percent = gatewayRouteOptionalInt32(mirror.Percent)
	if !mirror.Fraction.IsNull() && !mirror.Fraction.IsUnknown() {
		fraction := gatewayRouteFraction{Numerator: types.Int64Null(), Denominator: types.Int64Null()}
		gatewayDecode(ctx, mirror.Fraction, &fraction, diags)
		denominator := int32(gatewayRouteInt64Default(fraction.Denominator, 100))
		apiMirror.Fraction = &gatewayv1.Fraction{Numerator: int32(fraction.Numerator.ValueInt64()), Denominator: &denominator}
	}
	return apiMirror
}

// expandGatewayRouteExtensionRef converts an extension_ref filter member. It
// returns nil when the object is null or unknown, or when diags holds an error
// after decoding, including one from an earlier call.
func expandGatewayRouteExtensionRef(ctx context.Context, value types.Object, diags *diag.Diagnostics) *gatewayv1.LocalObjectReference {
	var ref gatewayParametersRef
	if !gatewayDecode(ctx, value, &ref, diags) {
		return nil
	}
	return &gatewayv1.LocalObjectReference{
		Group: gatewayv1.Group(ref.Group.ValueString()), Kind: gatewayv1.Kind(ref.Kind.ValueString()), Name: gatewayv1.ObjectName(ref.Name.ValueString()),
	}
}

// flattenGatewayRouteParentRef applies Gateway API defaults to pointer fields
// while leaving truly optional namespace, port, and section name as null.
func flattenGatewayRouteParentRef(ref gatewayv1.ParentReference) gatewayRouteParentRef {
	group, kind := gatewayv1Group, "Gateway"
	if ref.Group != nil {
		group = string(*ref.Group)
	}
	if ref.Kind != nil {
		kind = string(*ref.Kind)
	}
	out := gatewayRouteParentRef{
		Group: types.StringValue(group), Kind: types.StringValue(kind), Name: types.StringValue(string(ref.Name)),
		Namespace: types.StringNull(), Port: types.Int64Null(), SectionName: types.StringNull(),
	}
	if ref.Namespace != nil {
		out.Namespace = types.StringValue(string(*ref.Namespace))
	}
	if ref.Port != nil {
		out.Port = types.Int64Value(int64(*ref.Port))
	}
	if ref.SectionName != nil {
		out.SectionName = types.StringValue(string(*ref.SectionName))
	}
	return out
}

// flattenGatewayRouteParentRefs flattens spec.parent_refs. It keeps an explicit
// empty list from prior state, because the API omits an empty list.
func flattenGatewayRouteParentRefs(ctx context.Context, refs []gatewayv1.ParentReference, prior attr.Value, diags *diag.Diagnostics) types.List {
	parentRefs := make([]gatewayRouteParentRef, 0, len(refs))
	for _, ref := range refs {
		parentRefs = append(parentRefs, flattenGatewayRouteParentRef(ref))
	}
	return gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteParentRefTypes, parentRefs, diags), prior)
}

// flattenGatewayRouteHostnames flattens spec.hostnames. It keeps an explicit
// empty list from prior state, because the API omits an empty list.
func flattenGatewayRouteHostnames(ctx context.Context, values []gatewayv1.Hostname, prior attr.Value, diags *diag.Diagnostics) types.List {
	hostnames := make([]string, 0, len(values))
	for _, hostname := range values {
		hostnames = append(hostnames, string(hostname))
	}
	return gatewayRouteStringList(ctx, hostnames, prior, diags)
}

// flattenGatewayRouteBackendObject mirrors absent group/kind pointers as their
// Service defaults and keeps optional reference fields typed null.
func flattenGatewayRouteBackendObject(ref gatewayv1.BackendObjectReference) gatewayRouteBackendObject {
	group, kind := "", "Service"
	if ref.Group != nil {
		group = string(*ref.Group)
	}
	if ref.Kind != nil {
		kind = string(*ref.Kind)
	}
	out := gatewayRouteBackendObject{
		Group: types.StringValue(group), Kind: types.StringValue(kind), Name: types.StringValue(string(ref.Name)),
		Namespace: types.StringNull(), Port: types.Int64Null(),
	}
	if ref.Namespace != nil {
		out.Namespace = types.StringValue(string(*ref.Namespace))
	}
	if ref.Port != nil {
		out.Port = types.Int64Value(int64(*ref.Port))
	}
	return out
}

// flattenGatewayRouteBackendRef splits a BackendRef into its backend object and
// weight. An omitted weight reads back as the API default, 1.
func flattenGatewayRouteBackendRef(ref gatewayv1.BackendRef) (gatewayRouteBackendObject, types.Int64) {
	weight := int64(1)
	if ref.Weight != nil {
		weight = int64(*ref.Weight)
	}
	return flattenGatewayRouteBackendObject(ref.BackendObjectReference), types.Int64Value(weight)
}

// flattenGatewayRouteHeaderModifier threads prior nested lists and sets so an API
// omission does not erase explicit empty values from the user's plan.
func flattenGatewayRouteHeaderModifier(ctx context.Context, value gatewayv1.HTTPHeaderFilter, prior types.Object) (gatewayRouteHeaderModifier, diag.Diagnostics) {
	var diags diag.Diagnostics
	setPrior := gatewayPriorList(prior, "set", types.ObjectType{AttrTypes: gatewayRouteHeaderTypes})
	addPrior := gatewayPriorList(prior, "add", types.ObjectType{AttrTypes: gatewayRouteHeaderTypes})
	setHeaders := make([]gatewayRouteHeader, 0, len(value.Set))
	for _, header := range value.Set {
		setHeaders = append(setHeaders, gatewayRouteHeader{Name: types.StringValue(string(header.Name)), Value: types.StringValue(header.Value)})
	}
	addHeaders := make([]gatewayRouteHeader, 0, len(value.Add))
	for _, header := range value.Add {
		addHeaders = append(addHeaders, gatewayRouteHeader{Name: types.StringValue(string(header.Name)), Value: types.StringValue(header.Value)})
	}
	remove := gatewayRouteFlattenStringSet(ctx, value.Remove, gatewayPriorAttribute(prior, "remove"), &diags)
	return gatewayRouteHeaderModifier{
		Set:    gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteHeaderTypes, setHeaders, &diags), setPrior),
		Add:    gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteHeaderTypes, addHeaders, &diags), addPrior),
		Remove: remove,
	}, diags
}

// flattenGatewayRouteMirror flattens a request mirror; nil gives a typed null
// object. An omitted fraction denominator reads back as the API default, 100.
func flattenGatewayRouteMirror(ctx context.Context, value *gatewayv1.HTTPRequestMirrorFilter, diags *diag.Diagnostics) types.Object {
	if value == nil {
		return types.ObjectNull(gatewayRouteMirrorTypes)
	}
	fractionValue := types.ObjectNull(gatewayRouteFractionTypes)
	if value.Fraction != nil {
		denominator := int64(100)
		if value.Fraction.Denominator != nil {
			denominator = int64(*value.Fraction.Denominator)
		}
		fractionValue = gatewayObject(ctx, gatewayRouteFractionTypes, gatewayRouteFraction{
			Numerator: types.Int64Value(int64(value.Fraction.Numerator)), Denominator: types.Int64Value(denominator),
		}, diags)
	}
	percent := types.Int64Null()
	if value.Percent != nil {
		percent = types.Int64Value(int64(*value.Percent))
	}
	return gatewayObject(ctx, gatewayRouteMirrorTypes, gatewayRouteMirror{
		BackendRef: gatewayObject(ctx, gatewayRouteBackendObjectTypes, flattenGatewayRouteBackendObject(value.BackendRef), diags),
		Percent:    percent, Fraction: fractionValue,
	}, diags)
}

// flattenGatewayRouteExtensionRef flattens an extension_ref filter member; nil
// gives a typed null object.
func flattenGatewayRouteExtensionRef(ctx context.Context, value *gatewayv1.LocalObjectReference, diags *diag.Diagnostics) types.Object {
	if value == nil {
		return types.ObjectNull(gatewayParametersTypes)
	}
	return gatewayObject(ctx, gatewayParametersTypes, gatewayParametersRef{
		Group: types.StringValue(string(value.Group)), Kind: types.StringValue(string(value.Kind)), Name: types.StringValue(string(value.Name)),
	}, diags)
}

// flattenGatewayRouteStatus always exposes parents as a known list because status
// is a controller snapshot, and reuses GatewayClass condition serialization.
func flattenGatewayRouteStatus(ctx context.Context, status gatewayv1.RouteStatus) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	parents := make([]attr.Value, 0, len(status.Parents))
	for _, parent := range status.Parents {
		shared, d := flattenStatus(ctx, gatewayv1.GatewayClassStatus{Conditions: parent.Conditions})
		diags.Append(d...)
		parentRef := gatewayObject(ctx, gatewayRouteParentRefTypes, flattenGatewayRouteParentRef(parent.ParentRef), &diags)
		value, d := types.ObjectValue(gatewayRouteParentStatusTypes, map[string]attr.Value{
			"parent_ref":      parentRef,
			"controller_name": types.StringValue(string(parent.ControllerName)),
			"conditions":      shared.Attributes()["conditions"],
		})
		diags.Append(d...)
		parents = append(parents, value)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: gatewayRouteParentStatusTypes}, parents)
	diags.Append(d...)
	out, d := types.ObjectValue(gatewayRouteStatusTypes, map[string]attr.Value{"parents": list})
	diags.Append(d...)
	return out, diags
}

// validateGatewayRouteParentRefs mirrors the two Standard CEL rules over the fully
// known references. An unknown reference can only add matches, so a violation
// among the known references is definite.
func validateGatewayRouteParentRefs(ctx context.Context, values types.List, kind string, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	refs := make([]gatewayRouteParentRef, 0, len(values.Elements()))
	for _, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var ref gatewayRouteParentRef
		d := object.As(ctx, &ref, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		if ref.Group.IsUnknown() || ref.Kind.IsUnknown() || ref.Name.IsUnknown() || ref.Namespace.IsUnknown() || ref.SectionName.IsUnknown() {
			continue
		}
		refs = append(refs, ref)
	}
	parentMatches := func(left, right gatewayRouteParentRef) bool {
		if gatewayStringDefault(left.Group, gatewayv1Group) != gatewayStringDefault(right.Group, gatewayv1Group) ||
			gatewayStringDefault(left.Kind, "Gateway") != gatewayStringDefault(right.Kind, "Gateway") || left.Name.ValueString() != right.Name.ValueString() {
			return false
		}
		leftNamespace, rightNamespace := "", ""
		if !left.Namespace.IsNull() {
			leftNamespace = left.Namespace.ValueString()
		}
		if !right.Namespace.IsNull() {
			rightNamespace = right.Namespace.ValueString()
		}
		return leftNamespace == rightNamespace
	}
	section := func(ref gatewayRouteParentRef) (bool, string) {
		if ref.SectionName.IsNull() || ref.SectionName.ValueString() == "" {
			return false, ""
		}
		return true, ref.SectionName.ValueString()
	}
	sectionsMatch := func(left, right gatewayRouteParentRef) bool {
		leftSet, leftValue := section(left)
		rightSet, rightValue := section(right)
		return leftSet == rightSet && (!leftSet || leftValue == rightValue)
	}

	invalidConsistency, invalidUniqueness := false, false
	for leftIndex := range refs {
		for rightIndex := leftIndex + 1; rightIndex < len(refs); rightIndex++ {
			if !parentMatches(refs[leftIndex], refs[rightIndex]) {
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
			if parentMatches(refs[leftIndex], refs[rightIndex]) && sectionsMatch(refs[leftIndex], refs[rightIndex]) {
				matches++
			}
		}
		if matches != 1 {
			invalidUniqueness = true
		}
	}
	if invalidConsistency {
		diags.AddAttributeError(
			path.Root("spec").AtName("parent_refs"),
			fmt.Sprintf("Invalid %s parent references", kind),
			"When two or more parent_refs entries refer to the same parent, every one of them must set section_name.",
		)
	}
	if invalidUniqueness {
		diags.AddAttributeError(
			path.Root("spec").AtName("parent_refs"),
			fmt.Sprintf("Invalid %s parent references", kind),
			"section_name must be unique when two or more parent_refs entries refer to the same parent.",
		)
	}
}

// validateGatewayRouteBackendPort mirrors the Service-reference CEL rule and
// attaches its error to the backend port the user must provide.
func validateGatewayRouteBackendPort(ref gatewayRouteBackendObject, refPath path.Path, kind string, diags *diag.Diagnostics) {
	if ref.Group.IsUnknown() || ref.Kind.IsUnknown() || ref.Port.IsUnknown() {
		return
	}
	if gatewayStringDefault(ref.Group, "") == "" && gatewayStringDefault(ref.Kind, "Service") == "Service" && ref.Port.IsNull() {
		diags.AddAttributeError(
			refPath.AtName("port"),
			fmt.Sprintf("Missing %s backend port", kind),
			"port is required when the reference is to a Service (group \"\" and kind Service).",
		)
	}
}

// validateGatewayRouteHeaderNames mirrors list-map name uniqueness without case
// folding and keeps diagnostics on each later duplicate name.
func validateGatewayRouteHeaderNames(ctx context.Context, values types.List, listPath path.Path, field, kind string, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	seen := make(map[string]bool)
	for index, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var header gatewayRouteHeader
		d := object.As(ctx, &header, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() || header.Name.IsNull() || header.Name.IsUnknown() {
			continue
		}
		name := header.Name.ValueString()
		if seen[name] {
			diags.AddAttributeError(
				listPath.AtListIndex(index).AtName("name"),
				fmt.Sprintf("Duplicate %s name", kind),
				fmt.Sprintf("Each %s entry must have a unique name; %q is repeated.", field, name),
			)
		}
		seen[name] = true
	}
}

// validateGatewayRouteValueNames checks exact-string uniqueness for header and
// query-parameter matches while retaining the API's case-sensitive CEL key.
func validateGatewayRouteValueNames(ctx context.Context, values types.List, listPath path.Path, field, kind string, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	seen := make(map[string]bool)
	for index, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var match gatewayRouteValueMatch
		d := object.As(ctx, &match, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() || match.Name.IsNull() || match.Name.IsUnknown() {
			continue
		}
		name := match.Name.ValueString()
		if seen[name] {
			diags.AddAttributeError(
				listPath.AtListIndex(index).AtName("name"),
				fmt.Sprintf("Duplicate %s name", kind),
				fmt.Sprintf("Each %s entry must have a unique name; %q is repeated.", field, name),
			)
		}
		seen[name] = true
	}
}

// validateGatewayRouteFilterUnion mirrors the CEL rules that pair each filter
// type with exactly one member object. expectedMember maps a type to its
// member. An unknown member is skipped because it may still resolve either way.
func validateGatewayRouteFilterUnion(object types.Object, filterType types.String, members []string, expectedMember func(string) string, filterPath path.Path, kind string, diags *diag.Diagnostics) {
	if filterType.IsNull() || filterType.IsUnknown() {
		return
	}
	expected := expectedMember(filterType.ValueString())
	for _, member := range members {
		value, ok := object.Attributes()[member]
		if !ok || value.IsUnknown() {
			continue
		}
		if member == expected && value.IsNull() {
			diags.AddAttributeError(
				filterPath.AtName(member),
				fmt.Sprintf("Missing %s filter member", kind),
				fmt.Sprintf("A %s filter must set %s.", filterType.ValueString(), member),
			)
		} else if member != expected && !value.IsNull() {
			diags.AddAttributeError(
				filterPath.AtName(member),
				fmt.Sprintf("Unexpected %s filter member", kind),
				fmt.Sprintf("%s must not be set when the filter type is %s.", member, filterType.ValueString()),
			)
		}
	}
}

// validateGatewayRouteUniqueFilters mirrors the CEL rules that allow at most
// one filter of each listed type. It walks unique in order, so the diagnostics
// keep a stable order.
func validateGatewayRouteUniqueFilters(counts map[string]int, unique []string, listPath path.Path, kind string, diags *diag.Diagnostics) {
	for _, filterType := range unique {
		if counts[filterType] > 1 {
			diags.AddAttributeError(
				listPath,
				fmt.Sprintf("Duplicate %s filter", kind),
				fmt.Sprintf("A filters list may contain at most one %s filter.", filterType),
			)
		}
	}
}

// validateGatewayRouteHeaderModifier checks a request or response header
// modifier for duplicate header names, first in set and then in add.
func validateGatewayRouteHeaderModifier(ctx context.Context, value types.Object, modifierPath path.Path, kind string, diags *diag.Diagnostics) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	var modifier gatewayRouteHeaderModifier
	d := value.As(ctx, &modifier, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return
	}
	validateGatewayRouteHeaderNames(ctx, modifier.Set, modifierPath.AtName("set"), "set", kind, diags)
	validateGatewayRouteHeaderNames(ctx, modifier.Add, modifierPath.AtName("add"), "add", kind, diags)
}

// validateGatewayRouteMirror mirrors the request mirror CEL rules: percent and
// fraction are exclusive, and the numerator must not exceed the denominator.
// It then checks the mirror backend port like any other backend reference.
func validateGatewayRouteMirror(ctx context.Context, value types.Object, mirrorPath path.Path, kind string, diags *diag.Diagnostics) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	var mirror gatewayRouteMirror
	d := value.As(ctx, &mirror, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return
	}
	if !mirror.Percent.IsUnknown() && !mirror.Fraction.IsUnknown() && !mirror.Percent.IsNull() && !mirror.Fraction.IsNull() {
		diags.AddAttributeError(mirrorPath, fmt.Sprintf("Conflicting %s mirror settings", kind), "Only one of percent or fraction may be set.")
	}
	if !mirror.Fraction.IsNull() && !mirror.Fraction.IsUnknown() {
		var fraction gatewayRouteFraction
		d := mirror.Fraction.As(ctx, &fraction, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() && !fraction.Numerator.IsNull() && !fraction.Numerator.IsUnknown() && !fraction.Denominator.IsUnknown() {
			denominator := gatewayRouteInt64Default(fraction.Denominator, 100)
			if fraction.Numerator.ValueInt64() > denominator {
				diags.AddAttributeError(
					mirrorPath.AtName("fraction"),
					fmt.Sprintf("Invalid %s mirror fraction", kind),
					"numerator must be less than or equal to denominator, which defaults to 100.",
				)
			}
		}
	}
	if !mirror.BackendRef.IsNull() && !mirror.BackendRef.IsUnknown() {
		var backend gatewayRouteBackendObject
		d := mirror.BackendRef.As(ctx, &backend, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() {
			validateGatewayRouteBackendPort(backend, mirrorPath.AtName("backend_ref"), kind, diags)
		}
	}
}

// gatewayL4RouteRulesSchema is the single-rule schema shared by TLSRoute, TCPRoute, and UDPRoute.
func gatewayL4RouteRulesSchema() schema.ListNestedAttribute {
	rules := gatewayList(map[string]schema.Attribute{
		"name":         gatewayRouteSectionName(),
		"backend_refs": gatewayList(gatewayRouteBackendRefAttributes(), true, 1, 16),
	}, true, 1, 1)
	rules.Description = "Exactly one rule."
	return rules
}

func gatewayL4RouteRuleTypes() map[string]attr.Type {
	return gatewayL4RouteRulesSchema().GetType().(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

func gatewayL4RouteBackendRefTypes() map[string]attr.Type {
	return gatewayL4RouteRuleTypes()["backend_refs"].(types.ListType).ElemType.(types.ObjectType).AttrTypes
}

type gatewayL4RouteRule struct {
	Name        types.String `tfsdk:"name"`
	BackendRefs types.List   `tfsdk:"backend_refs"`
}

type gatewayL4RouteBackendRef struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Port      types.Int64  `tfsdk:"port"`
	Weight    types.Int64  `tfsdk:"weight"`
}

// gatewayL4RouteAPIRule is a read-only neutral view; per-element conversions share BackendRefs.
type gatewayL4RouteAPIRule struct {
	Name        *gatewayv1.SectionName
	BackendRefs []gatewayv1.BackendRef
}

type gatewayL4RouteRuleType interface {
	gatewayv1.TLSRouteRule | gatewayv1.TCPRouteRule | gatewayv1.UDPRouteRule
}

func expandGatewayL4RouteRules[R gatewayL4RouteRuleType](ctx context.Context, values types.List, diags *diag.Diagnostics) []R {
	if values.IsNull() || values.IsUnknown() {
		return nil
	}

	var rules []gatewayL4RouteRule
	diags.Append(values.ElementsAs(ctx, &rules, false)...)
	if diags.HasError() {
		return nil
	}

	out := make([]R, len(rules))
	for index, rule := range rules {
		var name *gatewayv1.SectionName
		if !rule.Name.IsNull() && !rule.Name.IsUnknown() {
			if value := rule.Name.ValueString(); value != "" {
				sectionName := gatewayv1.SectionName(value)
				name = &sectionName
			}
		}

		var backendRefs []gatewayv1.BackendRef
		if !rule.BackendRefs.IsNull() && !rule.BackendRefs.IsUnknown() {
			var backends []gatewayL4RouteBackendRef
			diags.Append(rule.BackendRefs.ElementsAs(ctx, &backends, false)...)
			if diags.HasError() {
				return nil
			}
			backendRefs = make([]gatewayv1.BackendRef, 0, len(backends))
			for _, backend := range backends {
				backendRefs = append(backendRefs, expandGatewayRouteBackendRef(gatewayRouteBackendObject{
					Group: backend.Group, Kind: backend.Kind, Name: backend.Name, Namespace: backend.Namespace, Port: backend.Port,
				}, backend.Weight))
			}
		}

		out[index] = R(gatewayL4RouteAPIRule{Name: name, BackendRefs: backendRefs})
	}
	return out
}

func flattenGatewayL4RouteRules[R gatewayL4RouteRuleType](ctx context.Context, rules []R, diags *diag.Diagnostics) types.List {
	out := make([]gatewayL4RouteRule, 0, len(rules))
	for _, rule := range rules {
		apiRule := gatewayL4RouteAPIRule(rule)
		name := types.StringNull()
		if apiRule.Name != nil {
			name = types.StringValue(string(*apiRule.Name))
		}

		backendRefs := make([]gatewayL4RouteBackendRef, 0, len(apiRule.BackendRefs))
		for _, ref := range apiRule.BackendRefs {
			backend, weight := flattenGatewayRouteBackendRef(ref)
			backendRefs = append(backendRefs, gatewayL4RouteBackendRef{
				Group: backend.Group, Kind: backend.Kind, Name: backend.Name, Namespace: backend.Namespace,
				Port: backend.Port, Weight: weight,
			})
		}
		backendRefsList := gatewayObjects(ctx, gatewayL4RouteBackendRefTypes(), backendRefs, diags)
		out = append(out, gatewayL4RouteRule{Name: name, BackendRefs: backendRefsList})
	}

	list := gatewayObjects(ctx, gatewayL4RouteRuleTypes(), out, diags)
	return gatewayPreserveEmptyList(list, nil)
}

func validateGatewayL4RouteRules(ctx context.Context, values types.List, kind string, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}

	for ruleIndex, value := range values.Elements() {
		ruleObject, ok := value.(types.Object)
		if !ok || ruleObject.IsNull() || ruleObject.IsUnknown() {
			continue
		}
		var rule gatewayL4RouteRule
		d := ruleObject.As(ctx, &rule, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() || rule.BackendRefs.IsNull() || rule.BackendRefs.IsUnknown() {
			continue
		}

		for backendIndex, backendValue := range rule.BackendRefs.Elements() {
			backendObject, ok := backendValue.(types.Object)
			if !ok || backendObject.IsNull() || backendObject.IsUnknown() {
				continue
			}
			var backend gatewayL4RouteBackendRef
			d := backendObject.As(ctx, &backend, basetypes.ObjectAsOptions{})
			diags.Append(d...)
			if d.HasError() {
				continue
			}
			backendPath := path.Root("spec").AtName("rules").AtListIndex(ruleIndex).AtName("backend_refs").AtListIndex(backendIndex)
			validateGatewayRouteBackendPort(gatewayRouteBackendObject{
				Group: backend.Group, Kind: backend.Kind, Name: backend.Name, Namespace: backend.Namespace, Port: backend.Port,
			}, backendPath, kind, diags)
		}
	}
}
