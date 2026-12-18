// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	resourcev1 "k8s.io/api/resource/v1"
)

// The API reads an empty list or map back as absent, and the specs of claims
// and templates are immutable, so an empty collection would plan a replacement
// on every run. Optional collections therefore take at least one element and
// are omitted otherwise.
const omitWhenEmpty = " Omit the attribute instead of setting it empty."

func objectList(description string, maximum int, attributes map[string]schema.Attribute) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Optional: true, Description: description + omitWhenEmpty,
		Validators:   []validator.List{listvalidator.SizeBetween(1, maximum)},
		NestedObject: schema.NestedAttributeObject{Attributes: attributes},
	}
}

func stringList(description string, maximum int) schema.ListAttribute {
	return schema.ListAttribute{
		Optional: true, ElementType: types.StringType, Description: description + omitWhenEmpty,
		Validators: []validator.List{listvalidator.SizeBetween(1, maximum)},
	}
}

// optionalString is an Optional string that rejects "", which the API reads
// back as absent.
func optionalString(description string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Description: description,
		Validators: append([]validator.String{stringvalidator.LengthAtLeast(1)}, validators...),
	}
}

func selectorsAttribute(description string) schema.ListNestedAttribute {
	return objectList(description, resourcev1.DeviceSelectorsMaxSize, map[string]schema.Attribute{
		"cel": schema.SingleNestedAttribute{
			Required: true, Description: "Selects devices with a CEL expression.",
			Attributes: map[string]schema.Attribute{
				"expression": schema.StringAttribute{
					Required:    true,
					Description: "CEL expression that Kubernetes evaluates for one device and that must return true for the device to match. It reads the device through `device.driver`, `device.attributes[\"<domain>\"]`, `device.capacity[\"<domain>\"]` and `device.allowMultipleAllocations`, for example `device.driver == \"gpu.example.com\" && device.attributes[\"gpu.example.com\"].model == \"a100\"`. Any other result, such as the error from an attribute that a device does not have, aborts the allocation, so check the driver first or test attributes with `has()`, for example `device.driver == \"gpu.example.com\" && has(device.attributes[\"gpu.example.com\"].model)`.",
					Validators:  []validator.String{stringvalidator.LengthBetween(1, resourcev1.CELSelectorExpressionMaxLength)},
				},
			},
		},
	})
}

// configAttribute is the driver configuration list of a DeviceClass or, with
// the requests it applies to, of a claim.
func configAttribute(description string, claim bool) schema.ListNestedAttribute {
	attributes := map[string]schema.Attribute{
		"opaque": schema.SingleNestedAttribute{
			Required: true, Description: "Configuration in a format that the driver defines. Kubernetes passes it to the driver without interpreting it.",
			Attributes: map[string]schema.Attribute{
				"driver": schema.StringAttribute{
					Required: true, Description: "Name of the DRA driver that the parameters are for, such as `gpu.example.com`. Other drivers ignore the entry.",
					Validators: []validator.String{stringvalidator.LengthBetween(1, 63)},
				},
				"parameters": schema.StringAttribute{
					Required:      true,
					Description:   "Parameters for the driver as a JSON object of at most 10 KiB, usually written with `jsonencode`. Drivers commonly expect `apiVersion` and `kind` members. A document that differs from the stored one only in key order, whitespace or escapes is not a change.",
					Validators:    []validator.String{jsonObjectValidator{}},
					PlanModifiers: []planmodifier.String{jsonKeepsState{}},
				},
			},
		},
	}
	if claim {
		attributes["requests"] = stringList("Names of the requests that the configuration applies to; without it, the configuration applies to every request. A subrequest of `first_available` is named `<request>/<subrequest>`, and the request name alone covers all its subrequests.", resourcev1.DeviceRequestsMaxSize)
	}
	return objectList(description, resourcev1.DeviceConfigMaxSize, attributes)
}

// requestAttributes are the attributes of an `exactly` request or, with sub,
// of a `first_available` subrequest. The API gives both the same fields, except
// that a subrequest has a name and no admin access.
func requestAttributes(sub bool) map[string]schema.Attribute {
	attributes := map[string]schema.Attribute{
		"device_class_name": schema.StringAttribute{
			Required: true, Description: "Name of the DeviceClass, such as a `kubernetes_device_class_v1`, whose selectors and configuration the request inherits.",
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		},
		"selectors": selectorsAttribute("Further conditions, each of which a device must meet in addition to the selectors of the DeviceClass."),
		"allocation_mode": schema.StringAttribute{
			Optional: true, Computed: true, Default: stringdefault.StaticString(string(resourcev1.DeviceAllocationModeExactCount)),
			Description: "`ExactCount` allocates `count` devices and is the default. `All` allocates every matching device of a pool and fails when one of them is already allocated.",
			Validators: []validator.String{stringvalidator.OneOf(
				string(resourcev1.DeviceAllocationModeExactCount), string(resourcev1.DeviceAllocationModeAll),
			)},
		},
		"count": schema.Int64Attribute{
			Optional: true, Computed: true, Description: "Number of devices to allocate with `allocation_mode = \"ExactCount\"`. Defaults to 1. Must not be set with `All`.",
			Validators:    []validator.Int64{int64validator.AtLeast(1)},
			PlanModifiers: []planmodifier.Int64{countDefault{}},
		},
		"tolerations": objectList("Device taints that the request tolerates. A device tainted `NoSchedule` or `NoExecute` is only allocated to a request that tolerates the taint. Device taints take effect from Kubernetes 1.36, or with the DRADeviceTaints feature gate on Kubernetes 1.34 and 1.35.", resourcev1.DeviceTolerationsMaxLength, map[string]schema.Attribute{
			"key": optionalString("Taint key that the toleration applies to. Without a key, `operator` must be `Exists` and every key matches."),
			"operator": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(string(resourcev1.DeviceTolerationOpEqual)),
				Description: "`Equal`, the default, matches a taint with the same value. `Exists` matches any value.",
				Validators: []validator.String{stringvalidator.OneOf(
					string(resourcev1.DeviceTolerationOpEqual), string(resourcev1.DeviceTolerationOpExists),
				)},
			},
			"value":  optionalString("Taint value that the toleration matches. Must not be set with `operator = \"Exists\"`."),
			"effect": optionalString("Taint effect to match, `NoSchedule` or `NoExecute`. Without it, every effect matches.", stringvalidator.OneOf(string(resourcev1.DeviceTaintEffectNoSchedule), string(resourcev1.DeviceTaintEffectNoExecute))),
			"toleration_seconds": schema.Int64Attribute{
				Optional: true, Description: "Seconds for which a `NoExecute` taint is tolerated before the Pods using the device are evicted. Without it, the taint is tolerated forever.",
			},
		}),
		"capacity": schema.SingleNestedAttribute{
			Optional: true, Description: "Amounts to consume of a device that several claims can share. Requires Kubernetes 1.36 or later, or the DRAConsumableCapacity feature gate on Kubernetes 1.34 and 1.35; other clusters do not keep it, which the provider reports as an error.",
			Attributes: map[string]schema.Attribute{
				"requests": schema.MapAttribute{
					Required: true, ElementType: types.StringType,
					Description:   "Quantity to consume of each device capacity, by capacity name, for example `{ memory = \"4Gi\" }`. A device qualifies when it has at least this much left.",
					Validators:    []validator.Map{mapvalidator.SizeAtLeast(1), common.QuantityMapValidator()},
					PlanModifiers: []planmodifier.Map{common.QuantityMapKeepsState{}},
				},
			},
		},
	}
	if sub {
		attributes["name"] = schema.StringAttribute{
			Required: true, Description: "Name of the subrequest, a DNS label. Constraints and configuration refer to it as `<request>/<subrequest>`.",
		}
	} else {
		attributes["admin_access"] = schema.BoolAttribute{
			Optional: true, Description: "Requests administrative access to the devices, for monitoring or management, regardless of other claims that use them. Kubernetes only accepts it in a namespace labelled `resource.kubernetes.io/admin-access = \"true\"`.",
		}
	}
	return attributes
}

// claimSpecAttribute is the ResourceClaimSpec that kubernetes_resource_claim_v1
// and kubernetes_resource_claim_template_v1 share.
func claimSpecAttribute(description string) schema.SingleNestedAttribute {
	exactly := schema.SingleNestedAttribute{
		Optional: true, Description: "Requests devices of one DeviceClass. Set either this or `first_available`.",
		Attributes: requestAttributes(false),
		Validators: []validator.Object{objectvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("first_available"))},
	}
	firstAvailable := objectList("Alternative subrequests in order of preference; the scheduler allocates the first one it can satisfy. Set either this or `exactly`.", resourcev1.FirstAvailableDeviceRequestMaxSize, requestAttributes(true))
	return schema.SingleNestedAttribute{
		Required: true, Description: description,
		Attributes: map[string]schema.Attribute{
			"devices": schema.SingleNestedAttribute{
				Required: true, Description: "Devices to allocate and how to configure them.",
				Attributes: map[string]schema.Attribute{
					"requests": schema.ListNestedAttribute{
						Required: true, Description: "Requests for devices, all of which must be satisfied. A container uses the devices of one request by naming it in its `resources.claims`.",
						Validators: []validator.List{listvalidator.SizeBetween(1, resourcev1.DeviceRequestsMaxSize)},
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"name": schema.StringAttribute{
								Required: true, Description: "Name of the request, a DNS label that is unique in the claim.",
							},
							"exactly":         exactly,
							"first_available": firstAvailable,
						}},
					},
					"constraints": objectList("Conditions that the devices allocated to several requests must meet together.", resourcev1.DeviceConstraintsMaxSize, map[string]schema.Attribute{
						"requests": stringList("Names of the requests that the constraint covers; without it, the constraint covers every request.", resourcev1.DeviceRequestsMaxSize),
						"match_attribute": optionalString("Fully qualified name of a device attribute, such as `gpu.example.com/numa`, whose value must be the same for all devices. Set either this or `distinct_attribute`.",
							stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("distinct_attribute"))),
						"distinct_attribute": optionalString("Fully qualified name of a device attribute whose value must differ between all devices, for example to get separate physical devices. Kubernetes applies it from 1.36, or with the DRAConsumableCapacity feature gate on Kubernetes 1.34 and 1.35."),
					}),
					"config": configAttribute("Driver configuration for the allocated devices. It does not influence which devices are allocated.", true),
				},
			},
		},
	}
}

// countDefault plans the count that Kubernetes assigns when none is
// configured: one device in ExactCount mode, none in any other mode.
type countDefault struct{}

func (countDefault) Description(context.Context) string {
	return "Defaults to 1 with allocation_mode ExactCount."
}
func (m countDefault) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (countDefault) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.ConfigValue.IsNull() {
		return
	}
	var mode types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, req.Path.ParentPath().AtName("allocation_mode"), &mode)...)
	switch {
	case mode.IsUnknown():
		resp.PlanValue = types.Int64Unknown()
	case mode.ValueString() == string(resourcev1.DeviceAllocationModeExactCount):
		resp.PlanValue = types.Int64Value(1)
	default:
		resp.PlanValue = types.Int64Null()
	}
}
