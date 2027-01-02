// Copyright IBM Corp. 2017, 2027
// SPDX-License-Identifier: MPL-2.0

package authenticationv1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"

	authv1 "k8s.io/api/authentication/v1"
)

// Schema mirrors the SDKv2 schema with one deliberate break (4.0): spec and
// spec.bound_object_ref were Optional+Computed blocks and are now ListNestedAttributes,
// because a framework block cannot be computed. The state wire shape, a list of one object,
// is unchanged, so SDKv2 state decodes as is; only the HCL changes from `spec { }` to
// `spec = [{ }]`.
//
// Every spec field was ForceNew. RequiresReplace sits on the leaves rather than on spec: a
// list-level RequiresReplace would compare the whole object, including the nested computed
// values the framework marks unknown on any non-empty plan and the "" SDKv2 stored for unset
// bound_object_ref fields.
//
// SizeAtLeast(1) rejects an empty spec or bound_object_ref list. SDKv2 read zero blocks as
// omitted and kept the computed values, but a configured [] cannot be planned as the prior
// state, so it would force a new token. Omission is expressed with null instead.
func (r *TokenRequestV1) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "TokenRequest requests a token for a given service account.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique ID for this terraform resource",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"spec": schema.ListNestedAttribute{
				MarkdownDescription: authv1.TokenRequest{}.Spec.SwaggerDoc()["spec"],
				Optional:            true,
				Computed:            true,
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.SizeAtMost(1),
				},
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
					requiresReplaceIfLengthChanges(),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"audiences": schema.ListAttribute{
							MarkdownDescription: "Audiences are the intendend audiences of the token. A recipient of a token must identify themself with an identifier in the list of audiences of the token, and otherwise should reject the token. A token issued for multiple audiences may be used to authenticate against any of the audiences listed but implies a high degree of trust between the target audiences.",
							ElementType:         types.StringType,
							Optional:            true,
							Computed:            true,
							PlanModifiers: []planmodifier.List{
								listplanmodifier.UseStateForUnknown(),
								listplanmodifier.RequiresReplace(),
							},
						},
						"bound_object_ref": schema.ListNestedAttribute{
							MarkdownDescription: authv1.TokenRequest{}.Spec.SwaggerDoc()["boundObjectRef"],
							Optional:            true,
							Computed:            true,
							Validators: []validator.List{
								listvalidator.SizeAtLeast(1),
								listvalidator.SizeAtMost(1),
							},
							PlanModifiers: []planmodifier.List{
								listplanmodifier.UseStateForUnknown(),
								requiresReplaceIfLengthChanges(),
							},
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"api_version": schema.StringAttribute{
										MarkdownDescription: "API version of the referent.",
										Optional:            true,
										PlanModifiers: []planmodifier.String{
											sdkv2UnsetStringRequiresReplace(),
										},
									},
									"kind": schema.StringAttribute{
										MarkdownDescription: "Kind of the referent. Valid kinds are 'Pod' and 'Secret'.",
										Optional:            true,
										PlanModifiers: []planmodifier.String{
											sdkv2UnsetStringRequiresReplace(),
										},
									},
									"name": schema.StringAttribute{
										MarkdownDescription: "Name of the referent.",
										Optional:            true,
										PlanModifiers: []planmodifier.String{
											sdkv2UnsetStringRequiresReplace(),
										},
									},
									"uid": schema.StringAttribute{
										MarkdownDescription: "UID of the referent.",
										Optional:            true,
										PlanModifiers: []planmodifier.String{
											sdkv2UnsetStringRequiresReplace(),
										},
									},
								},
							},
						},
						"expiration_seconds": schema.Int64Attribute{
							MarkdownDescription: "expiration_seconds is the requested duration of validity of the request. The token issuer may return a token with a different validity duration so a client needs to check the 'expiration' field in a response. The expiration can't be less than 10 minutes.",
							Optional:            true,
							Computed:            true,
							Validators: []validator.Int64{
								int64validator.AtLeast(600),
							},
							PlanModifiers: []planmodifier.Int64{
								int64planmodifier.UseStateForUnknown(),
								int64planmodifier.RequiresReplace(),
							},
						},
					},
				},
			},
			"token": schema.StringAttribute{
				MarkdownDescription: "Token is the opaque bearer token.",
				Computed:            true,
				Sensitive:           true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": tokenRequestV1MetadataSchema(),
		},
	}
}

// tokenRequestV1MetadataSchema is common.NamespacedMetadataSchema("token request", true)
// with UseStateForUnknown on resource_version and generation. Shared metadata leaves them
// unknown because a write changes them; the API server stores no TokenRequest, so they never
// change here. Without it, any plan that differs from state only in values the plan
// modifiers then restore (for example a prior bound_object_ref while config omits spec, which
// Terraform proposes with its non-computed fields null) is an update that changes nothing,
// on every run.
func tokenRequestV1MetadataSchema() schema.ListNestedBlock {
	metadata := common.NamespacedMetadataSchema("token request", true)
	attributes := metadata.NestedObject.Attributes

	resourceVersion, ok := attributes["resource_version"].(schema.StringAttribute)
	if !ok {
		panic(fmt.Sprintf("metadata resource_version attribute is %T, want schema.StringAttribute", attributes["resource_version"]))
	}
	resourceVersion.PlanModifiers = append(resourceVersion.PlanModifiers, stringplanmodifier.UseStateForUnknown())
	attributes["resource_version"] = resourceVersion

	generation, ok := attributes["generation"].(schema.Int64Attribute)
	if !ok {
		panic(fmt.Sprintf("metadata generation attribute is %T, want schema.Int64Attribute", attributes["generation"]))
	}
	generation.PlanModifiers = append(generation.PlanModifiers, int64planmodifier.UseStateForUnknown())
	attributes["generation"] = generation

	return metadata
}

const requiresReplaceIfLengthChangesDescription = "Replaces the token request when the number of elements changes."

// requiresReplaceIfLengthChanges covers adding or removing the single element of spec or
// bound_object_ref. Changes inside an element are left to the leaf attributes.
func requiresReplaceIfLengthChanges() planmodifier.List {
	return listplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = req.PlanValue.IsUnknown() || len(req.PlanValue.Elements()) != len(req.StateValue.Elements())
		},
		requiresReplaceIfLengthChangesDescription,
		requiresReplaceIfLengthChangesDescription,
	)
}

const sdkv2UnsetStringRequiresReplaceDescription = "Replaces the token request when the value changes. An empty string and null both mean unset."

// sdkv2UnsetStringRequiresReplace is RequiresReplace with "" and null treated as the same
// unset value. SDKv2 stored an unset bound_object_ref field as "", where the framework plans
// null; plain RequiresReplace would issue a new token on `terraform plan -refresh=false`.
func sdkv2UnsetStringRequiresReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.ValueString() != req.PlanValue.ValueString()
		},
		sdkv2UnsetStringRequiresReplaceDescription,
		sdkv2UnsetStringRequiresReplaceDescription,
	)
}
