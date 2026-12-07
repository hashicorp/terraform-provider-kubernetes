// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// httpRouteModel keeps the user's desired spec as the plan while exposing
// controller status and API-assigned metadata in resource state.
type httpRouteModel struct {
	ID       types.String                     `tfsdk:"id"`
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Spec     *httpRouteSpec                   `tfsdk:"spec"`
	Status   types.Object                     `tfsdk:"status"`
	Timeouts timeouts.Value                   `tfsdk:"timeouts"`
}

// httpRouteSpec mirrors the three standard HTTPRouteSpec fields while keeping
// Framework values typed so null, empty, and defaulted values remain distinct.
type httpRouteSpec struct {
	ParentRefs types.List `tfsdk:"parent_refs"`
	Hostnames  types.List `tfsdk:"hostnames"`
	Rules      types.List `tfsdk:"rules"`
}

// httpRoutePathMatch models an HTTP path match whose omitted type and value
// expand to the Gateway API's PathPrefix "/" default.
type httpRoutePathMatch struct {
	Type  types.String `tfsdk:"type"`
	Value types.String `tfsdk:"value"`
}

// httpRouteMatch models a conjunction of HTTP match criteria; a null path is
// left for the API default, while a configured path carries its own defaults.
type httpRouteMatch struct {
	Path        types.Object `tfsdk:"path"`
	Headers     types.List   `tfsdk:"headers"`
	QueryParams types.List   `tfsdk:"query_params"`
	Method      types.String `tfsdk:"method"`
}

// httpRoutePathModifier carries redirect/rewrite path settings without
// collapsing null replacement strings into explicit empty strings.
type httpRoutePathModifier struct {
	Type               types.String `tfsdk:"type"`
	ReplaceFullPath    types.String `tfsdk:"replace_full_path"`
	ReplacePrefixMatch types.String `tfsdk:"replace_prefix_match"`
}

// httpRouteRedirect models the standard RequestRedirect fields; API defaults
// are applied during expansion and reflected again during flattening.
type httpRouteRedirect struct {
	Scheme     types.String `tfsdk:"scheme"`
	Hostname   types.String `tfsdk:"hostname"`
	Path       types.Object `tfsdk:"path"`
	Port       types.Int64  `tfsdk:"port"`
	StatusCode types.Int64  `tfsdk:"status_code"`
}

// httpRouteRewrite models the standard URLRewrite fields while preserving a
// null path object separately from an empty configured path modifier.
type httpRouteRewrite struct {
	Hostname types.String `tfsdk:"hostname"`
	Path     types.Object `tfsdk:"path"`
}

// httpRouteCORS models the API's set-valued CORS fields and optional boolean;
// max_age remains typed so its API default is sent explicitly.
type httpRouteCORS struct {
	AllowOrigins     types.Set   `tfsdk:"allow_origins"`
	AllowCredentials types.Bool  `tfsdk:"allow_credentials"`
	AllowMethods     types.Set   `tfsdk:"allow_methods"`
	AllowHeaders     types.Set   `tfsdk:"allow_headers"`
	ExposeHeaders    types.Set   `tfsdk:"expose_headers"`
	MaxAge           types.Int64 `tfsdk:"max_age"`
}

// httpRouteFilter is the tagged union used at rule and backend levels; typed
// member objects let validation mirror the CRD's union rules exactly.
type httpRouteFilter struct {
	Type                   types.String `tfsdk:"type"`
	RequestHeaderModifier  types.Object `tfsdk:"request_header_modifier"`
	ResponseHeaderModifier types.Object `tfsdk:"response_header_modifier"`
	RequestMirror          types.Object `tfsdk:"request_mirror"`
	RequestRedirect        types.Object `tfsdk:"request_redirect"`
	URLRewrite             types.Object `tfsdk:"url_rewrite"`
	ExtensionRef           types.Object `tfsdk:"extension_ref"`
	CORS                   types.Object `tfsdk:"cors"`
}

// httpRouteBackendRef represents one weighted route backend and its optional
// backend-level filters; its list position is used when preserving prior sets.
type httpRouteBackendRef struct {
	Group     types.String `tfsdk:"group"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Port      types.Int64  `tfsdk:"port"`
	Weight    types.Int64  `tfsdk:"weight"`
	Filters   types.List   `tfsdk:"filters"`
}

// httpRouteTimeouts models API request durations, not Terraform operation
// timeouts, and preserves each optional duration independently.
type httpRouteTimeouts struct {
	Request        types.String `tfsdk:"request"`
	BackendRequest types.String `tfsdk:"backend_request"`
}

// httpRouteRule models one ordered HTTPRoute rule; its nested lists are atomic
// in the API, so flattening pairs each result with prior state by list index.
type httpRouteRule struct {
	Name        types.String `tfsdk:"name"`
	Matches     types.List   `tfsdk:"matches"`
	Filters     types.List   `tfsdk:"filters"`
	BackendRefs types.List   `tfsdk:"backend_refs"`
	Timeouts    types.Object `tfsdk:"timeouts"`
}

// expand converts the fully-known Terraform plan to HTTPRouteSpec. API defaults
// are sent explicitly inside configured objects, while null objects stay omitted.
func (s httpRouteSpec) expand(ctx context.Context) (gatewayv1.HTTPRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := gatewayObject(ctx, httpRouteSpecTypes(), s, &diags)
	if diags.HasError() {
		return gatewayv1.HTTPRouteSpec{}, diags
	}
	raw, err := value.ToTerraformValue(ctx)
	if err != nil || !raw.IsFullyKnown() {
		diags.AddError("Unknown HTTPRoute specification", "HTTPRoute expansion requires a fully known specification.")
		return gatewayv1.HTTPRouteSpec{}, diags
	}

	var out gatewayv1.HTTPRouteSpec
	optionalString := func(value types.String) *string {
		if value.IsNull() {
			return nil
		}
		result := value.ValueString()
		return &result
	}
	optionalPreciseHostname := func(value types.String) *gatewayv1.PreciseHostname {
		if value.IsNull() {
			return nil
		}
		result := gatewayv1.PreciseHostname(value.ValueString())
		return &result
	}
	optionalDuration := func(value types.String) *gatewayv1.Duration {
		if value.IsNull() {
			return nil
		}
		result := gatewayv1.Duration(value.ValueString())
		return &result
	}

	out.CommonRouteSpec.ParentRefs = expandGatewayRouteParentRefs(ctx, s.ParentRefs, &diags)
	out.Hostnames = expandGatewayRouteHostnames(ctx, s.Hostnames, &diags)

	pathModifier := func(value types.Object) *gatewayv1.HTTPPathModifier {
		var model httpRoutePathModifier
		if !gatewayDecode(ctx, value, &model, &diags) {
			return nil
		}
		return &gatewayv1.HTTPPathModifier{
			Type:               gatewayv1.HTTPPathModifierType(model.Type.ValueString()),
			ReplaceFullPath:    optionalString(model.ReplaceFullPath),
			ReplacePrefixMatch: optionalString(model.ReplacePrefixMatch),
		}
	}

	var toCORSOrigins func([]string) []gatewayv1.CORSOrigin
	var toHTTPMethods func([]string) []gatewayv1.HTTPMethodWithWildcard
	var toHeaderNames func([]string) []gatewayv1.HTTPHeaderName
	toCORSOrigins = func(values []string) []gatewayv1.CORSOrigin {
		out := make([]gatewayv1.CORSOrigin, 0, len(values))
		for _, value := range values {
			out = append(out, gatewayv1.CORSOrigin(value))
		}
		return out
	}
	toHTTPMethods = func(values []string) []gatewayv1.HTTPMethodWithWildcard {
		out := make([]gatewayv1.HTTPMethodWithWildcard, 0, len(values))
		for _, value := range values {
			out = append(out, gatewayv1.HTTPMethodWithWildcard(value))
		}
		return out
	}
	toHeaderNames = func(values []string) []gatewayv1.HTTPHeaderName {
		out := make([]gatewayv1.HTTPHeaderName, 0, len(values))
		for _, value := range values {
			out = append(out, gatewayv1.HTTPHeaderName(value))
		}
		return out
	}

	expandFilters := func(values types.List) []gatewayv1.HTTPRouteFilter {
		if values.IsNull() {
			return nil
		}
		var filters []httpRouteFilter
		diags.Append(values.ElementsAs(ctx, &filters, false)...)
		out := make([]gatewayv1.HTTPRouteFilter, 0, len(filters))
		for _, filter := range filters {
			item := gatewayv1.HTTPRouteFilter{Type: gatewayv1.HTTPRouteFilterType(filter.Type.ValueString())}
			switch item.Type {
			case gatewayv1.HTTPRouteFilterRequestHeaderModifier:
				item.RequestHeaderModifier = expandGatewayRouteHeaderModifier(ctx, filter.RequestHeaderModifier, &diags)
			case gatewayv1.HTTPRouteFilterResponseHeaderModifier:
				item.ResponseHeaderModifier = expandGatewayRouteHeaderModifier(ctx, filter.ResponseHeaderModifier, &diags)
			case gatewayv1.HTTPRouteFilterRequestMirror:
				item.RequestMirror = expandGatewayRouteMirror(ctx, filter.RequestMirror, &diags)
			case gatewayv1.HTTPRouteFilterRequestRedirect:
				var redirect httpRouteRedirect
				if gatewayDecode(ctx, filter.RequestRedirect, &redirect, &diags) {
					statusCode := int(gatewayRouteInt64Default(redirect.StatusCode, 302))
					item.RequestRedirect = &gatewayv1.HTTPRequestRedirectFilter{
						Scheme: optionalString(redirect.Scheme), Hostname: optionalPreciseHostname(redirect.Hostname),
						Path: pathModifier(redirect.Path), Port: gatewayRouteOptionalPortNumber(redirect.Port), StatusCode: &statusCode,
					}
				}
			case gatewayv1.HTTPRouteFilterURLRewrite:
				var rewrite httpRouteRewrite
				if gatewayDecode(ctx, filter.URLRewrite, &rewrite, &diags) {
					item.URLRewrite = &gatewayv1.HTTPURLRewriteFilter{Hostname: optionalPreciseHostname(rewrite.Hostname), Path: pathModifier(rewrite.Path)}
				}
			case gatewayv1.HTTPRouteFilterExtensionRef:
				item.ExtensionRef = expandGatewayRouteExtensionRef(ctx, filter.ExtensionRef, &diags)
			case gatewayv1.HTTPRouteFilterCORS:
				var cors httpRouteCORS
				if gatewayDecode(ctx, filter.CORS, &cors, &diags) {
					var credentials *bool
					if !cors.AllowCredentials.IsNull() {
						value := cors.AllowCredentials.ValueBool()
						credentials = &value
					}
					item.CORS = &gatewayv1.HTTPCORSFilter{
						AllowOrigins:     toCORSOrigins(gatewayRouteSetStrings(ctx, cors.AllowOrigins, &diags)),
						AllowCredentials: credentials,
						AllowMethods:     toHTTPMethods(gatewayRouteSetStrings(ctx, cors.AllowMethods, &diags)),
						AllowHeaders:     toHeaderNames(gatewayRouteSetStrings(ctx, cors.AllowHeaders, &diags)),
						ExposeHeaders:    toHeaderNames(gatewayRouteSetStrings(ctx, cors.ExposeHeaders, &diags)),
						MaxAge:           int32(gatewayRouteInt64Default(cors.MaxAge, 5)),
					}
				}
			}
			out = append(out, item)
		}
		return out
	}
	expandMatch := func(match httpRouteMatch) gatewayv1.HTTPRouteMatch {
		out := gatewayv1.HTTPRouteMatch{}
		var pathMatch httpRoutePathMatch
		if gatewayDecode(ctx, match.Path, &pathMatch, &diags) {
			typ := gatewayv1.PathMatchType(gatewayStringDefault(pathMatch.Type, "PathPrefix"))
			value := gatewayStringDefault(pathMatch.Value, "/")
			out.Path = &gatewayv1.HTTPPathMatch{Type: &typ, Value: &value}
		}
		if !match.Headers.IsNull() {
			var headers []gatewayRouteValueMatch
			diags.Append(match.Headers.ElementsAs(ctx, &headers, false)...)
			for _, header := range headers {
				typ := gatewayv1.HeaderMatchType(gatewayStringDefault(header.Type, "Exact"))
				out.Headers = append(out.Headers, gatewayv1.HTTPHeaderMatch{
					Type: &typ, Name: gatewayv1.HTTPHeaderName(header.Name.ValueString()), Value: header.Value.ValueString(),
				})
			}
		}
		if !match.QueryParams.IsNull() {
			var queryParams []gatewayRouteValueMatch
			diags.Append(match.QueryParams.ElementsAs(ctx, &queryParams, false)...)
			for _, query := range queryParams {
				typ := gatewayv1.QueryParamMatchType(gatewayStringDefault(query.Type, "Exact"))
				out.QueryParams = append(out.QueryParams, gatewayv1.HTTPQueryParamMatch{
					Type: &typ, Name: gatewayv1.HTTPHeaderName(query.Name.ValueString()), Value: query.Value.ValueString(),
				})
			}
		}
		if !match.Method.IsNull() {
			method := gatewayv1.HTTPMethod(match.Method.ValueString())
			out.Method = &method
		}
		return out
	}

	if !s.Rules.IsNull() {
		var rules []httpRouteRule
		diags.Append(s.Rules.ElementsAs(ctx, &rules, false)...)
		for _, rule := range rules {
			name := (*gatewayv1.SectionName)(nil)
			if !rule.Name.IsNull() {
				value := gatewayv1.SectionName(rule.Name.ValueString())
				name = &value
			}
			item := gatewayv1.HTTPRouteRule{Name: name, Filters: expandFilters(rule.Filters)}
			if !rule.Matches.IsNull() {
				var matches []httpRouteMatch
				diags.Append(rule.Matches.ElementsAs(ctx, &matches, false)...)
				for _, match := range matches {
					item.Matches = append(item.Matches, expandMatch(match))
				}
			}
			if !rule.BackendRefs.IsNull() {
				var backendRefs []httpRouteBackendRef
				diags.Append(rule.BackendRefs.ElementsAs(ctx, &backendRefs, false)...)
				for _, backend := range backendRefs {
					item.BackendRefs = append(item.BackendRefs, gatewayv1.HTTPBackendRef{
						BackendRef: expandGatewayRouteBackendRef(gatewayRouteBackendObject{
							Group: backend.Group, Kind: backend.Kind, Name: backend.Name, Namespace: backend.Namespace, Port: backend.Port,
						}, backend.Weight),
						Filters: expandFilters(backend.Filters),
					})
				}
			}
			var timeoutsModel httpRouteTimeouts
			if gatewayDecode(ctx, rule.Timeouts, &timeoutsModel, &diags) {
				item.Timeouts = &gatewayv1.HTTPRouteTimeouts{
					Request: optionalDuration(timeoutsModel.Request), BackendRequest: optionalDuration(timeoutsModel.BackendRequest),
				}
			}
			out.Rules = append(out.Rules, item)
		}
	}
	return out, diags
}

// flattenHTTPRoutePathModifier retains an absent path modifier as a typed null
// object and preserves empty replacement strings when the API returns them.
func flattenHTTPRoutePathModifier(ctx context.Context, value *gatewayv1.HTTPPathModifier, diags *diag.Diagnostics) types.Object {
	if value == nil {
		return types.ObjectNull(httpRoutePathModifierTypes)
	}
	out := httpRoutePathModifier{
		Type: types.StringValue(string(value.Type)), ReplaceFullPath: types.StringNull(), ReplacePrefixMatch: types.StringNull(),
	}
	if value.ReplaceFullPath != nil {
		out.ReplaceFullPath = types.StringValue(*value.ReplaceFullPath)
	}
	if value.ReplacePrefixMatch != nil {
		out.ReplacePrefixMatch = types.StringValue(*value.ReplacePrefixMatch)
	}
	return gatewayObject(ctx, httpRoutePathModifierTypes, out, diags)
}

// flattenHTTPRouteFilter preserves each non-null union member as an object and
// threads its prior nested lists/sets positionally through the API response.
func flattenHTTPRouteFilter(ctx context.Context, value gatewayv1.HTTPRouteFilter, prior types.Object) (httpRouteFilter, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := httpRouteFilter{
		Type:                   types.StringValue(string(value.Type)),
		RequestHeaderModifier:  types.ObjectNull(gatewayRouteHeaderModifierTypes),
		ResponseHeaderModifier: types.ObjectNull(gatewayRouteHeaderModifierTypes),
		RequestMirror:          types.ObjectNull(gatewayRouteMirrorTypes),
		RequestRedirect:        types.ObjectNull(httpRouteRedirectTypes),
		URLRewrite:             types.ObjectNull(httpRouteRewriteTypes),
		ExtensionRef:           types.ObjectNull(gatewayParametersTypes),
		CORS:                   types.ObjectNull(httpRouteCORSTypes),
	}
	if value.RequestHeaderModifier != nil {
		memberPrior := gatewayPriorObject(prior, "request_header_modifier", gatewayRouteHeaderModifierTypes)
		member, d := flattenGatewayRouteHeaderModifier(ctx, *value.RequestHeaderModifier, memberPrior)
		diags.Append(d...)
		out.RequestHeaderModifier = gatewayObject(ctx, gatewayRouteHeaderModifierTypes, member, &diags)
	}
	if value.ResponseHeaderModifier != nil {
		memberPrior := gatewayPriorObject(prior, "response_header_modifier", gatewayRouteHeaderModifierTypes)
		member, d := flattenGatewayRouteHeaderModifier(ctx, *value.ResponseHeaderModifier, memberPrior)
		diags.Append(d...)
		out.ResponseHeaderModifier = gatewayObject(ctx, gatewayRouteHeaderModifierTypes, member, &diags)
	}
	if value.RequestMirror != nil {
		out.RequestMirror = flattenGatewayRouteMirror(ctx, value.RequestMirror, &diags)
	}
	if value.RequestRedirect != nil {
		redirect := value.RequestRedirect
		member := httpRouteRedirect{
			Scheme: types.StringNull(), Hostname: types.StringNull(),
			Path: flattenHTTPRoutePathModifier(ctx, redirect.Path, &diags), Port: types.Int64Null(),
			StatusCode: types.Int64Value(302),
		}
		if redirect.Scheme != nil {
			member.Scheme = types.StringValue(*redirect.Scheme)
		}
		if redirect.Hostname != nil {
			member.Hostname = types.StringValue(string(*redirect.Hostname))
		}
		if redirect.Port != nil {
			member.Port = types.Int64Value(int64(*redirect.Port))
		}
		if redirect.StatusCode != nil {
			member.StatusCode = types.Int64Value(int64(*redirect.StatusCode))
		}
		out.RequestRedirect = gatewayObject(ctx, httpRouteRedirectTypes, member, &diags)
	}
	if value.URLRewrite != nil {
		rewrite := httpRouteRewrite{Hostname: types.StringNull(), Path: flattenHTTPRoutePathModifier(ctx, value.URLRewrite.Path, &diags)}
		if value.URLRewrite.Hostname != nil {
			rewrite.Hostname = types.StringValue(string(*value.URLRewrite.Hostname))
		}
		out.URLRewrite = gatewayObject(ctx, httpRouteRewriteTypes, rewrite, &diags)
	}
	if value.ExtensionRef != nil {
		out.ExtensionRef = flattenGatewayRouteExtensionRef(ctx, value.ExtensionRef, &diags)
	}
	if value.CORS != nil {
		cors := value.CORS
		origins := make([]string, 0, len(cors.AllowOrigins))
		for _, origin := range cors.AllowOrigins {
			origins = append(origins, string(origin))
		}
		methods := make([]string, 0, len(cors.AllowMethods))
		for _, method := range cors.AllowMethods {
			methods = append(methods, string(method))
		}
		headers := make([]string, 0, len(cors.AllowHeaders))
		for _, header := range cors.AllowHeaders {
			headers = append(headers, string(header))
		}
		exposed := make([]string, 0, len(cors.ExposeHeaders))
		for _, header := range cors.ExposeHeaders {
			exposed = append(exposed, string(header))
		}
		credentials := types.BoolNull()
		if cors.AllowCredentials != nil {
			credentials = types.BoolValue(*cors.AllowCredentials)
		}
		maxAge := int64(cors.MaxAge)
		if cors.MaxAge == 0 {
			maxAge = 5
		}
		memberPrior := gatewayPriorObject(prior, "cors", httpRouteCORSTypes)
		out.CORS = gatewayObject(ctx, httpRouteCORSTypes, httpRouteCORS{
			AllowOrigins:     gatewayRouteFlattenStringSet(ctx, origins, gatewayPriorAttribute(memberPrior, "allow_origins"), &diags),
			AllowCredentials: credentials,
			AllowMethods:     gatewayRouteFlattenStringSet(ctx, methods, gatewayPriorAttribute(memberPrior, "allow_methods"), &diags),
			AllowHeaders:     gatewayRouteFlattenStringSet(ctx, headers, gatewayPriorAttribute(memberPrior, "allow_headers"), &diags),
			ExposeHeaders:    gatewayRouteFlattenStringSet(ctx, exposed, gatewayPriorAttribute(memberPrior, "expose_headers"), &diags),
			MaxAge:           types.Int64Value(maxAge),
		}, &diags)
	}
	return out, diags
}

// flattenHTTPRouteBackendRef applies API defaults and preserves backend filter
// list emptiness by pairing every returned backend with prior state by index.
func flattenHTTPRouteBackendRef(ctx context.Context, value gatewayv1.HTTPBackendRef, prior types.Object) (httpRouteBackendRef, diag.Diagnostics) {
	var diags diag.Diagnostics
	filtersPrior := gatewayPriorList(prior, "filters", types.ObjectType{AttrTypes: httpRouteFilterTypes})
	filters := make([]httpRouteFilter, 0, len(value.Filters))
	for index, filter := range value.Filters {
		filterPrior := gatewayPriorIndex(filtersPrior, index, httpRouteFilterTypes)
		model, d := flattenHTTPRouteFilter(ctx, filter, filterPrior)
		diags.Append(d...)
		filters = append(filters, model)
	}
	backend, weight := flattenGatewayRouteBackendRef(value.BackendRef)
	return httpRouteBackendRef{
		Group:     backend.Group,
		Kind:      backend.Kind,
		Name:      backend.Name,
		Namespace: backend.Namespace,
		Port:      backend.Port,
		Weight:    weight,
		Filters:   gatewayPreserveEmptyList(gatewayObjects(ctx, httpRouteFilterTypes, filters, &diags), gatewayPriorAttribute(prior, "filters")),
	}, diags
}

// flattenHTTPRouteMatch applies the nil-path default and uses prior positions
// for nested match lists so explicit empty headers/query_params remain stable.
func flattenHTTPRouteMatch(ctx context.Context, value gatewayv1.HTTPRouteMatch, prior types.Object) (httpRouteMatch, diag.Diagnostics) {
	var diags diag.Diagnostics
	pathValue := httpRouteDefaultPath()
	if value.Path != nil {
		typ, matchValue := "PathPrefix", "/"
		if value.Path.Type != nil {
			typ = string(*value.Path.Type)
		}
		if value.Path.Value != nil {
			matchValue = *value.Path.Value
		}
		pathValue = gatewayObject(ctx, httpRoutePathMatchTypes, httpRoutePathMatch{
			Type: types.StringValue(typ), Value: types.StringValue(matchValue),
		}, &diags)
	}
	headerPrior := gatewayPriorList(prior, "headers", types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes})
	headers := make([]gatewayRouteValueMatch, 0, len(value.Headers))
	for index, header := range value.Headers {
		_ = gatewayPriorIndex(headerPrior, index, gatewayRouteValueMatchTypes)
		typ := "Exact"
		if header.Type != nil {
			typ = string(*header.Type)
		}
		headers = append(headers, gatewayRouteValueMatch{
			Name: types.StringValue(string(header.Name)), Type: types.StringValue(typ), Value: types.StringValue(header.Value),
		})
	}
	queryPrior := gatewayPriorList(prior, "query_params", types.ObjectType{AttrTypes: gatewayRouteValueMatchTypes})
	queryParams := make([]gatewayRouteValueMatch, 0, len(value.QueryParams))
	for index, query := range value.QueryParams {
		_ = gatewayPriorIndex(queryPrior, index, gatewayRouteValueMatchTypes)
		typ := "Exact"
		if query.Type != nil {
			typ = string(*query.Type)
		}
		queryParams = append(queryParams, gatewayRouteValueMatch{
			Name: types.StringValue(string(query.Name)), Type: types.StringValue(typ), Value: types.StringValue(query.Value),
		})
	}
	method := types.StringNull()
	if value.Method != nil {
		method = types.StringValue(string(*value.Method))
	}
	return httpRouteMatch{
		Path:        pathValue,
		Headers:     gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteValueMatchTypes, headers, &diags), gatewayPriorAttribute(prior, "headers")),
		QueryParams: gatewayPreserveEmptyList(gatewayObjects(ctx, gatewayRouteValueMatchTypes, queryParams, &diags), gatewayPriorAttribute(prior, "query_params")),
		Method:      method,
	}, diags
}

// flattenHTTPRouteRule threads rule-level prior state into every positional
// nested list so API omission cannot erase explicit empty plan values.
func flattenHTTPRouteRule(ctx context.Context, value gatewayv1.HTTPRouteRule, prior types.Object) (httpRouteRule, diag.Diagnostics) {
	var diags diag.Diagnostics
	name := types.StringNull()
	if value.Name != nil {
		name = types.StringValue(string(*value.Name))
	}
	matchesPrior := gatewayPriorList(prior, "matches", types.ObjectType{AttrTypes: httpRouteMatchTypes})
	matches := make([]httpRouteMatch, 0, len(value.Matches))
	for index, match := range value.Matches {
		matchPrior := gatewayPriorIndex(matchesPrior, index, httpRouteMatchTypes)
		model, d := flattenHTTPRouteMatch(ctx, match, matchPrior)
		diags.Append(d...)
		matches = append(matches, model)
	}
	filtersPrior := gatewayPriorList(prior, "filters", types.ObjectType{AttrTypes: httpRouteFilterTypes})
	filters := make([]httpRouteFilter, 0, len(value.Filters))
	for index, filter := range value.Filters {
		filterPrior := gatewayPriorIndex(filtersPrior, index, httpRouteFilterTypes)
		model, d := flattenHTTPRouteFilter(ctx, filter, filterPrior)
		diags.Append(d...)
		filters = append(filters, model)
	}
	backendsPrior := gatewayPriorList(prior, "backend_refs", types.ObjectType{AttrTypes: httpRouteBackendRefTypes})
	backends := make([]httpRouteBackendRef, 0, len(value.BackendRefs))
	for index, backend := range value.BackendRefs {
		backendPrior := gatewayPriorIndex(backendsPrior, index, httpRouteBackendRefTypes)
		model, d := flattenHTTPRouteBackendRef(ctx, backend, backendPrior)
		diags.Append(d...)
		backends = append(backends, model)
	}
	timeoutsValue := types.ObjectNull(httpRouteTimeoutsTypes)
	if value.Timeouts != nil {
		request, backendRequest := types.StringNull(), types.StringNull()
		if value.Timeouts.Request != nil {
			request = types.StringValue(string(*value.Timeouts.Request))
		}
		if value.Timeouts.BackendRequest != nil {
			backendRequest = types.StringValue(string(*value.Timeouts.BackendRequest))
		}
		timeoutsValue = gatewayObject(ctx, httpRouteTimeoutsTypes, httpRouteTimeouts{Request: request, BackendRequest: backendRequest}, &diags)
	}
	return httpRouteRule{
		Name:        name,
		Matches:     gatewayPreserveEmptyList(gatewayObjects(ctx, httpRouteMatchTypes, matches, &diags), gatewayPriorAttribute(prior, "matches")),
		Filters:     gatewayPreserveEmptyList(gatewayObjects(ctx, httpRouteFilterTypes, filters, &diags), gatewayPriorAttribute(prior, "filters")),
		BackendRefs: gatewayPreserveEmptyList(gatewayObjects(ctx, httpRouteBackendRefTypes, backends, &diags), gatewayPriorAttribute(prior, "backend_refs")),
		Timeouts:    timeoutsValue,
	}, diags
}

// flattenHTTPRouteSpec converts API state to typed Terraform values and uses
// positional prior objects to retain null-versus-empty choices for atomic lists.
func flattenHTTPRouteSpec(ctx context.Context, spec gatewayv1.HTTPRouteSpec, prior *httpRouteSpec) (httpRouteSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	priorValue := types.ObjectNull(httpRouteSpecTypes())
	if prior != nil {
		priorValue = gatewayObject(ctx, httpRouteSpecTypes(), *prior, &diags)
	}
	out := httpRouteSpec{
		ParentRefs: types.ListNull(types.ObjectType{AttrTypes: gatewayRouteParentRefTypes}),
		Hostnames:  types.ListNull(types.StringType),
		Rules:      types.ListNull(types.ObjectType{AttrTypes: httpRouteRuleTypes}),
	}
	out.ParentRefs = flattenGatewayRouteParentRefs(ctx, spec.ParentRefs, gatewayPriorAttribute(priorValue, "parent_refs"), &diags)
	out.Hostnames = flattenGatewayRouteHostnames(ctx, spec.Hostnames, gatewayPriorAttribute(priorValue, "hostnames"), &diags)
	rulesPrior := gatewayPriorList(priorValue, "rules", types.ObjectType{AttrTypes: httpRouteRuleTypes})
	rules := make([]httpRouteRule, 0, len(spec.Rules))
	for index, rule := range spec.Rules {
		rulePrior := gatewayPriorIndex(rulesPrior, index, httpRouteRuleTypes)
		model, d := flattenHTTPRouteRule(ctx, rule, rulePrior)
		diags.Append(d...)
		rules = append(rules, model)
	}
	out.Rules = gatewayPreserveEmptyList(gatewayObjects(ctx, httpRouteRuleTypes, rules, &diags), rulesPrior)
	return out, diags
}

// httpRouteFilterSummary records known RequestRedirect member presence because
// the rule checks that member, not the filter type.
type httpRouteFilterSummary struct {
	requestRedirectPresent bool
}

// httpRouteExpectedFilterMember returns the standard union member paired with
// a filter type so the validator can mirror both directions of the CRD rule.
func httpRouteExpectedFilterMember(filterType string) string {
	switch filterType {
	case "RequestHeaderModifier":
		return "request_header_modifier"
	case "ResponseHeaderModifier":
		return "response_header_modifier"
	case "RequestMirror":
		return "request_mirror"
	case "RequestRedirect":
		return "request_redirect"
	case "URLRewrite":
		return "url_rewrite"
	case "ExtensionRef":
		return "extension_ref"
	case "CORS":
		return "cors"
	default:
		return ""
	}
}

// validateHTTPRouteSpec mirrors selected v1.6.3 Standard CEL constraints at
// plan time while skipping checks whose relevant typed values remain unknown.
func validateHTTPRouteSpec(ctx context.Context, spec httpRouteSpec) diag.Diagnostics {
	var diags diag.Diagnostics
	validateGatewayRouteParentRefs(ctx, spec.ParentRefs, "HTTPRoute", &diags)

	rules := spec.Rules
	if rules.IsNull() {
		// ValidateConfig sees an omitted Optional+Computed list as null; the API
		// default is a single rule with one PathPrefix "/" match.
		rules = httpRouteDefaultRules()
	}
	if rules.IsUnknown() {
		return diags
	}
	for index, value := range rules.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var rule httpRouteRule
		d := object.As(ctx, &rule, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		rulePath := path.Root("spec").AtName("rules").AtListIndex(index)
		filterSummary := validateHTTPRouteFilterList(ctx, rule.Filters, rulePath.AtName("filters"), &diags)
		if !rule.BackendRefs.IsUnknown() && !rule.BackendRefs.IsNull() && len(rule.BackendRefs.Elements()) > 0 && filterSummary.requestRedirectPresent {
			diags.AddAttributeError(
				rulePath.AtName("backend_refs"),
				"Conflicting HTTPRoute rule",
				"A rule with a request_redirect filter must not set backend_refs.",
			)
		}

		if !rule.BackendRefs.IsNull() && !rule.BackendRefs.IsUnknown() {
			for backendIndex, backendValue := range rule.BackendRefs.Elements() {
				backendObject, ok := backendValue.(types.Object)
				if !ok || backendObject.IsNull() || backendObject.IsUnknown() {
					continue
				}
				var backend httpRouteBackendRef
				d := backendObject.As(ctx, &backend, basetypes.ObjectAsOptions{})
				diags.Append(d...)
				if d.HasError() {
					continue
				}
				backendPath := rulePath.AtName("backend_refs").AtListIndex(backendIndex)
				validateGatewayRouteBackendPort(gatewayRouteBackendObject{
					Group: backend.Group, Kind: backend.Kind, Name: backend.Name, Namespace: backend.Namespace, Port: backend.Port,
				}, backendPath, "HTTPRoute", &diags)
				validateHTTPRouteFilterList(ctx, backend.Filters, backendPath.AtName("filters"), &diags)
			}
		}

		validateHTTPRouteMatchNames(ctx, rule.Matches, rulePath, &diags)
		for _, check := range []struct {
			member string
			where  string
		}{
			{member: "request_redirect", where: "a request_redirect filter"},
			{member: "url_rewrite", where: "a url_rewrite filter"},
		} {
			count, uncertain := httpRouteCountReplacePrefixFilters(ctx, rule.Filters, check.member, &diags)
			if count == 1 && !uncertain {
				validateHTTPRouteReplacePrefixMatch(ctx, rule.Matches, rulePath.AtName("matches"), check.where, &diags)
			}
			backendCount, backendUncertain := httpRouteCountBackendsWithOneReplacePrefixFilter(ctx, rule.BackendRefs, check.member, &diags)
			if backendCount == 1 && !backendUncertain {
				where := "a backend_refs " + check.member + " filter"
				validateHTTPRouteReplacePrefixMatch(ctx, rule.Matches, rulePath.AtName("matches"), where, &diags)
			}
		}
	}
	return diags
}

// validateHTTPRouteMatchNames checks header/query list-map keys at the match
// paths, applying the API's default match when Optional+Computed matches is null.
func validateHTTPRouteMatchNames(ctx context.Context, values types.List, rulePath path.Path, diags *diag.Diagnostics) {
	if values.IsNull() {
		values = httpRouteDefaultMatches()
	}
	if values.IsUnknown() {
		return
	}
	for index, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var match httpRouteMatch
		d := object.As(ctx, &match, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		matchPath := rulePath.AtName("matches").AtListIndex(index)
		validateGatewayRouteValueNames(ctx, match.Headers, matchPath.AtName("headers"), "headers", "HTTPRoute", diags)
		validateGatewayRouteValueNames(ctx, match.QueryParams, matchPath.AtName("query_params"), "query_params", "HTTPRoute", diags)
	}
}

// validateHTTPRouteFilterList mirrors list-level CEL composition constraints
// and validates each known filter union without letting unknown peers erase errors.
func validateHTTPRouteFilterList(ctx context.Context, values types.List, listPath path.Path, diags *diag.Diagnostics) httpRouteFilterSummary {
	var summary httpRouteFilterSummary
	if values.IsNull() {
		return summary
	}
	if values.IsUnknown() {
		return summary
	}
	counts := make(map[string]int)
	for index, value := range values.Elements() {
		filterPath := listPath.AtListIndex(index)
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		var filter httpRouteFilter
		d := object.As(ctx, &filter, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			continue
		}
		validateHTTPRouteFilter(ctx, object, filter, filterPath, diags)
		if filter.Type.IsUnknown() || filter.Type.IsNull() {
			// Unknown filter types cannot contribute to duplicate-type counts.
		} else {
			counts[filter.Type.ValueString()]++
		}
		if redirect, ok := object.Attributes()["request_redirect"]; ok && !redirect.IsUnknown() && !redirect.IsNull() {
			summary.requestRedirectPresent = true
		}
	}
	validateGatewayRouteUniqueFilters(counts, []string{"CORS", "RequestHeaderModifier", "ResponseHeaderModifier", "RequestRedirect", "URLRewrite"}, listPath, "HTTPRoute", diags)
	if counts["RequestRedirect"] > 0 && counts["URLRewrite"] > 0 {
		diags.AddAttributeError(
			listPath,
			"Conflicting HTTPRoute filters",
			"A filters list must not contain both a RequestRedirect and a URLRewrite filter.",
		)
	}
	return summary
}

// validateHTTPRouteFilter checks the tagged union and nested CEL combinations
// for a filter at either rule or backend level.
func validateHTTPRouteFilter(ctx context.Context, object types.Object, filter httpRouteFilter, filterPath path.Path, diags *diag.Diagnostics) {
	members := []string{
		"request_header_modifier", "response_header_modifier", "request_mirror", "request_redirect",
		"url_rewrite", "extension_ref", "cors",
	}
	validateGatewayRouteFilterUnion(object, filter.Type, members, httpRouteExpectedFilterMember, filterPath, "HTTPRoute", diags)

	for _, item := range []struct {
		name  string
		value types.Object
	}{
		{name: "request_header_modifier", value: filter.RequestHeaderModifier},
		{name: "response_header_modifier", value: filter.ResponseHeaderModifier},
	} {
		validateGatewayRouteHeaderModifier(ctx, item.value, filterPath.AtName(item.name), "HTTPRoute", diags)
	}

	validateGatewayRouteMirror(ctx, filter.RequestMirror, filterPath.AtName("request_mirror"), "HTTPRoute", diags)

	if !filter.RequestRedirect.IsNull() && !filter.RequestRedirect.IsUnknown() {
		var redirect httpRouteRedirect
		d := filter.RequestRedirect.As(ctx, &redirect, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() {
			validateHTTPRoutePathModifier(ctx, redirect.Path, filterPath.AtName("request_redirect").AtName("path"), diags)
		}
	}
	if !filter.URLRewrite.IsNull() && !filter.URLRewrite.IsUnknown() {
		var rewrite httpRouteRewrite
		d := filter.URLRewrite.As(ctx, &rewrite, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() {
			validateHTTPRoutePathModifier(ctx, rewrite.Path, filterPath.AtName("url_rewrite").AtName("path"), diags)
		}
	}
	if !filter.CORS.IsNull() && !filter.CORS.IsUnknown() {
		var cors httpRouteCORS
		d := filter.CORS.As(ctx, &cors, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if !d.HasError() {
			corsPath := filterPath.AtName("cors")
			validateHTTPRouteCORSWildcard(cors.AllowOrigins, corsPath.AtName("allow_origins"), "allow_origins", diags)
			validateHTTPRouteCORSWildcard(cors.AllowMethods, corsPath.AtName("allow_methods"), "allow_methods", diags)
			validateHTTPRouteCORSWildcard(cors.AllowHeaders, corsPath.AtName("allow_headers"), "allow_headers", diags)
		}
	}
}

// validateHTTPRoutePathModifier mirrors the four path-modifier CEL rules;
// known empty strings count as present, while unknown inputs defer the check.
func validateHTTPRoutePathModifier(ctx context.Context, value types.Object, valuePath path.Path, diags *diag.Diagnostics) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	var modifier httpRoutePathModifier
	d := value.As(ctx, &modifier, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return
	}
	if !modifier.Type.IsUnknown() && !modifier.ReplaceFullPath.IsUnknown() {
		typ := gatewayStringDefault(modifier.Type, "")
		if typ == "ReplaceFullPath" && modifier.ReplaceFullPath.IsNull() {
			diags.AddAttributeError(valuePath, "Invalid HTTPRoute path modifier", "replace_full_path must be set when type is ReplaceFullPath.")
		}
		if !modifier.ReplaceFullPath.IsNull() && typ != "ReplaceFullPath" {
			diags.AddAttributeError(valuePath, "Invalid HTTPRoute path modifier", "type must be ReplaceFullPath when replace_full_path is set.")
		}
	}
	if !modifier.Type.IsUnknown() && !modifier.ReplacePrefixMatch.IsUnknown() {
		typ := gatewayStringDefault(modifier.Type, "")
		if typ == "ReplacePrefixMatch" && modifier.ReplacePrefixMatch.IsNull() {
			diags.AddAttributeError(valuePath, "Invalid HTTPRoute path modifier", "replace_prefix_match must be set when type is ReplacePrefixMatch.")
		}
		if !modifier.ReplacePrefixMatch.IsNull() && typ != "ReplacePrefixMatch" {
			diags.AddAttributeError(valuePath, "Invalid HTTPRoute path modifier", "type must be ReplacePrefixMatch when replace_prefix_match is set.")
		}
	}
}

// validateHTTPRouteCORSWildcard mirrors the three Standard wildcard CEL rules
// and defers the whole set check if any element is unknown.
func validateHTTPRouteCORSWildcard(values types.Set, valuePath path.Path, field string, diags *diag.Diagnostics) {
	if values.IsNull() || values.IsUnknown() {
		return
	}
	items := values.Elements()
	containsWildcard, hasUnknown := false, false
	for _, item := range items {
		value, ok := item.(types.String)
		if !ok || value.IsNull() || value.IsUnknown() {
			hasUnknown = true
			continue
		}
		if value.ValueString() == "*" {
			containsWildcard = true
		}
	}
	if !hasUnknown && containsWildcard && len(items) > 1 {
		diags.AddAttributeError(
			valuePath,
			"Invalid HTTPRoute CORS wildcard",
			fmt.Sprintf("%s cannot contain \"*\" alongside other values.", field),
		)
	}
}

// httpRouteFilterUsesReplacePrefix evaluates the exact CEL predicate for one
// member; explicit empty replacement is present, and unknown inputs are uncertain.
func httpRouteFilterUsesReplacePrefix(ctx context.Context, filter httpRouteFilter, member string, diags *diag.Diagnostics) (bool, bool) {
	memberValue := filter.RequestRedirect
	if member == "url_rewrite" {
		memberValue = filter.URLRewrite
	}
	if memberValue.IsUnknown() {
		return false, true
	}
	if memberValue.IsNull() {
		return false, false
	}
	var pathValue types.Object
	if member == "request_redirect" {
		var redirect httpRouteRedirect
		d := memberValue.As(ctx, &redirect, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			return false, true
		}
		pathValue = redirect.Path
	} else {
		var rewrite httpRouteRewrite
		d := memberValue.As(ctx, &rewrite, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			return false, true
		}
		pathValue = rewrite.Path
	}
	if pathValue.IsUnknown() {
		return false, true
	}
	if pathValue.IsNull() {
		return false, false
	}
	var modifier httpRoutePathModifier
	d := pathValue.As(ctx, &modifier, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() {
		return false, true
	}
	if modifier.ReplacePrefixMatch.IsNull() {
		return false, false
	}
	if modifier.ReplacePrefixMatch.IsUnknown() || modifier.Type.IsUnknown() {
		return false, true
	}
	return !modifier.Type.IsNull() && modifier.Type.ValueString() == "ReplacePrefixMatch", false
}

// httpRouteCountReplacePrefixFilters applies CEL exists_one to one filter list;
// two known matches make the predicate false even if other entries are unknown.
func httpRouteCountReplacePrefixFilters(ctx context.Context, values types.List, member string, diags *diag.Diagnostics) (int, bool) {
	if values.IsNull() {
		return 0, false
	}
	if values.IsUnknown() {
		return 0, true
	}
	count, uncertain := 0, false
	for _, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			if value.IsUnknown() {
				uncertain = true
			}
			continue
		}
		var filter httpRouteFilter
		d := object.As(ctx, &filter, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			uncertain = true
			continue
		}
		matches, unknown := httpRouteFilterUsesReplacePrefix(ctx, filter, member, diags)
		if matches {
			count++
		}
		uncertain = uncertain || unknown
	}
	return count, uncertain
}

// httpRouteCountBackendsWithOneReplacePrefixFilter mirrors nested exists_one:
// each backend must have exactly one matching filter, then exactly one backend qualifies.
func httpRouteCountBackendsWithOneReplacePrefixFilter(ctx context.Context, values types.List, member string, diags *diag.Diagnostics) (int, bool) {
	if values.IsNull() {
		return 0, false
	}
	if values.IsUnknown() {
		return 0, true
	}
	count, uncertain := 0, false
	for _, value := range values.Elements() {
		object, ok := value.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			if value.IsUnknown() {
				uncertain = true
			}
			continue
		}
		var backend httpRouteBackendRef
		d := object.As(ctx, &backend, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() {
			uncertain = true
			continue
		}
		filters, unknown := httpRouteCountReplacePrefixFilters(ctx, backend.Filters, member, diags)
		if filters > 1 {
			continue
		}
		if unknown {
			uncertain = true
			continue
		}
		if filters == 1 {
			count++
		}
	}
	return count, uncertain
}

// validateHTTPRouteReplacePrefixMatch checks the rule match only after the
// surrounding CEL exists_one predicate is known to be true.
func validateHTTPRouteReplacePrefixMatch(ctx context.Context, values types.List, valuePath path.Path, where string, diags *diag.Diagnostics) {
	if values.IsNull() {
		values = httpRouteDefaultMatches()
	}
	if values.IsUnknown() {
		return
	}
	if len(values.Elements()) != 1 {
		diags.AddAttributeError(
			valuePath,
			"Invalid HTTPRoute ReplacePrefixMatch",
			fmt.Sprintf("When %s uses path.replace_prefix_match, the rule must have exactly one match, and its path type must be PathPrefix.", where),
		)
		return
	}
	object, ok := values.Elements()[0].(types.Object)
	if !ok || object.IsNull() || object.IsUnknown() {
		return
	}
	var match httpRouteMatch
	d := object.As(ctx, &match, basetypes.ObjectAsOptions{})
	diags.Append(d...)
	if d.HasError() || match.Path.IsUnknown() {
		return
	}
	pathType := "PathPrefix"
	if !match.Path.IsNull() {
		var pathMatch httpRoutePathMatch
		d := match.Path.As(ctx, &pathMatch, basetypes.ObjectAsOptions{})
		diags.Append(d...)
		if d.HasError() || pathMatch.Type.IsUnknown() {
			return
		}
		pathType = gatewayStringDefault(pathMatch.Type, "PathPrefix")
	}
	if pathType != "PathPrefix" {
		diags.AddAttributeError(
			valuePath,
			"Invalid HTTPRoute ReplacePrefixMatch",
			fmt.Sprintf("When %s uses path.replace_prefix_match, the rule must have exactly one match, and its path type must be PathPrefix.", where),
		)
	}
}
