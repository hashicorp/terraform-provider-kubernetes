// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

func (r *APIServiceV1) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = apiServiceV1Schema()
}

// apiServiceV1Schema reproduces resourceKubernetesAPIServiceV1 from SDKv2. Every block
// stays a list block so HCL syntax and state paths (spec.0.service.0.port) are unchanged.
func apiServiceV1Schema() schema.Schema {
	return schema.Schema{
		Description: "An API Service is an abstraction which defines for locating and communicating with servers.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The name of the API service.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
		Blocks: map[string]schema.Block{
			// Mirrors SDKv2 metadataSchema("api_service", true).
			"metadata": common.MetadataSchema("api_service", true),
			"spec": schema.ListNestedBlock{
				Description: "Spec contains information for locating and communicating with a server. Exactly one spec block is required. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status",
				Validators: []validator.List{
					listvalidator.IsRequired(),
					listvalidator.SizeBetween(1, 1),
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						// SDKv2 flattened an absent caBundle to "" and stored it, so the
						// default keeps omitted configuration planning and storing "".
						"ca_bundle": schema.StringAttribute{
							Description: "CABundle is a PEM encoded CA bundle which will be used to validate an API server's serving certificate. If unspecified, system trust roots on the apiserver are used.",
							Optional:    true,
							Computed:    true,
							Default:     stringdefault.StaticString(""),
						},
						"group": schema.StringAttribute{
							Description: "Group is the API group name this server hosts.",
							Required:    true,
						},
						"group_priority_minimum": schema.Int64Attribute{
							Description: "GroupPriorityMinimum is the priority this group should have at least. Higher priority means that the group is preferred by clients over lower priority ones. Note that other versions of this group might specify even higher GroupPriorityMininum values such that the whole group gets a higher priority. The primary sort is based on GroupPriorityMinimum, ordered highest number to lowest (20 before 10). The secondary sort is based on the alphabetical comparison of the name of the object. (v1.bar before v1.foo) We'd recommend something like: *.k8s.io (except extensions) at 18000 and PaaSes (OpenShift, Deis) are recommended to be in the 2000s.",
							Required:    true,
							Validators: []validator.Int64{
								int64validator.Between(0, 20000),
							},
						},
						"insecure_skip_tls_verify": schema.BoolAttribute{
							Description: "InsecureSkipTLSVerify disables TLS certificate verification when communicating with this server. This is strongly discouraged. You should use the CABundle instead.",
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
						},
						"version": schema.StringAttribute{
							Description: "Version is the API version this server hosts. For example, `v1`.",
							Required:    true,
						},
						"version_priority": schema.Int64Attribute{
							Description: "VersionPriority controls the ordering of this API version inside of its group. Must be greater than zero. The primary sort is based on VersionPriority, ordered highest to lowest (20 before 10). Since it's inside of a group, the number can be small, probably in the 10s. In case of equal version priorities, the version string will be used to compute the order inside a group. If the version string is `kube-like`, it will sort above non `kube-like` version strings, which are ordered lexicographically. `Kube-like` versions start with a `v`, then are followed by a number (the major version), then optionally the string `alpha` or `beta` and another number (the minor version). These are sorted first by GA > `beta` > `alpha` (where GA is a version with no suffix such as `beta` or `alpha`), and then by comparing major version, then minor version. An example sorted list of versions: `v10`, `v2`, `v1`, `v11beta2`, `v10beta3`, `v3beta1`, `v12alpha1`, `v11alpha2`, `foo1`, `foo10`.",
							Required:    true,
							Validators: []validator.Int64{
								int64validator.Between(0, 1000),
							},
						},
					},
					Blocks: map[string]schema.Block{
						"service": schema.ListNestedBlock{
							Description: "Service is a reference to the service for this API server. It must communicate on port 443. If the Service is nil, that means the handling for the API groupversion is handled locally on this server. The call will simply delegate to the normal handler chain to be fulfilled. At most one service block is allowed.",
							Validators: []validator.List{
								listvalidator.SizeAtMost(1),
							},
							// SDKv2 ForceNew on a list block marks only the element count as
							// RequiresNew (diffList), so adding or removing the service replaces the
							// APIService while changing name, namespace or port updates it in place.
							PlanModifiers: []planmodifier.List{
								serviceRequiresReplaceOnPresenceChange(),
							},
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									"name": schema.StringAttribute{
										Description: "Name is the name of the service.",
										Required:    true,
									},
									"namespace": schema.StringAttribute{
										Description: "Namespace is the namespace of the service.",
										Required:    true,
									},
									"port": schema.Int64Attribute{
										Description: "If specified, the port on the service that is hosting the service. Defaults to 443 for backward compatibility. Should be a valid port number (1-65535, inclusive).",
										Optional:    true,
										Computed:    true,
										Default:     int64default.StaticInt64(443),
										// SDKv2 validatePortNum uses IsValidPortNum: 1-65535 inclusive.
										Validators: []validator.Int64{
											int64validator.Between(1, 65535),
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

func (r *APIServiceV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
}

const serviceRequiresReplaceDescription = "Replaces the API service when the service block is added or removed."

// serviceRequiresReplaceOnPresenceChange reproduces SDKv2 ForceNew on spec.service: a
// change in the number of service blocks, or an unknown block list, requires replacement.
// A null and an empty list both mean no service block.
func serviceRequiresReplaceOnPresenceChange() planmodifier.List {
	return listplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
			if req.PlanValue.IsUnknown() || req.StateValue.IsUnknown() {
				resp.RequiresReplace = true
				return
			}
			resp.RequiresReplace = len(req.StateValue.Elements()) != len(req.PlanValue.Elements())
		},
		serviceRequiresReplaceDescription,
		serviceRequiresReplaceDescription,
	)
}
