// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (r *ValidatingAdmissionPolicyBinding) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A Validating Admission Policy Binding binds a ValidatingAdmissionPolicy to the resources it validates, optionally with parameter resources, and sets how validation failures are enforced. A policy has no effect until a binding references it.",
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.BlockAll(ctx),
		},
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: `The unique ID for this terraform resource`,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"metadata": schema.SingleNestedAttribute{
				MarkdownDescription: `Standard object's metadata. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#metadata`,
				Required:            true,
				Attributes:          clusterScopedMetadataFields(),
			},
			"spec": schema.SingleNestedAttribute{
				MarkdownDescription: "Spec defines the desired behavior of the ValidatingAdmissionPolicyBinding.",
				Required:            true,
				Attributes: map[string]schema.Attribute{
					"match_resources": schema.SingleNestedAttribute{
						MarkdownDescription: "MatchResources declares what resources match this binding and will be validated by it. This is intersected with the policy's `match_constraints`, so only requests that are matched by the policy can be selected by this. If this is unset, all resources matched by the policy are validated by this binding. When `resource_rules` is unset, it does not constrain resource matching.",
						Optional:            true,
						Attributes:          matchResourcesFields(),
					},
					"param_ref": schema.SingleNestedAttribute{
						MarkdownDescription: "ParamRef specifies the parameter resource used to configure the admission control policy. It should point to a resource of the type specified in `param_kind` of the bound ValidatingAdmissionPolicy. If the policy specifies a `param_kind` and the resource referred to by `param_ref` does not exist, this binding is considered mis-configured and the `failure_policy` of the ValidatingAdmissionPolicy applied. If the policy does not specify a `param_kind` then this field is ignored, and the rules are evaluated without a param.",
						Optional:            true,
						Attributes:          paramRefFields(),
					},
					"policy_name": schema.StringAttribute{
						MarkdownDescription: "PolicyName references a ValidatingAdmissionPolicy name which the ValidatingAdmissionPolicyBinding binds to. If the referenced resource does not exist, this binding is considered invalid and will be ignored.",
						Required:            true,
					},
					"validation_actions": schema.SetAttribute{
						MarkdownDescription: "ValidationActions declares how validations of the referenced ValidatingAdmissionPolicy are enforced. `Deny` rejects the request, `Warn` reports the failure to the client in HTTP warning headers, and `Audit` includes it in the published audit event for the request. `Deny` and `Warn` may not be used together. Failures defined by the policy's `failure_policy` are enforced according to these actions only if it is set to `Fail`.",
						Required:            true,
						ElementType:         types.StringType,
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
							setvalidator.ValueStringsAre(stringvalidator.OneOf("Deny", "Warn", "Audit")),
							denyWithoutWarn{},
						},
					},
				},
			},
		},
	}
}

func clusterScopedMetadataFields() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"annotations": schema.MapAttribute{
			MarkdownDescription: `Annotations is an unstructured key value map stored with a resource that may be set by external tools to store and retrieve arbitrary metadata. They are not queryable and should be preserved when modifying objects. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/annotations`,
			ElementType:         types.StringType,
			Optional:            true,
		},
		"generate_name": schema.StringAttribute{
			MarkdownDescription: "GenerateName is an optional prefix, used by the server, to generate a unique name ONLY IF the Name field has not been provided. Exactly one of `name` or `generate_name` must be set. Changing this forces a new resource to be created. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#idempotency",
			Optional:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"generation": schema.Int64Attribute{
			MarkdownDescription: `A sequence number representing a specific generation of the desired state. Populated by the system. Read-only.`,
			Computed:            true,
		},
		"labels": schema.MapAttribute{
			MarkdownDescription: `Map of string keys and values that can be used to organize and categorize (scope and select) objects. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels`,
			ElementType:         types.StringType,
			Optional:            true,
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name must be unique among ValidatingAdmissionPolicyBindings. Exactly one of `name` or `generate_name` must be set. Changing this forces a new resource to be created. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names#names",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
				stringplanmodifier.RequiresReplace(),
			},
			Validators: []validator.String{
				stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("generate_name")),
			},
		},
		"resource_version": schema.StringAttribute{
			MarkdownDescription: `An opaque value that represents the internal version of this object that can be used by clients to determine when objects have changed. Populated by the system. Read-only. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#concurrency-control-and-consistency`,
			Computed:            true,
		},
		"uid": schema.StringAttribute{
			MarkdownDescription: `UID is the unique in time and space value for this object. Populated by the system. Read-only. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names#uids`,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
	}
}

// matchResourcesFields is the policy's match constraints with object_selector
// as the label selector itself, as in the Kubernetes API.
func matchResourcesFields() map[string]schema.Attribute {
	fields := matchConstraintsFields()
	fields["object_selector"] = schema.SingleNestedAttribute{
		Description: "ObjectSelector decides whether to run the validation based on if the object has matching labels.",
		Optional:    true,
		Attributes:  labelSelectorFields(),
	}
	return fields
}

func paramRefFields() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name": schema.StringAttribute{
			MarkdownDescription: "Name is the name of the resource being referenced. Exactly one of `name` or `selector` must be set.",
			Optional:            true,
			Validators: []validator.String{
				stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("selector")),
			},
		},
		"namespace": schema.StringAttribute{
			MarkdownDescription: "Namespace is the namespace of the referenced resource. Allows limiting the search for params to a specific namespace. Applies to both `name` and `selector`. If `param_kind` is cluster-scoped, this field must be unset. If `param_kind` is namespace-scoped and this is unset, the namespace of the object being evaluated for admission is used, so the binding must not match any cluster-scoped resources.",
			Optional:            true,
		},
		"parameter_not_found_action": schema.StringAttribute{
			MarkdownDescription: "ParameterNotFoundAction controls the behavior of the binding when the resource exists, and `name` or `selector` is valid, but there are no parameters matched by the binding. If set to `Allow`, no matched parameters is treated as a successful validation by the binding. If set to `Deny`, no matched parameters is subject to the `failure_policy` of the policy.",
			Required:            true,
			Validators: []validator.String{
				stringvalidator.OneOf("Allow", "Deny"),
			},
		},
		"selector": schema.SingleNestedAttribute{
			MarkdownDescription: "Selector can be used to match multiple param objects based on their labels. Supply `{}` to match all resources of the `param_kind`. If multiple params are found, they are all evaluated with the policy expressions and the results are ANDed together. Exactly one of `name` or `selector` must be set.",
			Optional:            true,
			Attributes:          labelSelectorFields(),
		},
	}
}

// denyWithoutWarn rejects validation_actions that combine Deny and Warn, which
// the API server refuses.
type denyWithoutWarn struct{}

func (denyWithoutWarn) Description(context.Context) string {
	return "Deny and Warn may not be used together"
}

func (v denyWithoutWarn) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v denyWithoutWarn) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	found := map[string]bool{}
	for _, element := range req.ConfigValue.Elements() {
		if action, ok := element.(types.String); ok && !action.IsUnknown() {
			found[action.ValueString()] = true
		}
	}
	if found["Deny"] && found["Warn"] {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid validation_actions", "Deny and Warn may not be used together.")
	}
}
