// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

type SecretV1Model struct {
	ID types.String `tfsdk:"id"`
	// Metadata is a slice because the schema declares metadata as a ListNestedBlock; callers
	// index [0] after a length check.
	Metadata []common.NamespacedMetadataModel `tfsdk:"metadata"`
	Data     types.Map                        `tfsdk:"data"`
	// DataWO and BinaryDataWO are write-only: always null in the plan and in state. Their
	// values are only in the configuration.
	DataWO                     types.Map      `tfsdk:"data_wo"`
	DataWORevision             types.Int64    `tfsdk:"data_wo_revision"`
	BinaryData                 types.Map      `tfsdk:"binary_data"`
	BinaryDataWO               types.Map      `tfsdk:"binary_data_wo"`
	BinaryDataWORevision       types.Int64    `tfsdk:"binary_data_wo_revision"`
	Immutable                  types.Bool     `tfsdk:"immutable"`
	Type                       types.String   `tfsdk:"type"`
	WaitForServiceAccountToken types.Bool     `tfsdk:"wait_for_service_account_token"`
	Timeouts                   timeouts.Value `tfsdk:"timeouts"`
}

// sdkv2SecretStateV0 is kubernetes_secret state as SDKv2 stores it at schema version 0. It is
// frozen: it describes stored JSON, not this resource's schema.
//
// data_wo and binary_data_wo are write-only, so SDKv2 always stores null for them and they
// are not decoded. The revisions are pointers because SDKv2 stores null when they are not
// configured, and wait_for_service_account_token because an SDKv2 import leaves it null (Read
// never sets it).
type sdkv2SecretStateV0 struct {
	ID                         string                             `json:"id"`
	Metadata                   []common.SDKv2NamespacedMetadataV0 `json:"metadata"`
	Data                       map[string]string                  `json:"data"`
	BinaryData                 map[string]string                  `json:"binary_data"`
	DataWORevision             *int64                             `json:"data_wo_revision"`
	BinaryDataWORevision       *int64                             `json:"binary_data_wo_revision"`
	Immutable                  bool                               `json:"immutable"`
	Type                       string                             `json:"type"`
	WaitForServiceAccountToken *bool                              `json:"wait_for_service_account_token"`
	Timeouts                   *sdkv2SecretTimeoutsV0             `json:"timeouts"`
}

// sdkv2SecretTimeoutsV0 is the SDKv2 timeouts block of kubernetes_secret: SDKv2 declares only
// a create timeout.
type sdkv2SecretTimeoutsV0 struct {
	Create *string `json:"create"`
}
