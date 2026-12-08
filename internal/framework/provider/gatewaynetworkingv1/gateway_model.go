// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type gatewayModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *gatewaySpec                     `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type gatewaySpec struct {
	GatewayClassName types.String `tfsdk:"gateway_class_name"`
	Listeners        types.List   `tfsdk:"listeners"`
	Addresses        types.List   `tfsdk:"addresses"`
	Infrastructure   types.Object `tfsdk:"infrastructure"`
	AllowedListeners types.Object `tfsdk:"allowed_listeners"`
	TLS              types.Object `tfsdk:"tls"`
}

type gatewayListener struct {
	Name          types.String `tfsdk:"name"`
	Hostname      types.String `tfsdk:"hostname"`
	Port          types.Int64  `tfsdk:"port"`
	Protocol      types.String `tfsdk:"protocol"`
	TLS           types.Object `tfsdk:"tls"`
	AllowedRoutes types.Object `tfsdk:"allowed_routes"`
}

type gatewayListenerTLS struct {
	Mode            types.String `tfsdk:"mode"`
	CertificateRefs types.List   `tfsdk:"certificate_refs"`
	Options         types.Map    `tfsdk:"options"`
}

type gatewayReference struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}

type gatewayRouteKind struct {
	Group types.String `tfsdk:"group"`
	Kind  types.String `tfsdk:"kind"`
}

type gatewayNamespaces struct {
	From     types.String `tfsdk:"from"`
	Selector types.Object `tfsdk:"selector"`
}

type gatewaySelector struct {
	MatchLabels      types.Map  `tfsdk:"match_labels"`
	MatchExpressions types.List `tfsdk:"match_expressions"`
}

type gatewayMatchExpression struct {
	Key      types.String `tfsdk:"key"`
	Operator types.String `tfsdk:"operator"`
	Values   types.List   `tfsdk:"values"`
}

type gatewayAllowedRoutes struct {
	Namespaces types.Object `tfsdk:"namespaces"`
	Kinds      types.List   `tfsdk:"kinds"`
}

type gatewayAllowedListeners struct {
	Namespaces types.Object `tfsdk:"namespaces"`
}

type gatewayAddress struct {
	Type  types.String `tfsdk:"type"`
	Value types.String `tfsdk:"value"`
}

type gatewayInfrastructure struct {
	Labels        types.Map    `tfsdk:"labels"`
	Annotations   types.Map    `tfsdk:"annotations"`
	ParametersRef types.Object `tfsdk:"parameters_ref"`
}

type gatewayParametersRef struct {
	Group types.String `tfsdk:"group"`
	Kind  types.String `tfsdk:"kind"`
	Name  types.String `tfsdk:"name"`
}

type gatewayTLS struct {
	Backend  types.Object `tfsdk:"backend"`
	Frontend types.Object `tfsdk:"frontend"`
}

type gatewayBackendTLS struct {
	ClientCertificateRef types.Object `tfsdk:"client_certificate_ref"`
}

type gatewayFrontendTLS struct {
	Default types.Object `tfsdk:"default"`
	PerPort types.List   `tfsdk:"per_port"`
}

type gatewayTLSConfig struct {
	Validation types.Object `tfsdk:"validation"`
}

type gatewayTLSValidation struct {
	CACertificateRefs types.List   `tfsdk:"ca_certificate_refs"`
	Mode              types.String `tfsdk:"mode"`
}

type gatewayTLSPort struct {
	Port types.Int64  `tfsdk:"port"`
	TLS  types.Object `tfsdk:"tls"`
}

var (
	gatewayReferenceTypes = map[string]attr.Type{
		"group": types.StringType, "kind": types.StringType, "name": types.StringType, "namespace": types.StringType,
	}
	gatewayKindTypes       = map[string]attr.Type{"group": types.StringType, "kind": types.StringType}
	gatewayExpressionTypes = map[string]attr.Type{
		"key": types.StringType, "operator": types.StringType, "values": types.ListType{ElemType: types.StringType},
	}
	gatewaySelectorTypes = map[string]attr.Type{
		"match_labels":      types.MapType{ElemType: types.StringType},
		"match_expressions": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayExpressionTypes}},
	}
	gatewayNamespaceTypes = map[string]attr.Type{
		"from": types.StringType, "selector": types.ObjectType{AttrTypes: gatewaySelectorTypes},
	}
	gatewayAllowedRoutesTypes = map[string]attr.Type{
		"namespaces": types.ObjectType{AttrTypes: gatewayNamespaceTypes},
		"kinds":      types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayKindTypes}},
	}
	gatewayAllowedListenersTypes = map[string]attr.Type{"namespaces": types.ObjectType{AttrTypes: gatewayNamespaceTypes}}
	gatewayListenerTLSTypes      = map[string]attr.Type{
		"mode":             types.StringType,
		"certificate_refs": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayReferenceTypes}},
		"options":          types.MapType{ElemType: types.StringType},
	}
	gatewayListenerTypes = map[string]attr.Type{
		"name": types.StringType, "hostname": types.StringType, "port": types.Int64Type, "protocol": types.StringType,
		"tls":            types.ObjectType{AttrTypes: gatewayListenerTLSTypes},
		"allowed_routes": types.ObjectType{AttrTypes: gatewayAllowedRoutesTypes},
	}
	gatewayAddressTypes        = map[string]attr.Type{"type": types.StringType, "value": types.StringType}
	gatewayParametersTypes     = map[string]attr.Type{"group": types.StringType, "kind": types.StringType, "name": types.StringType}
	gatewayInfrastructureTypes = map[string]attr.Type{
		"labels": types.MapType{ElemType: types.StringType}, "annotations": types.MapType{ElemType: types.StringType},
		"parameters_ref": types.ObjectType{AttrTypes: gatewayParametersTypes},
	}
	gatewayValidationTypes = map[string]attr.Type{
		"ca_certificate_refs": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayReferenceTypes}},
		"mode":                types.StringType,
	}
	gatewayTLSConfigTypes   = map[string]attr.Type{"validation": types.ObjectType{AttrTypes: gatewayValidationTypes}}
	gatewayTLSPortTypes     = map[string]attr.Type{"port": types.Int64Type, "tls": types.ObjectType{AttrTypes: gatewayTLSConfigTypes}}
	gatewayFrontendTLSTypes = map[string]attr.Type{
		"default":  types.ObjectType{AttrTypes: gatewayTLSConfigTypes},
		"per_port": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayTLSPortTypes}},
	}
	gatewayBackendTLSTypes = map[string]attr.Type{"client_certificate_ref": types.ObjectType{AttrTypes: gatewayReferenceTypes}}
	gatewayTLSTypes        = map[string]attr.Type{
		"backend": types.ObjectType{AttrTypes: gatewayBackendTLSTypes}, "frontend": types.ObjectType{AttrTypes: gatewayFrontendTLSTypes},
	}
	gatewayListenerStatusTypes = map[string]attr.Type{
		"name": types.StringType, "attached_routes": types.Int64Type,
		"supported_kinds": types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayKindTypes}},
		"conditions":      types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
	}
	gatewayStatusTypes = map[string]attr.Type{
		"addresses":              types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayAddressTypes}},
		"conditions":             types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
		"listeners":              types.ListType{ElemType: types.ObjectType{AttrTypes: gatewayListenerStatusTypes}},
		"attached_listener_sets": types.Int64Type,
	}
)

// gatewayDefaultAllowedRoutes supplies the object default when Kubernetes
// materializes allowedRoutes that was omitted from configuration.
func gatewayDefaultAllowedRoutes() types.Object {
	return types.ObjectValueMust(gatewayAllowedRoutesTypes, map[string]attr.Value{
		"namespaces": types.ObjectValueMust(gatewayNamespaceTypes, map[string]attr.Value{
			"from": types.StringValue("Same"), "selector": types.ObjectNull(gatewaySelectorTypes),
		}),
		"kinds": types.ListNull(types.ObjectType{AttrTypes: gatewayKindTypes}),
	})
}

// gatewayDecode leaves null or unknown objects absent and appends conversion
// diagnostics before a known nested value is used.
func gatewayDecode(ctx context.Context, value types.Object, target interface{}, diags *diag.Diagnostics) bool {
	if value.IsNull() || value.IsUnknown() {
		return false
	}
	diags.Append(value.As(ctx, target, basetypes.ObjectAsOptions{})...)
	return !diags.HasError()
}

// gatewayObject centralizes typed object construction and retains conversion
// diagnostics.
func gatewayObject(ctx context.Context, attributes map[string]attr.Type, model interface{}, diags *diag.Diagnostics) types.Object {
	value, d := types.ObjectValueFrom(ctx, attributes, model)
	diags.Append(d...)
	return value
}

// gatewayObjects builds a typed list of objects and appends any conversion
// diagnostics.
func gatewayObjects(ctx context.Context, attributes map[string]attr.Type, models interface{}, diags *diag.Diagnostics) types.List {
	value, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: attributes}, models)
	diags.Append(d...)
	return value
}

// gatewayStringDefault uses the fallback for a null string and otherwise
// returns its value.
func gatewayStringDefault(value types.String, fallback string) string {
	if value.IsNull() {
		return fallback
	}
	return value.ValueString()
}

// secret applies the API defaults for omitted Secret group/kind and leaves an
// omitted namespace unset.
func (r gatewayReference) secret() gatewayv1.SecretObjectReference {
	group, kind := gatewayv1.Group(gatewayStringDefault(r.Group, "")), gatewayv1.Kind(gatewayStringDefault(r.Kind, "Secret"))
	out := gatewayv1.SecretObjectReference{Group: &group, Kind: &kind, Name: gatewayv1.ObjectName(r.Name.ValueString())}
	if !r.Namespace.IsNull() {
		ns := gatewayv1.Namespace(r.Namespace.ValueString())
		out.Namespace = &ns
	}
	return out
}

// object converts an explicitly typed reference while preserving an omitted
// namespace as a nil API pointer.
func (r gatewayReference) object() gatewayv1.ObjectReference {
	out := gatewayv1.ObjectReference{Group: gatewayv1.Group(r.Group.ValueString()), Kind: gatewayv1.Kind(r.Kind.ValueString()), Name: gatewayv1.ObjectName(r.Name.ValueString())}
	if !r.Namespace.IsNull() {
		ns := gatewayv1.Namespace(r.Namespace.ValueString())
		out.Namespace = &ns
	}
	return out
}

// expandGatewaySelector converts a known Terraform selector to Kubernetes
// label-selector fields; absent or unknown selectors remain unset.
func expandGatewaySelector(ctx context.Context, value types.Object, diags *diag.Diagnostics) *metav1.LabelSelector {
	var model gatewaySelector
	if !gatewayDecode(ctx, value, &model, diags) {
		return nil
	}
	out := &metav1.LabelSelector{}
	diags.Append(model.MatchLabels.ElementsAs(ctx, &out.MatchLabels, false)...)
	var expressions []gatewayMatchExpression
	diags.Append(model.MatchExpressions.ElementsAs(ctx, &expressions, false)...)
	for _, expression := range expressions {
		item := metav1.LabelSelectorRequirement{Key: expression.Key.ValueString(), Operator: metav1.LabelSelectorOperator(expression.Operator.ValueString())}
		diags.Append(expression.Values.ElementsAs(ctx, &item.Values, false)...)
		out.MatchExpressions = append(out.MatchExpressions, item)
	}
	return out
}

// expandGatewayNamespaces preserves the configured From policy and uses the
// caller's API-specific fallback when that value is null.
func expandGatewayNamespaces(ctx context.Context, value types.Object, fallback string, diags *diag.Diagnostics) (*gatewayv1.FromNamespaces, *metav1.LabelSelector) {
	model := gatewayNamespaces{From: types.StringValue(fallback), Selector: types.ObjectNull(gatewaySelectorTypes)}
	gatewayDecode(ctx, value, &model, diags)
	from := gatewayv1.FromNamespaces(gatewayStringDefault(model.From, fallback))
	return &from, expandGatewaySelector(ctx, model.Selector, diags)
}

// expandGatewayKinds converts allowed route kinds and supplies the Gateway
// API group when an entry omits its group.
func expandGatewayKinds(ctx context.Context, value types.List, diags *diag.Diagnostics) []gatewayv1.RouteGroupKind {
	var models []gatewayRouteKind
	diags.Append(value.ElementsAs(ctx, &models, false)...)
	var out []gatewayv1.RouteGroupKind
	for _, model := range models {
		group := gatewayv1.Group(gatewayStringDefault(model.Group, gatewayv1Group))
		out = append(out, gatewayv1.RouteGroupKind{Group: &group, Kind: gatewayv1.Kind(model.Kind.ValueString())})
	}
	return out
}

// expandGatewayTLSConfig converts frontend validation and CA references,
// defaulting an omitted validation mode to AllowValidOnly.
func expandGatewayTLSConfig(ctx context.Context, value types.Object, diags *diag.Diagnostics) gatewayv1.TLSConfig {
	out := gatewayv1.TLSConfig{}
	var model gatewayTLSConfig
	if !gatewayDecode(ctx, value, &model, diags) {
		return out
	}
	var validation gatewayTLSValidation
	if gatewayDecode(ctx, model.Validation, &validation, diags) {
		out.Validation = &gatewayv1.FrontendTLSValidation{Mode: gatewayv1.FrontendValidationModeType(gatewayStringDefault(validation.Mode, "AllowValidOnly"))}
		var refs []gatewayReference
		diags.Append(validation.CACertificateRefs.ElementsAs(ctx, &refs, false)...)
		for _, ref := range refs {
			out.Validation.CACertificateRefs = append(out.Validation.CACertificateRefs, ref.object())
		}
	}
	return out
}

// expand converts a fully known Terraform spec to Gateway API types; unknown
// nested values are rejected rather than silently sent as zero values.
func (s gatewaySpec) expand(ctx context.Context) (gatewayv1.GatewaySpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	// Expansion consumes a resolved plan; reject unknowns instead of silently
	// turning a reference or port into an empty string or zero.
	value := gatewayObject(ctx, gatewaySpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.GatewaySpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown Gateway specification", "Gateway expansion requires a fully known specification.")
		return gatewayv1.GatewaySpec{}, diags
	}
	out := gatewayv1.GatewaySpec{GatewayClassName: gatewayv1.ObjectName(s.GatewayClassName.ValueString())}
	out.Listeners = expandGatewayListeners(ctx, s.Listeners, &diags)
	var addresses []gatewayAddress
	diags.Append(s.Addresses.ElementsAs(ctx, &addresses, false)...)
	for _, address := range addresses {
		typ := gatewayv1.AddressType(gatewayStringDefault(address.Type, "IPAddress"))
		out.Addresses = append(out.Addresses, gatewayv1.GatewaySpecAddress{Type: &typ, Value: address.Value.ValueString()})
	}
	var infrastructure gatewayInfrastructure
	if gatewayDecode(ctx, s.Infrastructure, &infrastructure, &diags) {
		out.Infrastructure = &gatewayv1.GatewayInfrastructure{}
		var labels, annotations map[string]string
		diags.Append(infrastructure.Labels.ElementsAs(ctx, &labels, false)...)
		diags.Append(infrastructure.Annotations.ElementsAs(ctx, &annotations, false)...)
		if labels != nil {
			out.Infrastructure.Labels = make(map[gatewayv1.LabelKey]gatewayv1.LabelValue, len(labels))
			for key, value := range labels {
				out.Infrastructure.Labels[gatewayv1.LabelKey(key)] = gatewayv1.LabelValue(value)
			}
		}
		if annotations != nil {
			out.Infrastructure.Annotations = make(map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue, len(annotations))
			for key, value := range annotations {
				out.Infrastructure.Annotations[gatewayv1.AnnotationKey(key)] = gatewayv1.AnnotationValue(value)
			}
		}
		var ref gatewayParametersRef
		if gatewayDecode(ctx, infrastructure.ParametersRef, &ref, &diags) {
			out.Infrastructure.ParametersRef = &gatewayv1.LocalParametersReference{Group: gatewayv1.Group(ref.Group.ValueString()), Kind: gatewayv1.Kind(ref.Kind.ValueString()), Name: ref.Name.ValueString()}
		}
	}
	var allowed gatewayAllowedListeners
	if gatewayDecode(ctx, s.AllowedListeners, &allowed, &diags) {
		from, selector := expandGatewayNamespaces(ctx, allowed.Namespaces, "None", &diags)
		out.AllowedListeners = &gatewayv1.AllowedListeners{Namespaces: &gatewayv1.ListenerNamespaces{From: from, Selector: selector}}
	}
	var tls gatewayTLS
	if gatewayDecode(ctx, s.TLS, &tls, &diags) {
		out.TLS = &gatewayv1.GatewayTLSConfig{}
		var backend gatewayBackendTLS
		if gatewayDecode(ctx, tls.Backend, &backend, &diags) {
			out.TLS.Backend = &gatewayv1.GatewayBackendTLS{}
			var ref gatewayReference
			if gatewayDecode(ctx, backend.ClientCertificateRef, &ref, &diags) {
				value := ref.secret()
				out.TLS.Backend.ClientCertificateRef = &value
			}
		}
		var frontend gatewayFrontendTLS
		if gatewayDecode(ctx, tls.Frontend, &frontend, &diags) {
			out.TLS.Frontend = &gatewayv1.FrontendTLSConfig{Default: expandGatewayTLSConfig(ctx, frontend.Default, &diags)}
			var ports []gatewayTLSPort
			diags.Append(frontend.PerPort.ElementsAs(ctx, &ports, false)...)
			for _, port := range ports {
				out.TLS.Frontend.PerPort = append(out.TLS.Frontend.PerPort, gatewayv1.TLSPortConfig{Port: gatewayv1.PortNumber(port.Port.ValueInt64()), TLS: expandGatewayTLSConfig(ctx, port.TLS, &diags)})
			}
		}
	}
	return out, diags
}

func expandGatewayListeners(ctx context.Context, list types.List, diags *diag.Diagnostics) []gatewayv1.Listener {
	var listeners []gatewayListener
	diags.Append(list.ElementsAs(ctx, &listeners, false)...)
	var out []gatewayv1.Listener
	for _, listener := range listeners {
		item := gatewayv1.Listener{Name: gatewayv1.SectionName(listener.Name.ValueString()), Port: gatewayv1.PortNumber(listener.Port.ValueInt64()), Protocol: gatewayv1.ProtocolType(listener.Protocol.ValueString())}
		if !listener.Hostname.IsNull() {
			hostname := gatewayv1.Hostname(listener.Hostname.ValueString())
			item.Hostname = &hostname
		}
		routes := gatewayAllowedRoutes{Namespaces: types.ObjectNull(gatewayNamespaceTypes), Kinds: types.ListNull(types.ObjectType{AttrTypes: gatewayKindTypes})}
		gatewayDecode(ctx, listener.AllowedRoutes, &routes, diags)
		from, selector := expandGatewayNamespaces(ctx, routes.Namespaces, "Same", diags)
		item.AllowedRoutes = &gatewayv1.AllowedRoutes{Namespaces: &gatewayv1.RouteNamespaces{From: from, Selector: selector}, Kinds: expandGatewayKinds(ctx, routes.Kinds, diags)}
		var tls gatewayListenerTLS
		if gatewayDecode(ctx, listener.TLS, &tls, diags) {
			mode := gatewayv1.TLSModeType(gatewayStringDefault(tls.Mode, "Terminate"))
			item.TLS = &gatewayv1.ListenerTLSConfig{Mode: &mode}
			var refs []gatewayReference
			diags.Append(tls.CertificateRefs.ElementsAs(ctx, &refs, false)...)
			for _, ref := range refs {
				item.TLS.CertificateRefs = append(item.TLS.CertificateRefs, ref.secret())
			}
			var options map[string]string
			diags.Append(tls.Options.ElementsAs(ctx, &options, false)...)
			if options != nil {
				item.TLS.Options = make(map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue, len(options))
				for key, value := range options {
					item.TLS.Options[gatewayv1.AnnotationKey(key)] = gatewayv1.AnnotationValue(value)
				}
			}
		}
		out = append(out, item)
	}
	return out
}

// gatewayPriorAttribute retrieves a named prior value so flatteners can retain
// user-visible null-versus-empty choices.
func gatewayPriorAttribute(prior types.Object, name string) attr.Value {
	return prior.Attributes()[name]
}

// gatewayPriorObject returns the prior nested object or a schema-typed null
// object when no compatible value is present.
func gatewayPriorObject(prior types.Object, name string, attributes map[string]attr.Type) types.Object {
	if value, ok := gatewayPriorAttribute(prior, name).(types.Object); ok {
		return value
	}
	return types.ObjectNull(attributes)
}

// gatewayPriorList returns the prior list or a correctly typed null list when
// state has no compatible value for that attribute.
func gatewayPriorList(prior types.Object, name string, element attr.Type) types.List {
	if value, ok := gatewayPriorAttribute(prior, name).(types.List); ok {
		return value
	}
	return types.ListNull(element)
}

// gatewayPriorIndex returns a compatible prior object at the same list index,
// or a typed null object when that index is unavailable.
func gatewayPriorIndex(prior types.List, index int, attributes map[string]attr.Type) types.Object {
	if index < len(prior.Elements()) {
		if value, ok := prior.Elements()[index].(types.Object); ok {
			return value
		}
	}
	return types.ObjectNull(attributes)
}

// gatewayPreserveEmptyList keeps an empty list only when prior state was
// explicitly empty; otherwise empty API output is represented as null.
func gatewayPreserveEmptyList(value types.List, prior attr.Value) types.List {
	if len(value.Elements()) == 0 {
		if previous, ok := prior.(types.List); ok && !previous.IsNull() && !previous.IsUnknown() && len(previous.Elements()) == 0 {
			return types.ListValueMust(value.ElementType(context.Background()), []attr.Value{})
		}
		return types.ListNull(value.ElementType(context.Background()))
	}
	return value
}

// gatewayMap represents an empty API map as null unless prior state explicitly
// contained an empty map, preserving Terraform's null-versus-empty distinction.
func gatewayMap(ctx context.Context, values map[string]string, prior attr.Value, diags *diag.Diagnostics) types.Map {
	if len(values) == 0 {
		if previous, ok := prior.(types.Map); !ok || previous.IsNull() || previous.IsUnknown() || len(previous.Elements()) != 0 {
			return types.MapNull(types.StringType)
		}
		values = map[string]string{}
	}
	value, d := types.MapValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return value
}

// flattenGatewaySelector maps API selector fields back to Terraform while
// preserving prior null-versus-empty values for labels and expressions.
func flattenGatewaySelector(ctx context.Context, selector *metav1.LabelSelector, prior types.Object, diags *diag.Diagnostics) types.Object {
	if selector == nil {
		return types.ObjectNull(gatewaySelectorTypes)
	}
	priorExpressions := gatewayPriorList(prior, "match_expressions", types.ObjectType{AttrTypes: gatewayExpressionTypes})
	expressions := make([]gatewayMatchExpression, 0, len(selector.MatchExpressions))
	for index, expression := range selector.MatchExpressions {
		values, d := types.ListValueFrom(ctx, types.StringType, expression.Values)
		diags.Append(d...)
		previous := gatewayPriorIndex(priorExpressions, index, gatewayExpressionTypes)
		expressions = append(expressions, gatewayMatchExpression{
			Key: types.StringValue(expression.Key), Operator: types.StringValue(string(expression.Operator)),
			Values: gatewayPreserveEmptyList(values, gatewayPriorAttribute(previous, "values")),
		})
	}
	model := gatewaySelector{
		MatchLabels:      gatewayMap(ctx, selector.MatchLabels, gatewayPriorAttribute(prior, "match_labels"), diags),
		MatchExpressions: gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayExpressionTypes, expressions, diags), priorExpressions),
	}
	return gatewayObject(ctx, gatewaySelectorTypes, model, diags)
}

// flattenGatewayNamespaces applies the API-specific fallback when From is
// absent and rebuilds the selector using prior state for null/empty handling.
func flattenGatewayNamespaces(ctx context.Context, from *gatewayv1.FromNamespaces, selector *metav1.LabelSelector, fallback string, prior types.Object, diags *diag.Diagnostics) types.Object {
	value := fallback
	if from != nil {
		value = string(*from)
	}
	return gatewayObject(ctx, gatewayNamespaceTypes, gatewayNamespaces{
		From:     types.StringValue(value),
		Selector: flattenGatewaySelector(ctx, selector, gatewayPriorObject(prior, "selector", gatewaySelectorTypes), diags),
	}, diags)
}

// flattenGatewayKinds makes an omitted route-kind group explicit as the
// Gateway API group when returning the observed list to Terraform.
func flattenGatewayKinds(ctx context.Context, kinds []gatewayv1.RouteGroupKind, diags *diag.Diagnostics) types.List {
	models := make([]gatewayRouteKind, 0, len(kinds))
	for _, kind := range kinds {
		group := gatewayv1Group
		if kind.Group != nil {
			group = string(*kind.Group)
		}
		models = append(models, gatewayRouteKind{Group: types.StringValue(group), Kind: types.StringValue(string(kind.Kind))})
	}
	return gatewayObjects(ctx, gatewayKindTypes, models, diags)
}

// flattenGatewaySecret restores the API defaults for an omitted Secret group
// or kind before building the Terraform reference value.
func flattenGatewaySecret(ref gatewayv1.SecretObjectReference) gatewayReference {
	group, kind := "", "Secret"
	if ref.Group != nil {
		group = string(*ref.Group)
	}
	if ref.Kind != nil {
		kind = string(*ref.Kind)
	}
	return flattenGatewayReference(gatewayv1.Group(group), gatewayv1.Kind(kind), ref.Name, ref.Namespace)
}

// flattenGatewayReference maps API reference fields to Terraform and keeps an
// absent namespace null rather than converting it to an empty string.
func flattenGatewayReference(group gatewayv1.Group, kind gatewayv1.Kind, name gatewayv1.ObjectName, namespace *gatewayv1.Namespace) gatewayReference {
	model := gatewayReference{Group: types.StringValue(string(group)), Kind: types.StringValue(string(kind)), Name: types.StringValue(string(name)), Namespace: types.StringNull()}
	if namespace != nil {
		model.Namespace = types.StringValue(string(*namespace))
	}
	return model
}

// flattenGatewayTLSConfig reconstructs frontend validation values, applying
// AllowValidOnly when the API returns an empty mode.
func flattenGatewayTLSConfig(ctx context.Context, config gatewayv1.TLSConfig, diags *diag.Diagnostics) types.Object {
	model := gatewayTLSConfig{Validation: types.ObjectNull(gatewayValidationTypes)}
	if config.Validation != nil {
		refs := make([]gatewayReference, 0, len(config.Validation.CACertificateRefs))
		for _, ref := range config.Validation.CACertificateRefs {
			refs = append(refs, flattenGatewayReference(ref.Group, ref.Kind, ref.Name, ref.Namespace))
		}
		mode := string(config.Validation.Mode)
		if mode == "" {
			mode = "AllowValidOnly"
		}
		model.Validation = gatewayObject(ctx, gatewayValidationTypes, gatewayTLSValidation{
			CACertificateRefs: gatewayObjects(ctx, gatewayReferenceTypes, refs, diags), Mode: types.StringValue(mode),
		}, diags)
	}
	return gatewayObject(ctx, gatewayTLSConfigTypes, model, diags)
}

// flattenGatewaySpec converts the API spec to Terraform values, using prior
// state to retain map-list ordering and null-versus-empty intent.
func flattenGatewaySpec(ctx context.Context, spec gatewayv1.GatewaySpec, prior *gatewaySpec) (gatewaySpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	previous := gatewaySpec{
		Listeners:        types.ListNull(types.ObjectType{AttrTypes: gatewayListenerTypes}),
		Addresses:        types.ListNull(types.ObjectType{AttrTypes: gatewayAddressTypes}),
		Infrastructure:   types.ObjectNull(gatewayInfrastructureTypes),
		AllowedListeners: types.ObjectNull(gatewayAllowedListenersTypes),
		TLS:              types.ObjectNull(gatewayTLSTypes),
	}
	if prior != nil {
		previous = *prior
	}
	out := gatewaySpec{
		GatewayClassName: types.StringValue(string(spec.GatewayClassName)),
		Infrastructure:   types.ObjectNull(gatewayInfrastructureTypes),
		AllowedListeners: types.ObjectNull(gatewayAllowedListenersTypes),
		TLS:              types.ObjectNull(gatewayTLSTypes),
	}
	out.Listeners = flattenGatewayListeners(ctx, spec.Listeners, previous.Listeners, &diags)
	addresses := make([]gatewayAddress, 0, len(spec.Addresses))
	for index, address := range spec.Addresses {
		typ := "IPAddress"
		if address.Type != nil {
			typ = string(*address.Type)
		}
		value := types.StringValue(address.Value)
		if address.Value == "" {
			p := gatewayPriorIndex(previous.Addresses, index, gatewayAddressTypes)
			if old, ok := gatewayPriorAttribute(p, "value").(types.String); !ok || old.IsNull() || old.IsUnknown() || old.ValueString() != "" {
				value = types.StringNull()
			}
		}
		addresses = append(addresses, gatewayAddress{Type: types.StringValue(typ), Value: value})
	}
	out.Addresses = gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayAddressTypes, addresses, &diags), previous.Addresses)
	if spec.Infrastructure != nil {
		labels := make(map[string]string, len(spec.Infrastructure.Labels))
		for key, value := range spec.Infrastructure.Labels {
			labels[string(key)] = string(value)
		}
		annotations := make(map[string]string, len(spec.Infrastructure.Annotations))
		for key, value := range spec.Infrastructure.Annotations {
			annotations[string(key)] = string(value)
		}
		model := gatewayInfrastructure{
			Labels:        gatewayMap(ctx, labels, gatewayPriorAttribute(previous.Infrastructure, "labels"), &diags),
			Annotations:   gatewayMap(ctx, annotations, gatewayPriorAttribute(previous.Infrastructure, "annotations"), &diags),
			ParametersRef: types.ObjectNull(gatewayParametersTypes),
		}
		if ref := spec.Infrastructure.ParametersRef; ref != nil {
			model.ParametersRef = gatewayObject(ctx, gatewayParametersTypes, gatewayParametersRef{
				Group: types.StringValue(string(ref.Group)), Kind: types.StringValue(string(ref.Kind)), Name: types.StringValue(ref.Name),
			}, &diags)
		}
		out.Infrastructure = gatewayObject(ctx, gatewayInfrastructureTypes, model, &diags)
	}
	if spec.AllowedListeners != nil {
		ns := spec.AllowedListeners.Namespaces
		if ns == nil {
			ns = &gatewayv1.ListenerNamespaces{}
		}
		out.AllowedListeners = gatewayObject(ctx, gatewayAllowedListenersTypes, gatewayAllowedListeners{
			Namespaces: flattenGatewayNamespaces(ctx, ns.From, ns.Selector, "None", gatewayPriorObject(previous.AllowedListeners, "namespaces", gatewayNamespaceTypes), &diags),
		}, &diags)
	}
	if spec.TLS != nil {
		model := gatewayTLS{Backend: types.ObjectNull(gatewayBackendTLSTypes), Frontend: types.ObjectNull(gatewayFrontendTLSTypes)}
		if spec.TLS.Backend != nil {
			backend := gatewayBackendTLS{ClientCertificateRef: types.ObjectNull(gatewayReferenceTypes)}
			if spec.TLS.Backend.ClientCertificateRef != nil {
				backend.ClientCertificateRef = gatewayObject(ctx, gatewayReferenceTypes, flattenGatewaySecret(*spec.TLS.Backend.ClientCertificateRef), &diags)
			}
			model.Backend = gatewayObject(ctx, gatewayBackendTLSTypes, backend, &diags)
		}
		if spec.TLS.Frontend != nil {
			p := gatewayPriorObject(previous.TLS, "frontend", gatewayFrontendTLSTypes)
			priorPorts := gatewayPriorList(p, "per_port", types.ObjectType{AttrTypes: gatewayTLSPortTypes})
			ports := make([]gatewayTLSPort, 0, len(spec.TLS.Frontend.PerPort))
			remaining := make(map[int64]gatewayv1.TLSPortConfig, len(spec.TLS.Frontend.PerPort))
			for _, port := range spec.TLS.Frontend.PerPort {
				remaining[int64(port.Port)] = port
			}
			appendPort := func(port gatewayv1.TLSPortConfig) {
				ports = append(ports, gatewayTLSPort{Port: types.Int64Value(int64(port.Port)), TLS: flattenGatewayTLSConfig(ctx, port.TLS, &diags)})
				delete(remaining, int64(port.Port))
			}
			for _, value := range priorPorts.Elements() {
				object, ok := value.(types.Object)
				if !ok {
					continue
				}
				number, ok := object.Attributes()["port"].(types.Int64)
				if !ok || number.IsNull() || number.IsUnknown() {
					continue
				}
				if port, ok := remaining[number.ValueInt64()]; ok {
					appendPort(port)
				}
			}
			for _, port := range spec.TLS.Frontend.PerPort {
				if _, ok := remaining[int64(port.Port)]; ok {
					appendPort(port)
				}
			}
			model.Frontend = gatewayObject(ctx, gatewayFrontendTLSTypes, gatewayFrontendTLS{
				Default: flattenGatewayTLSConfig(ctx, spec.TLS.Frontend.Default, &diags),
				PerPort: gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayTLSPortTypes, ports, &diags), priorPorts),
			}, &diags)
		}
		out.TLS = gatewayObject(ctx, gatewayTLSTypes, model, &diags)
	}
	return out, diags
}

func flattenGatewayListeners(ctx context.Context, listeners []gatewayv1.Listener, prior types.List, diags *diag.Diagnostics) types.List {
	// Kubernetes listeners are a map-list, not a positional list. Preserve the
	// configured ordering and associate each prior nested value with its name.
	orderedListeners := make([]gatewayv1.Listener, 0, len(listeners))
	priorListeners := make(map[string]types.Object)
	remaining := make(map[string]gatewayv1.Listener, len(listeners))
	for _, listener := range listeners {
		remaining[string(listener.Name)] = listener
	}
	for _, value := range prior.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		name, ok := object.Attributes()["name"].(types.String)
		if !ok || name.IsNull() || name.IsUnknown() {
			continue
		}
		priorListeners[name.ValueString()] = object
		if listener, ok := remaining[name.ValueString()]; ok {
			orderedListeners = append(orderedListeners, listener)
			delete(remaining, name.ValueString())
		}
	}
	for _, listener := range listeners {
		if _, ok := remaining[string(listener.Name)]; ok {
			orderedListeners = append(orderedListeners, listener)
		}
	}
	models := make([]gatewayListener, 0, len(orderedListeners))
	for _, listener := range orderedListeners {
		p := priorListeners[string(listener.Name)]
		model := gatewayListener{
			Name: types.StringValue(string(listener.Name)), Hostname: types.StringNull(),
			Port: types.Int64Value(int64(listener.Port)), Protocol: types.StringValue(string(listener.Protocol)),
			TLS: types.ObjectNull(gatewayListenerTLSTypes),
		}
		if listener.Hostname != nil {
			model.Hostname = types.StringValue(string(*listener.Hostname))
		}
		routes := listener.AllowedRoutes
		if routes == nil {
			routes = &gatewayv1.AllowedRoutes{}
		}
		namespaces := routes.Namespaces
		if namespaces == nil {
			namespaces = &gatewayv1.RouteNamespaces{}
		}
		priorRoutes := gatewayPriorObject(p, "allowed_routes", gatewayAllowedRoutesTypes)
		model.AllowedRoutes = gatewayObject(ctx, gatewayAllowedRoutesTypes, gatewayAllowedRoutes{
			Namespaces: flattenGatewayNamespaces(ctx, namespaces.From, namespaces.Selector, "Same", gatewayPriorObject(priorRoutes, "namespaces", gatewayNamespaceTypes), diags),
			Kinds:      gatewayPreserveEmptyList(flattenGatewayKinds(ctx, routes.Kinds, diags), gatewayPriorAttribute(priorRoutes, "kinds")),
		}, diags)
		if listener.TLS != nil {
			priorTLS := gatewayPriorObject(p, "tls", gatewayListenerTLSTypes)
			mode := "Terminate"
			if listener.TLS.Mode != nil {
				mode = string(*listener.TLS.Mode)
			}
			refs := make([]gatewayReference, 0, len(listener.TLS.CertificateRefs))
			for _, ref := range listener.TLS.CertificateRefs {
				refs = append(refs, flattenGatewaySecret(ref))
			}
			options := make(map[string]string, len(listener.TLS.Options))
			for key, value := range listener.TLS.Options {
				options[string(key)] = string(value)
			}
			model.TLS = gatewayObject(ctx, gatewayListenerTLSTypes, gatewayListenerTLS{
				Mode:            types.StringValue(mode),
				CertificateRefs: gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayReferenceTypes, refs, diags), gatewayPriorAttribute(priorTLS, "certificate_refs")),
				Options:         gatewayMap(ctx, options, gatewayPriorAttribute(priorTLS, "options"), diags),
			}, diags)
		}
		models = append(models, model)
	}
	return gatewayObjects(ctx, gatewayListenerTypes, models, diags)
}

// flattenGatewayStatus exposes controller-reported addresses, conditions and
// listener data; an absent attached-listener count remains null.
func flattenGatewayStatus(ctx context.Context, status gatewayv1.GatewayStatus) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	// Conditions have exactly the same public shape as GatewayClass conditions.
	shared, d := flattenStatus(ctx, gatewayv1.GatewayClassStatus{Conditions: status.Conditions})
	diags.Append(d...)
	addresses := make([]gatewayAddress, 0, len(status.Addresses))
	for _, address := range status.Addresses {
		typ := types.StringNull()
		if address.Type != nil {
			typ = types.StringValue(string(*address.Type))
		}
		addresses = append(addresses, gatewayAddress{Type: typ, Value: types.StringValue(address.Value)})
	}
	attached := types.Int64Null()
	if status.AttachedListenerSets != nil {
		attached = types.Int64Value(int64(*status.AttachedListenerSets))
	}
	value, d := types.ObjectValue(gatewayStatusTypes, map[string]attr.Value{
		"addresses":  gatewayObjects(ctx, gatewayAddressTypes, addresses, &diags),
		"conditions": shared.Attributes()["conditions"], "listeners": flattenGatewayListenerStatuses(ctx, status.Listeners, &diags), "attached_listener_sets": attached,
	})
	diags.Append(d...)
	return value, diags
}

func flattenGatewayListenerStatuses(ctx context.Context, statuses []gatewayv1.ListenerStatus, diags *diag.Diagnostics) types.List {
	listeners := make([]attr.Value, 0, len(statuses))
	for _, listener := range statuses {
		conditions, d := flattenStatus(ctx, gatewayv1.GatewayClassStatus{Conditions: listener.Conditions})
		diags.Append(d...)
		value, d := types.ObjectValue(gatewayListenerStatusTypes, map[string]attr.Value{
			"name": types.StringValue(string(listener.Name)), "attached_routes": types.Int64Value(int64(listener.AttachedRoutes)),
			"supported_kinds": flattenGatewayKinds(ctx, listener.SupportedKinds, diags),
			"conditions":      conditions.Attributes()["conditions"],
		})
		diags.Append(d...)
		listeners = append(listeners, value)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: gatewayListenerStatusTypes}, listeners)
	diags.Append(d...)
	return list
}

func validateGatewayListeners(ctx context.Context, listeners types.List, owner string) diag.Diagnostics {
	var diags diag.Diagnostics
	names, combinations := map[string]bool{}, map[string]bool{}
	for index, value := range listeners.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var listener gatewayListener
		d := object.As(ctx, &listener, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		p := path.Root("spec").AtName("listeners").AtListIndex(index)
		if !listener.Name.IsNull() && !listener.Name.IsUnknown() {
			name := listener.Name.ValueString()
			if names[name] {
				diags.AddAttributeError(p.AtName("name"), "Duplicate listener name", "Listener names must be unique within a "+owner+".")
			}
			names[name] = true
		}
		if !listener.Port.IsUnknown() && !listener.Protocol.IsUnknown() && !listener.Hostname.IsUnknown() {
			key := fmt.Sprintf("%d/%s/%t/%s", listener.Port.ValueInt64(), listener.Protocol.ValueString(), listener.Hostname.IsNull(), listener.Hostname.ValueString())
			if combinations[key] {
				diags.AddAttributeError(p, "Duplicate listener configuration", "The combination of port, protocol, and hostname must be unique.")
			}
			combinations[key] = true
		}
		protocol := listener.Protocol.ValueString()
		if !listener.TLS.IsNull() && !listener.TLS.IsUnknown() && (protocol == "HTTP" || protocol == "TCP" || protocol == "UDP") {
			diags.AddAttributeError(p.AtName("tls"), "Invalid listener TLS", "TLS must not be configured for HTTP, TCP, or UDP.")
		}
		if !listener.Hostname.IsNull() && !listener.Hostname.IsUnknown() && (protocol == "TCP" || protocol == "UDP") {
			diags.AddAttributeError(p.AtName("hostname"), "Invalid listener hostname", "Hostname must not be configured for TCP or UDP.")
		}
		if protocol == "TLS" && listener.TLS.IsNull() {
			diags.AddAttributeError(p.AtName("tls"), "Missing listener TLS", "TLS listeners require a TLS configuration.")
		}
		var tls gatewayListenerTLS
		if gatewayDecode(ctx, listener.TLS, &tls, &diags) {
			mode := gatewayStringDefault(tls.Mode, "Terminate")
			if protocol == "HTTPS" && !tls.Mode.IsUnknown() && mode != "Terminate" {
				diags.AddAttributeError(p.AtName("tls").AtName("mode"), "Invalid HTTPS TLS mode", "HTTPS requires Terminate mode.")
			}
			if !tls.Mode.IsUnknown() && mode == "Terminate" && !tls.CertificateRefs.IsUnknown() && !tls.Options.IsUnknown() && len(tls.CertificateRefs.Elements()) == 0 && len(tls.Options.Elements()) == 0 {
				diags.AddAttributeError(p.AtName("tls"), "Missing TLS certificate configuration", "Terminate mode requires certificate_refs or options.")
			}
		}
	}
	return diags
}

// validateGatewaySpec checks cross-field constraints that schema validators
// cannot express, including uniqueness and protocol-dependent TLS rules.
func validateGatewaySpec(ctx context.Context, spec gatewaySpec) diag.Diagnostics {
	var diags diag.Diagnostics
	diags.Append(validateGatewayListeners(ctx, spec.Listeners, "Gateway")...)
	seenAddresses := map[string]bool{}
	for index, value := range spec.Addresses.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var address gatewayAddress
		d := object.As(ctx, &address, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		if address.Type.IsUnknown() || address.Value.IsUnknown() || address.Value.IsNull() || address.Value.ValueString() == "" {
			continue
		}
		typ, value := gatewayStringDefault(address.Type, "IPAddress"), address.Value.ValueString()
		p := path.Root("spec").AtName("addresses").AtListIndex(index)
		if typ == "IPAddress" && net.ParseIP(value) == nil {
			diags.AddAttributeError(p.AtName("value"), "Invalid IP address", "An IPAddress must be a valid IPv4 or IPv6 address.")
		}
		if typ == "Hostname" && !regexp.MustCompile(gatewayHostnamePattern).MatchString(value) {
			diags.AddAttributeError(p.AtName("value"), "Invalid hostname address", "A Hostname address must be a DNS hostname, optionally prefixed with '*.'.")
		}
		if typ == "IPAddress" || typ == "Hostname" {
			if seenAddresses[typ+"/"+value] {
				diags.AddAttributeError(p, "Duplicate Gateway address", "IPAddress and Hostname address values must be unique.")
			}
			seenAddresses[typ+"/"+value] = true
		}
	}
	var infrastructure gatewayInfrastructure
	if gatewayDecode(ctx, spec.Infrastructure, &infrastructure, &diags) {
		for field, values := range map[string]types.Map{"labels": infrastructure.Labels, "annotations": infrastructure.Annotations} {
			for key := range values.Elements() {
				if len(strings.SplitN(key, "/", 2)[0]) >= 253 {
					diags.AddAttributeError(path.Root("spec").AtName("infrastructure").AtName(field), "Invalid metadata key prefix", "The key prefix must be shorter than 253 characters.")
				}
			}
		}
	}
	var tls gatewayTLS
	if gatewayDecode(ctx, spec.TLS, &tls, &diags) {
		var frontend gatewayFrontendTLS
		if gatewayDecode(ctx, tls.Frontend, &frontend, &diags) && !frontend.PerPort.IsUnknown() {
			seen := map[int64]bool{}
			for index, value := range frontend.PerPort.Elements() {
				object, ok := value.(types.Object)
				if !ok || object.IsNull() || object.IsUnknown() {
					continue
				}
				var port gatewayTLSPort
				d := object.As(ctx, &port, basetypes.ObjectAsOptions{})
				diags.Append(d...)
				if d.HasError() {
					continue
				}
				if port.Port.IsUnknown() {
					continue
				}
				if seen[port.Port.ValueInt64()] {
					diags.AddAttributeError(path.Root("spec").AtName("tls").AtName("frontend").AtName("per_port").AtListIndex(index).AtName("port"), "Duplicate TLS port", "Frontend TLS ports must be unique.")
				}
				seen[port.Port.ValueInt64()] = true
			}
		}
	}
	return diags
}
