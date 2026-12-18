// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// CertificateSigningRequestV1Model is the Terraform state model for
// kubernetes_certificate_signing_request_v1. Field set and tfsdk tags must match
// certificateSigningRequestV1Schema exactly.
type CertificateSigningRequestV1Model struct {
	ID          types.String `tfsdk:"id"`
	AutoApprove types.Bool   `tfsdk:"auto_approve"`
	Certificate types.String `tfsdk:"certificate"`
	// Metadata and Spec are slices because SDKv2's TypeList + MaxItems: 1 maps to a
	// ListNestedBlock. Validators keep them to one element once configured; after an
	// import (id only) they are empty, so callers must check the length before indexing.
	Metadata []common.MetadataModel                 `tfsdk:"metadata"`
	Spec     []CertificateSigningRequestV1SpecModel `tfsdk:"spec"`
	Timeouts timeouts.Value                         `tfsdk:"timeouts"`
}

// CertificateSigningRequestV1SpecModel is one element of the spec block.
type CertificateSigningRequestV1SpecModel struct {
	// Framework state uses null when unset; SDKv2 state can still contain 0.
	ExpirationSeconds types.Int64  `tfsdk:"expiration_seconds"`
	Request           types.String `tfsdk:"request"`
	SignerName        types.String `tfsdk:"signer_name"`
	// Usages is a set of strings (SDKv2 TypeSet with schema.HashString).
	Usages types.Set `tfsdk:"usages"`
}
