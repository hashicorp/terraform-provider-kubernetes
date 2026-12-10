// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// APIServiceV1Model maps the kubernetes_api_service_v1 schema.
//
// metadata, spec and spec.service are slices because they are list blocks, exactly
// mirroring the SDKv2 TypeList representation (metadata.0.*, spec.0.service.0.*).
type APIServiceV1Model struct {
	ID       types.String            `tfsdk:"id"`
	Metadata []common.MetadataModel  `tfsdk:"metadata"`
	Spec     []APIServiceV1SpecModel `tfsdk:"spec"`
}

type APIServiceV1SpecModel struct {
	CABundle              types.String               `tfsdk:"ca_bundle"`
	Group                 types.String               `tfsdk:"group"`
	GroupPriorityMinimum  types.Int64                `tfsdk:"group_priority_minimum"`
	InsecureSkipTLSVerify types.Bool                 `tfsdk:"insecure_skip_tls_verify"`
	Service               []APIServiceV1ServiceModel `tfsdk:"service"`
	Version               types.String               `tfsdk:"version"`
	VersionPriority       types.Int64                `tfsdk:"version_priority"`
}

type APIServiceV1ServiceModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
	Port      types.Int64  `tfsdk:"port"`
}

// sdkv2APIServiceStateV0 is kubernetes_api_service state as SDKv2 stores it at schema
// version 0 (resourceKubernetesAPIServiceV1). It is frozen: it describes stored JSON, not
// this resource's schema, so MoveState keeps working if the framework schema changes. A
// future SDKv2 schema version needs its own struct, not edits to this one.
type sdkv2APIServiceStateV0 struct {
	ID       string                   `json:"id"`
	Metadata []common.SDKv2MetadataV0 `json:"metadata"`
	Spec     []sdkv2APIServiceSpecV0  `json:"spec"`
}

type sdkv2APIServiceSpecV0 struct {
	CABundle              string                     `json:"ca_bundle"`
	Group                 string                     `json:"group"`
	GroupPriorityMinimum  int64                      `json:"group_priority_minimum"`
	InsecureSkipTLSVerify bool                       `json:"insecure_skip_tls_verify"`
	Service               []sdkv2APIServiceServiceV0 `json:"service"`
	Version               string                     `json:"version"`
	VersionPriority       int64                      `json:"version_priority"`
}

type sdkv2APIServiceServiceV0 struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	// A pointer keeps a stored null port (only possible when the API server did not
	// default it) distinct from a real value.
	Port *int64 `json:"port"`
}
