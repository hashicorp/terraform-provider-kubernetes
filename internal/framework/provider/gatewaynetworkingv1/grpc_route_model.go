// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type grpcRouteModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *grpcRouteSpec                   `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

type grpcRouteSpec struct {
	ParentRefs types.List `tfsdk:"parent_refs"`
	Hostnames  types.List `tfsdk:"hostnames"`
	Rules      types.List `tfsdk:"rules"`
}

// grpcRouteRule models one ordered GRPCRoute rule; its nested lists are atomic
// in the API, so flattening pairs each result with prior state by list index.
type grpcRouteRule struct {
	Name        types.String `tfsdk:"name"`
	Matches     types.List   `tfsdk:"matches"`
	Filters     types.List   `tfsdk:"filters"`
	BackendRefs types.List   `tfsdk:"backend_refs"`
}

type grpcRouteMatch struct {
	Method  types.Object `tfsdk:"method"`
	Headers types.List   `tfsdk:"headers"`
}

type grpcRouteMethodMatch struct {
	Type    types.String `tfsdk:"type"`
	Service types.String `tfsdk:"service"`
	Method  types.String `tfsdk:"method"`
}

type grpcRouteFilter struct {
	Type                   types.String `tfsdk:"type"`
	RequestHeaderModifier  types.Object `tfsdk:"request_header_modifier"`
	ResponseHeaderModifier types.Object `tfsdk:"response_header_modifier"`
	RequestMirror          types.Object `tfsdk:"request_mirror"`
	ExtensionRef           types.Object `tfsdk:"extension_ref"`
}

type grpcRouteBackendRef struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Port      types.Int64  `tfsdk:"port"`
	Weight    types.Int64  `tfsdk:"weight"`
	Filters   types.List   `tfsdk:"filters"`
}

func (b grpcRouteBackendRef) object() gatewayRouteBackendObject {
	return gatewayRouteBackendObject{Group: b.Group, Kind: b.Kind, Name: b.Name, Namespace: b.Namespace, Port: b.Port}
}

// expand converts the fully known Terraform plan to GRPCRouteSpec. API
// defaults are sent explicitly inside configured objects, while null values
// stay omitted.
func (s grpcRouteSpec) expand(ctx context.Context) (gatewayv1.GRPCRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	var out gatewayv1.GRPCRouteSpec
	value := gatewayObject(ctx, grpcRouteSpecTypes, s, &diags)
	if diags.HasError() {
		return out, diags
	}
	if raw, err := value.ToTerraformValue(ctx); err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown GRPCRoute specification", "GRPCRoute expansion requires a fully known specification.")
		return out, diags
	}

	out.ParentRefs = expandGatewayRouteParentRefs(ctx, s.ParentRefs, &diags)
	out.Hostnames = expandGatewayRouteHostnames(ctx, s.Hostnames, &diags)
	var rules []grpcRouteRule
	diags.Append(s.Rules.ElementsAs(ctx, &rules, false)...)
	for _, rule := range rules {
		item := gatewayv1.GRPCRouteRule{
			Name:    (*gatewayv1.SectionName)(rule.Name.ValueStringPointer()),
			Filters: expandGRPCRouteFilters(ctx, rule.Filters, &diags),
		}
		var matches []grpcRouteMatch
		diags.Append(rule.Matches.ElementsAs(ctx, &matches, false)...)
		for _, match := range matches {
			item.Matches = append(item.Matches, expandGRPCRouteMatch(ctx, match, &diags))
		}
		var backendRefs []grpcRouteBackendRef
		diags.Append(rule.BackendRefs.ElementsAs(ctx, &backendRefs, false)...)
		for _, backend := range backendRefs {
			item.BackendRefs = append(item.BackendRefs, gatewayv1.GRPCBackendRef{
				BackendRef: expandGatewayRouteBackendRef(backend.object(), backend.Weight),
				Filters:    expandGRPCRouteFilters(ctx, backend.Filters, &diags),
			})
		}
		out.Rules = append(out.Rules, item)
	}
	return out, diags
}

// expandGRPCRouteMatch sends the Exact default for an omitted match type and
// leaves an omitted method match, service and method absent.
func expandGRPCRouteMatch(ctx context.Context, match grpcRouteMatch, diags *diag.Diagnostics) gatewayv1.GRPCRouteMatch {
	var out gatewayv1.GRPCRouteMatch
	var method grpcRouteMethodMatch
	if gatewayDecode(ctx, match.Method, &method, diags) {
		typ := gatewayv1.GRPCMethodMatchType(gatewayStringDefault(method.Type, "Exact"))
		out.Method = &gatewayv1.GRPCMethodMatch{Type: &typ, Service: method.Service.ValueStringPointer(), Method: method.Method.ValueStringPointer()}
	}
	var headers []gatewayRouteValueMatch
	diags.Append(match.Headers.ElementsAs(ctx, &headers, false)...)
	for _, header := range headers {
		typ := gatewayv1.GRPCHeaderMatchType(gatewayStringDefault(header.Type, "Exact"))
		out.Headers = append(out.Headers, gatewayv1.GRPCHeaderMatch{
			Type: &typ, Name: gatewayv1.GRPCHeaderName(header.Name.ValueString()), Value: header.Value.ValueString(),
		})
	}
	return out
}

// expandGRPCRouteFilters converts a rule or backend filter list. Every set
// member is sent, so the API rejects a member that does not match the type
// instead of the provider dropping it.
func expandGRPCRouteFilters(ctx context.Context, values types.List, diags *diag.Diagnostics) []gatewayv1.GRPCRouteFilter {
	var filters []grpcRouteFilter
	diags.Append(values.ElementsAs(ctx, &filters, false)...)
	var out []gatewayv1.GRPCRouteFilter
	for _, filter := range filters {
		out = append(out, gatewayv1.GRPCRouteFilter{
			Type:                   gatewayv1.GRPCRouteFilterType(filter.Type.ValueString()),
			RequestHeaderModifier:  expandGatewayRouteHeaderModifier(ctx, filter.RequestHeaderModifier, diags),
			ResponseHeaderModifier: expandGatewayRouteHeaderModifier(ctx, filter.ResponseHeaderModifier, diags),
			RequestMirror:          expandGatewayRouteMirror(ctx, filter.RequestMirror, diags),
			ExtensionRef:           expandGatewayRouteExtensionRef(ctx, filter.ExtensionRef, diags),
		})
	}
	return out
}

// flattenGRPCRouteSpec converts API state to typed Terraform values and uses
// positional prior objects to retain null-versus-empty choices for atomic lists.
func flattenGRPCRouteSpec(ctx context.Context, spec gatewayv1.GRPCRouteSpec, prior *grpcRouteSpec) (grpcRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(grpcRouteSpecTypes)
	if prior != nil {
		priorValue = gatewayObject(ctx, grpcRouteSpecTypes, *prior, &diags)
	}
	rulesPrior := gatewayPriorList(priorValue, "rules", types.ObjectType{AttrTypes: grpcRouteRuleTypes})
	rules := make([]grpcRouteRule, 0, len(spec.Rules))
	for index, rule := range spec.Rules {
		rules = append(rules, flattenGRPCRouteRule(ctx, rule, gatewayPriorIndex(rulesPrior, index, grpcRouteRuleTypes), &diags))
	}
	return grpcRouteSpec{
		ParentRefs: flattenGatewayRouteParentRefs(ctx, spec.ParentRefs, gatewayPriorAttribute(priorValue, "parent_refs"), &diags),
		Hostnames:  flattenGatewayRouteHostnames(ctx, spec.Hostnames, gatewayPriorAttribute(priorValue, "hostnames"), &diags),
		Rules:      gatewayPreserveEmptyList(gatewayObjects(ctx, grpcRouteRuleTypes, rules, &diags), rulesPrior),
	}, diags
}

func flattenGRPCRouteRule(ctx context.Context, value gatewayv1.GRPCRouteRule, prior types.Object, diags *diag.Diagnostics) grpcRouteRule {
	matchesPrior := gatewayPriorList(prior, "matches", types.ObjectType{AttrTypes: grpcRouteMatchTypes})
	matches := make([]grpcRouteMatch, 0, len(value.Matches))
	for index, match := range value.Matches {
		matches = append(matches, flattenGRPCRouteMatch(ctx, match, gatewayPriorIndex(matchesPrior, index, grpcRouteMatchTypes), diags))
	}
	backendsPrior := gatewayPriorList(prior, "backend_refs", types.ObjectType{AttrTypes: grpcRouteBackendRefTypes})
	backends := make([]grpcRouteBackendRef, 0, len(value.BackendRefs))
	for index, backend := range value.BackendRefs {
		object, weight := flattenGatewayRouteBackendRef(backend.BackendRef)
		backends = append(backends, grpcRouteBackendRef{
			Group: object.Group, Kind: object.Kind, Name: object.Name, Namespace: object.Namespace, Port: object.Port, Weight: weight,
			Filters: flattenGRPCRouteFilters(ctx, backend.Filters, gatewayPriorIndex(backendsPrior, index, grpcRouteBackendRefTypes), diags),
		})
	}
	return grpcRouteRule{
		Name:        types.StringPointerValue((*string)(value.Name)),
		Matches:     gatewayPreserveEmptyList(gatewayObjects(ctx, grpcRouteMatchTypes, matches, diags), matchesPrior),
		Filters:     flattenGRPCRouteFilters(ctx, value.Filters, prior, diags),
		BackendRefs: gatewayPreserveEmptyList(gatewayObjects(ctx, grpcRouteBackendRefTypes, backends, diags), backendsPrior),
	}
}

// flattenGRPCRouteMatch reads an omitted match type back as the API default,
// Exact, and keeps an absent method match as a typed null object.
func flattenGRPCRouteMatch(ctx context.Context, value gatewayv1.GRPCRouteMatch, prior types.Object, diags *diag.Diagnostics) grpcRouteMatch {
	method := types.ObjectNull(grpcRouteMethodMatchTypes)
	if value.Method != nil {
		typ := gatewayv1.GRPCMethodMatchExact
		if value.Method.Type != nil {
			typ = *value.Method.Type
		}
		method = gatewayObject(ctx, grpcRouteMethodMatchTypes, grpcRouteMethodMatch{
			Type: types.StringValue(string(typ)), Service: types.StringPointerValue(value.Method.Service), Method: types.StringPointerValue(value.Method.Method),
		}, diags)
	}
	headers := make([]gatewayRouteValueMatch, 0, len(value.Headers))
	for _, header := range value.Headers {
		typ := gatewayv1.GRPCHeaderMatchExact
		if header.Type != nil {
			typ = *header.Type
		}
		headers = append(headers, gatewayRouteValueMatch{
			Name: types.StringValue(string(header.Name)), Type: types.StringValue(string(typ)), Value: types.StringValue(header.Value),
		})
	}
	return grpcRouteMatch{
		Method:  method,
		Headers: gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteValueMatchTypes, headers, diags), gatewayPriorAttribute(prior, "headers")),
	}
}

func flattenGRPCRouteFilters(ctx context.Context, values []gatewayv1.GRPCRouteFilter, prior types.Object, diags *diag.Diagnostics) types.List {
	filtersPrior := gatewayPriorList(prior, "filters", types.ObjectType{AttrTypes: grpcRouteFilterTypes})
	filters := make([]grpcRouteFilter, 0, len(values))
	for index, value := range values {
		filterPrior := gatewayPriorIndex(filtersPrior, index, grpcRouteFilterTypes)
		headerModifier := func(modifier *gatewayv1.HTTPHeaderFilter, member string) types.Object {
			if modifier == nil {
				return types.ObjectNull(gatewayRouteHeaderModifierTypes)
			}
			model, d := flattenGatewayRouteHeaderModifier(ctx, *modifier, gatewayPriorObject(filterPrior, member, gatewayRouteHeaderModifierTypes))
			diags.Append(d...)
			return gatewayObject(ctx, gatewayRouteHeaderModifierTypes, model, diags)
		}
		filters = append(filters, grpcRouteFilter{
			Type:                   types.StringValue(string(value.Type)),
			RequestHeaderModifier:  headerModifier(value.RequestHeaderModifier, "request_header_modifier"),
			ResponseHeaderModifier: headerModifier(value.ResponseHeaderModifier, "response_header_modifier"),
			RequestMirror:          flattenGatewayRouteMirror(ctx, value.RequestMirror, diags),
			ExtensionRef:           flattenGatewayRouteExtensionRef(ctx, value.ExtensionRef, diags),
		})
	}
	return gatewayPreserveEmptyList(gatewayObjects(ctx, grpcRouteFilterTypes, filters, diags), filtersPrior)
}

// grpcRouteEach decodes each known object of a list and passes it to visit
// with its path. Null and unknown elements are skipped, because plan-time
// validation reports only what is definite.
func grpcRouteEach[T any](ctx context.Context, values types.List, listPath path.Path, diags *diag.Diagnostics, visit func(model T, object types.Object, elementPath path.Path)) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	for index, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var model T
		d := object.As(ctx, &model, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() {
			visit(model, object, listPath.AtListIndex(index))
		}
	}
}

// validateGRPCRouteSpec mirrors selected v1.6.3 Standard CEL constraints at
// plan time while skipping checks whose relevant typed values remain unknown.
func validateGRPCRouteSpec(ctx context.Context, spec grpcRouteSpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateGatewayRouteParentRefs(ctx, spec.ParentRefs, "GRPCRoute", &diags)
	grpcRouteEach(ctx, spec.Rules, path.Root("spec").AtName("rules"), &diags, func(rule grpcRouteRule, _ types.Object, rulePath path.Path) {
		grpcRouteEach(ctx, rule.Matches, rulePath.AtName("matches"), &diags, func(match grpcRouteMatch, _ types.Object, matchPath path.Path) {
			validateGRPCRouteMethodMatch(ctx, match.Method, matchPath.AtName("method"), &diags)
			validateGatewayRouteValueNames(ctx, match.Headers, matchPath.AtName("headers"), "headers", "GRPCRoute", &diags)
		})
		validateGRPCRouteFilters(ctx, rule.Filters, rulePath.AtName("filters"), &diags)
		grpcRouteEach(ctx, rule.BackendRefs, rulePath.AtName("backend_refs"), &diags, func(backend grpcRouteBackendRef, _ types.Object, backendPath path.Path) {
			validateGatewayRouteBackendPort(backend.object(), backendPath, "GRPCRoute", &diags)
			validateGRPCRouteFilters(ctx, backend.Filters, backendPath.AtName("filters"), &diags)
		})
	})
	return diags
}

// The API limits an Exact service and method to these gRPC identifier forms.
var (
	grpcRouteExactService = regexp.MustCompile(`^(?i)\.?[a-z_][a-z_0-9]*(\.[a-z_][a-z_0-9]*)*$`)
	grpcRouteExactMethod  = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)
)

// validateGRPCRouteMethodMatch mirrors the method match CEL rules: service or
// method must be set, and an Exact match restricts the characters of both.
// Configuration is validated before defaults apply, so a null type is Exact.
func validateGRPCRouteMethodMatch(ctx context.Context, value types.Object, methodPath path.Path, diags *diag.Diagnostics) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	var match grpcRouteMethodMatch
	d := value.As(ctx, &match, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return
	}
	if match.Service.IsNull() && match.Method.IsNull() {
		diags.AddAttributeError(methodPath, "Missing GRPCRoute method match", "Set service, method, or both.")
	}
	if match.Type.IsUnknown() || gatewayStringDefault(match.Type, "Exact") != "Exact" {
		return
	}
	for _, field := range []struct {
		name    string
		value   types.String
		pattern *regexp.Regexp
	}{
		{"service", match.Service, grpcRouteExactService},
		{"method", match.Method, grpcRouteExactMethod},
	} {
		if !field.value.IsNull() && !field.value.IsUnknown() && !field.pattern.MatchString(field.value.ValueString()) {
			diags.AddAttributeError(methodPath.AtName(field.name), "Invalid GRPCRoute "+field.name, "An Exact "+field.name+" must match "+field.pattern.String()+".")
		}
	}
}

// validateGRPCRouteFilters checks each filter's tagged union and nested
// members, then the CEL rules that allow one header modifier of each kind.
func validateGRPCRouteFilters(ctx context.Context, values types.List, listPath path.Path, diags *diag.Diagnostics) {
	expectedMember := func(filterType string) string {
		if index := slices.Index(grpcRouteFilterTypeValues, filterType); index >= 0 {
			return grpcRouteFilterMembers[index]
		}
		return ""
	}
	counts := make(map[string]int)
	grpcRouteEach(ctx, values, listPath, diags, func(filter grpcRouteFilter, object types.Object, filterPath path.Path) {
		validateGatewayRouteFilterUnion(object, filter.Type, grpcRouteFilterMembers, expectedMember, filterPath, "GRPCRoute", diags)
		validateGatewayRouteHeaderModifier(ctx, filter.RequestHeaderModifier, filterPath.AtName("request_header_modifier"), "GRPCRoute", diags)
		validateGatewayRouteHeaderModifier(ctx, filter.ResponseHeaderModifier, filterPath.AtName("response_header_modifier"), "GRPCRoute", diags)
		validateGatewayRouteMirror(ctx, filter.RequestMirror, filterPath.AtName("request_mirror"), "GRPCRoute", diags)
		if !filter.Type.IsNull() && !filter.Type.IsUnknown() {
			counts[filter.Type.ValueString()]++
		}
	})
	validateGatewayRouteUniqueFilters(counts, []string{"RequestHeaderModifier", "ResponseHeaderModifier"}, listPath, "GRPCRoute", diags)
}
