// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	resourcev1 "k8s.io/api/resource/v1"
	kresource "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
)

// The models decode nested attributes into pointers and slices, where nil is
// null. The schema rejects empty collections, so nil is also what the API's
// absent fields flatten to.

type selectorModel struct {
	CEL *celSelectorModel `tfsdk:"cel"`
}

type celSelectorModel struct {
	Expression types.String `tfsdk:"expression"`
}

type opaqueModel struct {
	Driver     types.String `tfsdk:"driver"`
	Parameters types.String `tfsdk:"parameters"`
}

type claimSpecModel struct {
	Devices *deviceClaimModel `tfsdk:"devices"`
}

type deviceClaimModel struct {
	Requests    []deviceRequestModel `tfsdk:"requests"`
	Constraints []constraintModel    `tfsdk:"constraints"`
	Config      []claimConfigModel   `tfsdk:"config"`
}

type deviceRequestModel struct {
	Name           types.String       `tfsdk:"name"`
	Exactly        *exactRequestModel `tfsdk:"exactly"`
	FirstAvailable []subRequestModel  `tfsdk:"first_available"`
}

// requestModel holds the fields that an exact request and a subrequest share.
type requestModel struct {
	DeviceClassName types.String      `tfsdk:"device_class_name"`
	Selectors       []selectorModel   `tfsdk:"selectors"`
	AllocationMode  types.String      `tfsdk:"allocation_mode"`
	Count           types.Int64       `tfsdk:"count"`
	Tolerations     []tolerationModel `tfsdk:"tolerations"`
	Capacity        *capacityModel    `tfsdk:"capacity"`
}

type exactRequestModel struct {
	requestModel
	AdminAccess types.Bool `tfsdk:"admin_access"`
}

type subRequestModel struct {
	requestModel
	Name types.String `tfsdk:"name"`
}

type tolerationModel struct {
	Key               types.String `tfsdk:"key"`
	Operator          types.String `tfsdk:"operator"`
	Value             types.String `tfsdk:"value"`
	Effect            types.String `tfsdk:"effect"`
	TolerationSeconds types.Int64  `tfsdk:"toleration_seconds"`
}

type capacityModel struct {
	Requests types.Map `tfsdk:"requests"`
}

type constraintModel struct {
	Requests          []types.String `tfsdk:"requests"`
	MatchAttribute    types.String   `tfsdk:"match_attribute"`
	DistinctAttribute types.String   `tfsdk:"distinct_attribute"`
}

type claimConfigModel struct {
	Requests []types.String `tfsdk:"requests"`
	Opaque   *opaqueModel   `tfsdk:"opaque"`
}

func expandSelectors(selectors []selectorModel) []resourcev1.DeviceSelector {
	var out []resourcev1.DeviceSelector
	for _, selector := range selectors {
		out = append(out, resourcev1.DeviceSelector{CEL: &resourcev1.CELDeviceSelector{Expression: selector.CEL.Expression.ValueString()}})
	}
	return out
}

func flattenSelectors(selectors []resourcev1.DeviceSelector) []selectorModel {
	var out []selectorModel
	for _, selector := range selectors {
		var item selectorModel
		if selector.CEL != nil {
			item.CEL = &celSelectorModel{Expression: types.StringValue(selector.CEL.Expression)}
		}
		out = append(out, item)
	}
	return out
}

func (m *opaqueModel) expand() resourcev1.DeviceConfiguration {
	return resourcev1.DeviceConfiguration{Opaque: &resourcev1.OpaqueDeviceConfiguration{
		Driver: m.Driver.ValueString(), Parameters: runtime.RawExtension{Raw: canonicalJSON(m.Parameters.ValueString())},
	}}
}

// flattenOpaque keeps the prior spelling of parameters that hold the same
// value, so that state does not alternate between the configured document and
// the one Kubernetes returns.
func flattenOpaque(config resourcev1.DeviceConfiguration, prior *opaqueModel) *opaqueModel {
	if config.Opaque == nil {
		return nil
	}
	out := &opaqueModel{Driver: types.StringValue(config.Opaque.Driver), Parameters: types.StringValue(string(config.Opaque.Parameters.Raw))}
	if prior != nil && sameJSON(prior.Parameters.ValueString(), out.Parameters.ValueString()) {
		out.Parameters = prior.Parameters
	}
	return out
}

// elementAt returns the element of prior state that corresponds to index i of
// a list read from Kubernetes, or a zero value where state has none.
func elementAt[T any](list []T, i int) T {
	var zero T
	if i < len(list) {
		return list[i]
	}
	return zero
}

func expandStrings(values []types.String) []string {
	var out []string
	for _, value := range values {
		out = append(out, value.ValueString())
	}
	return out
}

func flattenStrings(values []string) []types.String {
	var out []types.String
	for _, value := range values {
		out = append(out, types.StringValue(value))
	}
	return out
}

// flattenOptional reads the zero value of an omitempty API field as null.
func flattenOptional(value string) types.String {
	if value == "" {
		return types.StringNull()
	}
	return types.StringValue(value)
}

// expand converts the shared request fields, carried in the API's subrequest
// type. at locates the request for diagnostics.
func (m requestModel) expand(at path.Path, diags *diag.Diagnostics) resourcev1.DeviceSubRequest {
	out := resourcev1.DeviceSubRequest{
		DeviceClassName: m.DeviceClassName.ValueString(),
		Selectors:       expandSelectors(m.Selectors),
		AllocationMode:  resourcev1.DeviceAllocationMode(m.AllocationMode.ValueString()),
		Count:           m.Count.ValueInt64(),
	}
	for _, toleration := range m.Tolerations {
		out.Tolerations = append(out.Tolerations, resourcev1.DeviceToleration{
			Key:               toleration.Key.ValueString(),
			Operator:          resourcev1.DeviceTolerationOperator(toleration.Operator.ValueString()),
			Value:             toleration.Value.ValueString(),
			Effect:            resourcev1.DeviceTaintEffect(toleration.Effect.ValueString()),
			TolerationSeconds: toleration.TolerationSeconds.ValueInt64Pointer(),
		})
	}
	if m.Capacity != nil {
		out.Capacity = &resourcev1.CapacityRequirements{Requests: map[resourcev1.QualifiedName]kresource.Quantity{}}
		for name, value := range m.Capacity.Requests.Elements() {
			quantity, err := kresource.ParseQuantity(value.(types.String).ValueString())
			if err != nil {
				diags.AddAttributeError(at.AtName("capacity").AtName("requests").AtMapKey(name), "Invalid quantity", err.Error())
			}
			out.Capacity.Requests[resourcev1.QualifiedName(name)] = quantity
		}
	}
	return out
}

// flattenRequest keeps the prior spelling of capacity quantities that are
// equal, such as 4096Mi for the 4Gi that Kubernetes returns.
func flattenRequest(request resourcev1.DeviceSubRequest, prior requestModel) requestModel {
	out := requestModel{
		DeviceClassName: types.StringValue(request.DeviceClassName),
		Selectors:       flattenSelectors(request.Selectors),
		AllocationMode:  types.StringValue(string(request.AllocationMode)),
		Count:           types.Int64Null(),
	}
	if request.Count != 0 {
		out.Count = types.Int64Value(request.Count)
	}
	for _, toleration := range request.Tolerations {
		out.Tolerations = append(out.Tolerations, tolerationModel{
			Key:               flattenOptional(toleration.Key),
			Operator:          types.StringValue(string(toleration.Operator)),
			Value:             flattenOptional(toleration.Value),
			Effect:            flattenOptional(string(toleration.Effect)),
			TolerationSeconds: types.Int64PointerValue(toleration.TolerationSeconds),
		})
	}
	if request.Capacity != nil {
		requests := map[string]attr.Value{}
		for name, quantity := range request.Capacity.Requests {
			requests[string(name)] = types.StringValue(quantity.String())
		}
		out.Capacity = &capacityModel{Requests: types.MapValueMust(types.StringType, requests)}
		if prior.Capacity != nil && common.QuantityMapsEqual(prior.Capacity.Requests, out.Capacity.Requests) {
			out.Capacity = prior.Capacity
		}
	}
	return out
}

func (m *claimSpecModel) expand(at path.Path, diags *diag.Diagnostics) resourcev1.ResourceClaimSpec {
	var out resourcev1.ResourceClaimSpec
	requests := at.AtName("devices").AtName("requests")
	for i, request := range m.Devices.Requests {
		item := resourcev1.DeviceRequest{Name: request.Name.ValueString()}
		if exactly := request.Exactly; exactly != nil {
			shared := exactly.expand(requests.AtListIndex(i).AtName("exactly"), diags)
			item.Exactly = &resourcev1.ExactDeviceRequest{
				DeviceClassName: shared.DeviceClassName, Selectors: shared.Selectors,
				AllocationMode: shared.AllocationMode, Count: shared.Count,
				Tolerations: shared.Tolerations, Capacity: shared.Capacity,
				AdminAccess: exactly.AdminAccess.ValueBoolPointer(),
			}
		}
		for j, sub := range request.FirstAvailable {
			shared := sub.expand(requests.AtListIndex(i).AtName("first_available").AtListIndex(j), diags)
			shared.Name = sub.Name.ValueString()
			item.FirstAvailable = append(item.FirstAvailable, shared)
		}
		out.Devices.Requests = append(out.Devices.Requests, item)
	}
	for _, constraint := range m.Devices.Constraints {
		out.Devices.Constraints = append(out.Devices.Constraints, resourcev1.DeviceConstraint{
			Requests:          expandStrings(constraint.Requests),
			MatchAttribute:    (*resourcev1.FullyQualifiedName)(constraint.MatchAttribute.ValueStringPointer()),
			DistinctAttribute: (*resourcev1.FullyQualifiedName)(constraint.DistinctAttribute.ValueStringPointer()),
		})
	}
	for _, config := range m.Devices.Config {
		out.Devices.Config = append(out.Devices.Config, resourcev1.DeviceClaimConfiguration{
			Requests: expandStrings(config.Requests), DeviceConfiguration: config.Opaque.expand(),
		})
	}
	return out
}

// flattenClaimSpec converts the spec read from Kubernetes. prior is the spec
// in state or in the plan, if any, whose spelling of equal values is kept.
func flattenClaimSpec(spec resourcev1.ResourceClaimSpec, prior *claimSpecModel) *claimSpecModel {
	var old deviceClaimModel
	if prior != nil && prior.Devices != nil {
		old = *prior.Devices
	}
	devices := &deviceClaimModel{}
	for i, request := range spec.Devices.Requests {
		before := elementAt(old.Requests, i)
		item := deviceRequestModel{Name: types.StringValue(request.Name)}
		if exactly := request.Exactly; exactly != nil {
			var shared requestModel
			if before.Exactly != nil {
				shared = before.Exactly.requestModel
			}
			item.Exactly = &exactRequestModel{
				requestModel: flattenRequest(resourcev1.DeviceSubRequest{
					DeviceClassName: exactly.DeviceClassName, Selectors: exactly.Selectors,
					AllocationMode: exactly.AllocationMode, Count: exactly.Count,
					Tolerations: exactly.Tolerations, Capacity: exactly.Capacity,
				}, shared),
				AdminAccess: types.BoolPointerValue(exactly.AdminAccess),
			}
		}
		for j, sub := range request.FirstAvailable {
			item.FirstAvailable = append(item.FirstAvailable, subRequestModel{
				requestModel: flattenRequest(sub, elementAt(before.FirstAvailable, j).requestModel), Name: types.StringValue(sub.Name),
			})
		}
		devices.Requests = append(devices.Requests, item)
	}
	for _, constraint := range spec.Devices.Constraints {
		devices.Constraints = append(devices.Constraints, constraintModel{
			Requests:          flattenStrings(constraint.Requests),
			MatchAttribute:    types.StringPointerValue((*string)(constraint.MatchAttribute)),
			DistinctAttribute: types.StringPointerValue((*string)(constraint.DistinctAttribute)),
		})
	}
	for i, config := range spec.Devices.Config {
		devices.Config = append(devices.Config, claimConfigModel{
			Requests: flattenStrings(config.Requests), Opaque: flattenOpaque(config.DeviceConfiguration, elementAt(old.Config, i).Opaque),
		})
	}
	return &claimSpecModel{Devices: devices}
}
