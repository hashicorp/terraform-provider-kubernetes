// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

var (
	_ resource.Resource               = (*SecretV1)(nil) // compile-time check: SecretV1 must implement all interface methods
	_ resource.ResourceWithConfigure  = (*SecretV1)(nil)
	_ resource.ResourceWithIdentity   = (*SecretV1)(nil)
	_ resource.ResourceWithModifyPlan = (*SecretV1)(nil)
)

const (
	secretAPIVersion = "v1"
	secretKind       = "Secret"
)

type SecretV1 struct {
	SDKv2Meta func() any
}

func NewSecretV1() resource.Resource {
	return &SecretV1{}
}

// Metadata implements [resource.Resource].
func (r *SecretV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_v1"
}

// Configure implements [resource.ResourceWithConfigure].
func (r *SecretV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.SDKv2Meta = req.ProviderData.(func() any)
}

// IdentitySchema implements [resource.ResourceWithIdentity].
//
// common.NamespacedIdentitySchema reproduces resourceIdentitySchemaNamespaced() from
// kubernetes/resourceidentity.go, including Version 1: state written by the SDKv2 resource
// records identity schema version 1, and declaring 0 asks Terraform to downgrade.
func (r *SecretV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.NamespacedIdentitySchema()
}
