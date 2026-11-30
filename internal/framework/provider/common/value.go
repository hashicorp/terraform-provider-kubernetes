// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"
	"math/big"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// ValueToJSON converts a known Terraform value to the JSON form Kubernetes
// accepts. Null attributes are left out: in a manifest they mean "not set".
func ValueToJSON(v attr.Value) (any, error) {
	if v == nil || v.IsNull() {
		return nil, nil
	}
	if v.IsUnknown() {
		return nil, fmt.Errorf("the value is not known yet")
	}
	switch v := v.(type) {
	case basetypes.DynamicValue:
		return ValueToJSON(v.UnderlyingValue())
	case basetypes.StringValue:
		return v.ValueString(), nil
	case basetypes.BoolValue:
		return v.ValueBool(), nil
	case basetypes.NumberValue:
		f := v.ValueBigFloat()
		if i, accuracy := f.Int64(); accuracy == big.Exact {
			return i, nil
		}
		n, _ := f.Float64()
		return n, nil
	case basetypes.ObjectValue:
		return membersToJSON(v.Attributes())
	case basetypes.MapValue:
		return membersToJSON(v.Elements())
	case basetypes.TupleValue:
		return elementsToJSON(v.Elements())
	case basetypes.ListValue:
		return elementsToJSON(v.Elements())
	case basetypes.SetValue:
		return elementsToJSON(v.Elements())
	}
	return nil, fmt.Errorf("unsupported value type %T", v)
}

func membersToJSON(members map[string]attr.Value) (any, error) {
	out := make(map[string]any, len(members))
	for name, member := range members {
		if member.IsNull() {
			continue
		}
		value, err := ValueToJSON(member)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = value
	}
	return out, nil
}

func elementsToJSON(elements []attr.Value) (any, error) {
	out := make([]any, len(elements))
	for i, element := range elements {
		value, err := ValueToJSON(element)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = value
	}
	return out, nil
}
