// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
)

func (r *Env) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// SDKv2 validation.StringIsNotWhiteSpace
	notWhiteSpace := stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must not be empty or whitespace")

	// key, name and optional in config_map_key_ref and secret_key_ref. SDKv2 sent and
	// stored "" and false when they were unset; the defaults keep that, so state written by
	// SDKv2 plans no change.
	keySelectorAttributes := func(keyDescription, optionalDescription string) map[string]schema.Attribute {
		return map[string]schema.Attribute{
			"key": schema.StringAttribute{
				MarkdownDescription: keyDescription,
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"optional": schema.BoolAttribute{
				MarkdownDescription: optionalDescription,
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
		}
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "This resource provides a way to manage environment variables in resources that were created outside of Terraform. This resource provides functionality similar to the `kubectl set env` command.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of this resource.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"container": schema.StringAttribute{
				MarkdownDescription: "Name of the container for which we are updating the environment variables.",
				Optional:            true,
				Validators:          []validator.String{notWhiteSpace},
			},
			"init_container": schema.StringAttribute{
				MarkdownDescription: "Name of the initContainer for which we are updating the environment variables.",
				Optional:            true,
				Validators:          []validator.String{notWhiteSpace},
			},
			"api_version": schema.StringAttribute{
				MarkdownDescription: "Resource API version",
				Required:            true,
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "Resource Kind",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOfCaseInsensitive("CronJob", "Deployment", "Pod", "DaemonSet", "replicationcontroller", "StatefulSet", "ReplicaSet"),
				},
			},
			"force": schema.BoolAttribute{
				MarkdownDescription: "Force overwriting environments that were created or edited outside of Terraform.",
				Optional:            true,
			},
			"field_manager": schema.StringAttribute{
				MarkdownDescription: "Set the name of the field manager for the specified environment variables.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(defaultFieldManagerName),
			},
		},
		Blocks: map[string]schema.Block{
			// ListNestedBlock keeps SDKv2's metadata.0.* state shape.
			"metadata": schema.ListNestedBlock{
				MarkdownDescription: "Exactly one metadata block is required.",
				Validators: []validator.List{
					listvalidator.IsRequired(),   // SDKv2 Required: true
					listvalidator.SizeAtLeast(1), // SDKv2 Required: true sets MinItems 1
					listvalidator.SizeAtMost(1),  // SDKv2 MaxItems: 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the resource.",
							Required:            true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"namespace": schema.StringAttribute{
							MarkdownDescription: "The namespace of the resource.",
							Optional:            true,
							PlanModifiers: []planmodifier.String{
								// SDKv2 stores an unset namespace as "", the framework as null.
								// Without this exemption, plan -refresh=false after an upgrade
								// replaces the resource.
								stringplanmodifier.RequiresReplaceIf(
									func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
										sdkv2UnsetBecomingNull := req.StateValue.Equal(types.StringValue("")) && req.PlanValue.IsNull()
										resp.RequiresReplace = !sdkv2UnsetBecomingNull
									},
									namespaceRequiresReplaceDescription,
									namespaceRequiresReplaceDescription,
								),
							},
						},
					},
				},
			},
			"env": schema.ListNestedBlock{
				MarkdownDescription: "List of custom values used to represent environment variables. At least one env block is required.",
				Validators: []validator.List{
					listvalidator.IsRequired(),   // SDKv2 Required: true
					listvalidator.SizeAtLeast(1), // SDKv2 Required: true sets MinItems 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "Name of the environment variable. Must be a C_IDENTIFIER",
							Required:            true,
						},
						"value": schema.StringAttribute{
							MarkdownDescription: `Variable references $(VAR_NAME) are expanded using the previous defined environment variables in the container and any service environment variables. If a variable cannot be resolved, the reference in the input string will be unchanged. The $(VAR_NAME) syntax can be escaped with a double $$, ie: $$(VAR_NAME). Escaped references will never be expanded, regardless of whether the variable exists or not. Defaults to "".`,
							Optional:            true,
							Computed:            true,
							// SDKv2 stored and sent "" for an unset value.
							Default: stringdefault.StaticString(""),
						},
					},
					Blocks: map[string]schema.Block{
						"value_from": schema.ListNestedBlock{
							MarkdownDescription: "Source for the environment variable's value",
							Validators: []validator.List{
								listvalidator.SizeAtMost(1),
							},
							NestedObject: schema.NestedBlockObject{
								Blocks: map[string]schema.Block{
									"config_map_key_ref": schema.ListNestedBlock{
										MarkdownDescription: "Selects a key of a ConfigMap.",
										Validators: []validator.List{
											listvalidator.SizeAtMost(1),
										},
										NestedObject: schema.NestedBlockObject{
											Attributes: keySelectorAttributes(
												"The key to select.",
												"Specify whether the ConfigMap or its key must be defined.",
											),
										},
									},
									"field_ref": schema.ListNestedBlock{
										MarkdownDescription: "Selects a field of the pod: supports metadata.name, metadata.namespace, metadata.labels, metadata.annotations, spec.nodeName, spec.serviceAccountName, status.podIP.",
										Validators: []validator.List{
											listvalidator.SizeAtMost(1),
										},
										NestedObject: schema.NestedBlockObject{
											Attributes: map[string]schema.Attribute{
												"api_version": schema.StringAttribute{
													MarkdownDescription: `Version of the schema the FieldPath is written in terms of, defaults to "v1".`,
													Optional:            true,
													Computed:            true,
													Default:             stringdefault.StaticString("v1"),
												},
												"field_path": schema.StringAttribute{
													MarkdownDescription: "Path of the field to select in the specified API version",
													Optional:            true,
												},
											},
										},
									},
									"resource_field_ref": schema.ListNestedBlock{
										MarkdownDescription: "Selects a resource of the container: only resources limits and requests (limits.cpu, limits.memory, limits.ephemeral-storage, requests.cpu, requests.memory and requests.ephemeral-storage) are currently supported.",
										Validators: []validator.List{
											listvalidator.SizeAtMost(1),
										},
										NestedObject: schema.NestedBlockObject{
											Attributes: map[string]schema.Attribute{
												"container_name": schema.StringAttribute{
													Optional: true,
												},
												"divisor": schema.StringAttribute{
													Optional: true,
													Computed: true,
													Default:  stringdefault.StaticString("1"),
													Validators: []validator.String{
														resourceQuantityValidator{},
													},
												},
												"resource": schema.StringAttribute{
													MarkdownDescription: "Resource to select",
													Required:            true,
												},
											},
										},
									},
									"secret_key_ref": schema.ListNestedBlock{
										MarkdownDescription: "Selects a key of a secret in the pod's namespace.",
										Validators: []validator.List{
											listvalidator.SizeAtMost(1),
										},
										NestedObject: schema.NestedBlockObject{
											Attributes: keySelectorAttributes(
												"The key of the secret to select from. Must be a valid secret key.",
												"Specify whether the Secret or its key must be defined.",
											),
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

// resourceQuantityValidator is SDKv2's validateResourceQuantity.
type resourceQuantityValidator struct{}

func (resourceQuantityValidator) Description(_ context.Context) string {
	return "value must be a Kubernetes resource quantity"
}

func (v resourceQuantityValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (resourceQuantityValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := k8sresource.ParseQuantity(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid resource quantity", err.Error())
	}
}
