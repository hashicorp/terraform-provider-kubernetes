// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"
	"math"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	certificatesapi "k8s.io/api/certificates/v1"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// Schema implements [resource.Resource].
func (r *CertificateSigningRequestV1) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = certificateSigningRequestV1Schema(ctx)
}

// certificateSigningRequestV1Schema mirrors resourceKubernetesCertificateSigningRequestV1()
// in kubernetes/resource_kubernetes_certificate_signing_request_v1.go. The state wire shape
// is unchanged (schema version 0): metadata and spec stay one-element lists, timeouts stays
// a single block with only create.
//
// SDKv2 has no Update and marks the metadata block and every non-timeout argument ForceNew.
// State-only SDKv2/Framework representation differences still reach Update as in-place
// changes: timeouts, metadata maps null <-> {}, usages null <-> [], generate_name "" -> null,
// and expiration_seconds 0 -> null. These write only Terraform state and never issue a new
// certificate.
func certificateSigningRequestV1Schema(ctx context.Context) schema.Schema {
	apiDoc := certificatesapi.CertificateSigningRequest{}.SwaggerDoc()
	apiDocSpec := certificatesapi.CertificateSigningRequestSpec{}.SwaggerDoc()
	apiDocStatus := certificatesapi.CertificateSigningRequestStatus{}.SwaggerDoc()

	return schema.Schema{
		Description: "Use this resource to generate TLS certificates using Kubernetes. This is a *logical resource*, so it contributes only to the current Terraform state and does not persist any external managed resources. This resource enables automation of [X.509](https://www.itu.int/rec/T-REC-X.509) credential provisioning (including TLS/SSL certificates). It does this by creating a CertificateSigningRequest using the Kubernetes API, which generates a certificate from the Certificate Authority (CA) configured in the Kubernetes cluster. The CSR can be approved automatically by Terraform, or it can be approved by a custom controller running in Kubernetes. See [Kubernetes reference](https://kubernetes.io/docs/reference/access-authn-authz/certificate-signing-requests/) for all available options pertaining to CertificateSigningRequests.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The name of the CertificateSigningRequest that issued the certificate.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"auto_approve": schema.BoolAttribute{
				Description: "Automatically approve the CertificateSigningRequest",
				// Optional+Computed+Default is the framework spelling of SDKv2's Default: true.
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.RequiresReplace(),
				},
			},
			"certificate": schema.StringAttribute{
				Description: apiDocStatus["certificate"],
				Computed:    true,
				// Only Create sets it. Without this, a timeouts-only or labels-only update
				// would plan the certificate as unknown.
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": certificateSigningRequestV1MetadataSchema(),
			"spec": schema.ListNestedBlock{
				// "(Required)" first, as in the released rbacv1 pages: the block is Optional in
				// the schema (IsRequired validator), so tfplugindocs lists it under Optional.
				Description: "(Required) " + apiDoc[""] + " Exactly one spec block is required.",
				// SDKv2: ForceNew on every spec argument. RequiresReplaceIf rather than
				// RequiresReplace so that null and an empty usages set compare equal, as
				// SDKv2's diff did (see certificateSigningRequestV1SpecRequiresReplace).
				PlanModifiers: []planmodifier.List{
					listplanmodifier.RequiresReplaceIf(
						certificateSigningRequestV1SpecRequiresReplace,
						"Changing any spec argument forces a new certificate to be issued.",
						"Changing any spec argument forces a new certificate to be issued.",
					),
				},
				Validators: []validator.List{
					listvalidator.IsRequired(),  // SDKv2 Required: true
					listvalidator.SizeAtMost(1), // SDKv2 MaxItems: 1
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"expiration_seconds": schema.Int64Attribute{
							Description: apiDocSpec["expirationSeconds"],
							// SDKv2 declared this Optional; its legacy type system stored an
							// omitted integer as 0. Null and 0 therefore differ in state but
							// not in replacement semantics.
							Optional: true,
							// The API's minimum is 600 and the field is an int32. SDKv2 accepted
							// smaller or larger values and silently dropped or wrapped them, so
							// the certificate got the signer's default lifetime instead.
							Validators: []validator.Int64{
								int64validator.Between(certificateSigningRequestV1MinExpirationSeconds, math.MaxInt32),
							},
							PlanModifiers: []planmodifier.Int64{
								int64planmodifier.RequiresReplaceIf(
									certificateSigningRequestV1ExpirationSecondsRequiresReplace,
									"Changing expiration_seconds forces a new certificate to be issued. Null and 0 are equal.",
									"Changing expiration_seconds forces a new certificate to be issued. Null and 0 are equal.",
								),
							},
						},
						"request": schema.StringAttribute{
							Description: apiDocSpec["request"],
							Required:    true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"signer_name": schema.StringAttribute{
							Description: apiDocSpec["signerName"],
							Required:    true,
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.RequiresReplace(),
							},
						},
						"usages": schema.SetAttribute{
							Description: apiDocSpec["usages"],
							ElementType: types.StringType,
							Optional:    true,
							// SDKv2 rejected a null element in a set at validation
							// (validateConfigNulls); without this it would fail only in
							// Create, after a planned replacement.
							Validators: []validator.Set{
								setvalidator.NoNullValues(),
							},
							// SDKv2 treated an empty set as unset and planned no change
							// between them; expand sends neither, so null <-> [] is a
							// state-only update, not a replacement.
							PlanModifiers: []planmodifier.Set{
								setplanmodifier.RequiresReplaceIf(
									certificateSigningRequestV1UsagesRequiresReplace,
									"Changing usages forces a new certificate to be issued. Null and an empty set are equal.",
									"Changing usages forces a new certificate to be issued. Null and an empty set are equal.",
								),
							},
						},
					},
				},
			},
			// SDKv2 declares only a Create timeout (default 5m, applied in Create), so only
			// create is settable. A timeouts-only change is a state-only update in the
			// framework.
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true}),
		},
	}
}

// certificateSigningRequestV1MetadataSchema is common.MetadataSchema with "(Required)" first
// in the description, as in the released rbacv1 pages: the block is Optional in the schema
// (IsRequired validator), so tfplugindocs lists it under Optional. Only the description
// changes; common/ is left as it is.
func certificateSigningRequestV1MetadataSchema() schema.ListNestedBlock {
	block := common.MetadataSchema("certificate signing request", true)
	block.Description = "(Required) " + block.Description
	block.PlanModifiers = []planmodifier.List{
		listplanmodifier.RequiresReplaceIf(
			certificateSigningRequestV1MetadataRequiresReplace,
			"Changing any metadata argument forces a new certificate to be issued.",
			"Changing any metadata argument forces a new certificate to be issued.",
		),
	}
	return block
}
