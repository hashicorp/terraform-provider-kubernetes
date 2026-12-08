// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	sdkschema "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// SDKv2BlockAdapter converts the value of a Framework block to and from the
// lists and maps that SDKv2 expanders and flatteners exchange, for a resource
// that still shares them with an SDKv2 resource or data source. A single
// nested attribute is a one-element list on the SDKv2 side.
type SDKv2BlockAdapter struct {
	typ        attr.Type
	root       string
	blocks     map[string]bool
	quantities map[string]bool
}

// NewSDKv2BlockAdapter adapts block, named root. quantities lists the dotted
// paths of maps that hold Kubernetes quantities, such as "spec.capacity".
func NewSDKv2BlockAdapter(root string, block schema.ListNestedBlock, quantities ...string) *SDKv2BlockAdapter {
	s := &SDKv2BlockAdapter{
		typ:        block.Type(),
		root:       root,
		blocks:     map[string]bool{root: true},
		quantities: map[string]bool{},
	}
	for _, key := range quantities {
		s.quantities[key] = true
	}
	s.walk(block.NestedObject.Blocks, root)
	return s
}

func (s *SDKv2BlockAdapter) walk(blocks map[string]schema.Block, prefix string) {
	for name, block := range blocks {
		key := prefix + "." + name
		s.blocks[key] = true
		if nested, ok := block.(schema.ListNestedBlock); ok {
			s.walk(nested.NestedObject.Blocks, key)
		}
	}
}

// Type returns the Framework type of the block.
func (s *SDKv2BlockAdapter) Type() attr.Type { return s.typ }

// ToSDKv2 returns the value as the SDKv2 expander reads it from ResourceData:
// null and unknown values become zero values, so Kubernetes chooses them.
func (s *SDKv2BlockAdapter) ToSDKv2(value attr.Value) []interface{} {
	list, _ := toSDKv2Value(value).([]interface{})
	return list
}

func toSDKv2Value(value attr.Value) interface{} {
	unset := value.IsNull() || value.IsUnknown()
	switch v := value.(type) {
	case basetypes.StringValue:
		return v.ValueString()
	case basetypes.BoolValue:
		return v.ValueBool()
	case basetypes.Int64Value:
		return int(v.ValueInt64())
	case basetypes.MapValue:
		result := make(map[string]interface{}, len(v.Elements()))
		for name, element := range v.Elements() {
			result[name] = toSDKv2Value(element)
		}
		return result
	case basetypes.SetValue:
		items := make([]interface{}, 0, len(v.Elements()))
		for _, element := range v.Elements() {
			items = append(items, toSDKv2Value(element))
		}
		return sdkschema.NewSet(sdkschema.HashString, items)
	case basetypes.ListValue:
		items := make([]interface{}, 0, len(v.Elements()))
		for _, element := range v.Elements() {
			items = append(items, toSDKv2Value(element))
		}
		return items
	case basetypes.ObjectValue:
		if unset {
			return nil
		}
		result := make(map[string]interface{}, len(v.Attributes()))
		for name, attribute := range v.Attributes() {
			child := toSDKv2Value(attribute)
			if _, single := attribute.(basetypes.ObjectValue); single {
				if child == nil {
					child = []interface{}{}
				} else {
					child = []interface{}{child}
				}
			}
			result[name] = child
		}
		return result
	}
	return nil
}

// FromSDKv2 converts SDKv2 flattener output into a value of the block's type.
// A string, number or bool that Kubernetes does not have is its zero value, as
// in SDKv2 state. prior, the plan after a write or the state on a read,
// decides whether an unset map, set or list is null or empty, and keeps the
// spelling of an equal quantity.
func (s *SDKv2BlockAdapter) FromSDKv2(raw []interface{}, prior attr.Value) (types.List, diag.Diagnostics) {
	var diags diag.Diagnostics
	value := s.fromSDKv2(s.typ, raw, prior, s.root, &diags)
	list, ok := value.(types.List)
	if !ok {
		diags.AddError("Unable to Record Kubernetes Object", fmt.Sprintf("Unexpected value type %T for %s. This is a bug in the provider.", value, s.root))
		return types.ListNull(s.typ.(types.ListType).ElemType), diags
	}
	return list, diags
}

func (s *SDKv2BlockAdapter) fromSDKv2(typ attr.Type, raw interface{}, prior attr.Value, key string, diags *diag.Diagnostics) attr.Value {
	value := reflect.ValueOf(raw)
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			value = reflect.Value{}
			break
		}
		value = value.Elem()
	}
	if set, ok := raw.(*sdkschema.Set); ok && set != nil {
		value = reflect.ValueOf(set.List())
	}

	switch t := typ.(type) {
	case basetypes.StringType:
		if value.IsValid() && value.Kind() == reflect.String && value.String() != "" {
			return types.StringValue(value.String())
		}
		return types.StringValue("")
	case basetypes.BoolType:
		if value.IsValid() && value.Kind() == reflect.Bool && value.Bool() {
			return types.BoolValue(true)
		}
		return types.BoolValue(false)
	case basetypes.Int64Type:
		if value.IsValid() && value.CanInt() && value.Int() != 0 {
			return types.Int64Value(value.Int())
		}
		return types.Int64Value(0)
	case basetypes.MapType:
		if !value.IsValid() || value.Kind() != reflect.Map || value.Len() == 0 {
			return unsetCollection(prior, types.MapNull(t.ElemType), types.MapValueMust(t.ElemType, map[string]attr.Value{}))
		}
		previous, _ := prior.(basetypes.MapValue)
		elements := make(map[string]attr.Value, value.Len())
		for _, name := range value.MapKeys() {
			element := attr.Value(stringElement(value.MapIndex(name)))
			if old, ok := previous.Elements()[name.String()]; ok && s.quantities[key] && quantitiesEqual(old, element) {
				element = old
			}
			elements[name.String()] = element
		}
		result, d := types.MapValue(t.ElemType, elements)
		diags.Append(d...)
		return result
	case basetypes.SetType:
		if !value.IsValid() || value.Kind() != reflect.Slice || value.Len() == 0 {
			return unsetCollection(prior, types.SetNull(t.ElemType), types.SetValueMust(t.ElemType, []attr.Value{}))
		}
		elements := make([]attr.Value, value.Len())
		for i := range elements {
			elements[i] = stringElement(value.Index(i))
		}
		result, d := types.SetValue(t.ElemType, elements)
		diags.Append(d...)
		return result
	case basetypes.ListType:
		if !value.IsValid() || value.Kind() != reflect.Slice || value.Len() == 0 {
			empty := types.ListValueMust(t.ElemType, []attr.Value{})
			if s.blocks[key] {
				return empty
			}
			return unsetCollection(prior, types.ListNull(t.ElemType), empty)
		}
		var previous []attr.Value
		if list, ok := prior.(basetypes.ListValue); ok {
			previous = list.Elements()
		}
		elements := make([]attr.Value, value.Len())
		for i := range elements {
			if _, object := t.ElemType.(basetypes.ObjectType); !object {
				elements[i] = stringElement(value.Index(i))
				continue
			}
			var old attr.Value
			if i < len(previous) {
				old = previous[i]
			}
			elements[i] = s.fromSDKv2(t.ElemType, value.Index(i).Interface(), old, key, diags)
		}
		result, d := types.ListValue(t.ElemType, elements)
		diags.Append(d...)
		return result
	case basetypes.ObjectType:
		if value.IsValid() && value.Kind() == reflect.Slice {
			// A single nested attribute: the flattener returns a list of at most one.
			if value.Len() == 0 {
				return types.ObjectNull(t.AttrTypes)
			}
			return s.fromSDKv2(typ, value.Index(0).Interface(), prior, key, diags)
		}
		if !value.IsValid() || value.Kind() != reflect.Map {
			return types.ObjectNull(t.AttrTypes)
		}
		var previous map[string]attr.Value
		if object, ok := prior.(basetypes.ObjectValue); ok {
			previous = object.Attributes()
		}
		attributes := make(map[string]attr.Value, len(t.AttrTypes))
		for name, child := range t.AttrTypes {
			var entry interface{}
			if found := value.MapIndex(reflect.ValueOf(name)); found.IsValid() {
				entry = found.Interface()
			}
			attributes[name] = s.fromSDKv2(child, entry, previous[name], key+"."+name, diags)
		}
		result, d := types.ObjectValue(t.AttrTypes, attributes)
		diags.Append(d...)
		return result
	}
	diags.AddError("Unable to Record Kubernetes Object", fmt.Sprintf("Unsupported type %s at %s. This is a bug in the provider.", typ, key))
	return nil
}

// unsetCollection records a map, set or list Kubernetes does not have: a prior
// empty value is kept, since Kubernetes does not distinguish it from null.
func unsetCollection(prior attr.Value, null, empty attr.Value) attr.Value {
	if prior != nil && prior.Equal(empty) {
		return empty
	}
	return null
}

// stringElement converts an element of a map, set or list of strings.
func stringElement(value reflect.Value) types.String {
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) && !value.IsNil() {
		value = value.Elem()
	}
	if value.IsValid() && value.Kind() == reflect.String {
		return types.StringValue(value.String())
	}
	return types.StringValue("")
}

func quantitiesEqual(a, b attr.Value) bool {
	left, ok := a.(basetypes.StringValue)
	right, ok2 := b.(basetypes.StringValue)
	if !ok || !ok2 || left.IsNull() || left.IsUnknown() || right.IsNull() || right.IsUnknown() {
		return false
	}
	return QuantityStringsEqual(left.ValueString(), right.ValueString())
}
