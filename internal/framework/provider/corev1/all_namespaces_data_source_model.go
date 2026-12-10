// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import "github.com/hashicorp/terraform-plugin-framework/types"

type AllNamespacesModel struct {
	// The ID is the SHA-256 fingerprint computed in Read.
	ID         types.String   `tfsdk:"id"`
	Namespaces []types.String `tfsdk:"namespaces"`
}
