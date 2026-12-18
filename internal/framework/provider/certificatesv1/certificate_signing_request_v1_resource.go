// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	_ resource.Resource                = (*CertificateSigningRequestV1)(nil)
	_ resource.ResourceWithConfigure   = (*CertificateSigningRequestV1)(nil)
	_ resource.ResourceWithImportState = (*CertificateSigningRequestV1)(nil)
)

// CertificateSigningRequestV1 is the Plugin Framework resource for
// kubernetes_certificate_signing_request_v1.
//
// It is a logical resource: Create posts a CertificateSigningRequest, approves it unless
// auto_approve is false, waits for the certificate, stores it, and deletes the CSR again.
// Read and Delete touch nothing for completed state, as in SDKv2.
//
// SDKv2 declares no resource identity for this type, so the framework declares none either
// (no IdentitySchema, no UpgradeIdentity, no identity import path).
//
// The deprecated kubernetes_certificate_signing_request alias remains on SDKv2. It uses the
// removed certificates/v1beta1 API and has a different schema (including no expiration_seconds
// and an optional signer_name), so its state has no compatible move path to this v1 resource.
type CertificateSigningRequestV1 struct {
	// SDKv2Meta returns the provider metadata (KubeClientsets). The framework provider
	// delegates client creation to the SDKv2 provider configuration through the mux.
	SDKv2Meta func() any
}

// NewCertificateSigningRequestV1 returns a new instance of CertificateSigningRequestV1 as a
// resource.Resource, for the framework provider's Resources() method.
func NewCertificateSigningRequestV1() resource.Resource {
	return &CertificateSigningRequestV1{}
}

// Metadata sets the Terraform resource type name to "kubernetes_certificate_signing_request_v1".
func (r *CertificateSigningRequestV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_certificate_signing_request_v1"
}

// Configure stores the SDKv2Meta function passed through from the mux provider. It must
// stay func() any: that is the concrete type provider_configure.go stores in ProviderData.
func (r *CertificateSigningRequestV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.SDKv2Meta = req.ProviderData.(func() any)
}
