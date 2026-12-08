// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type EnvModel struct {
	ID            types.String       `tfsdk:"id"`
	APIVersion    types.String       `tfsdk:"api_version"`
	Kind          types.String       `tfsdk:"kind"`
	Metadata      []EnvMetadataModel `tfsdk:"metadata"`
	Container     types.String       `tfsdk:"container"`
	InitContainer types.String       `tfsdk:"init_container"`
	Env           []EnvVarModel      `tfsdk:"env"`
	Force         types.Bool         `tfsdk:"force"`
	FieldManager  types.String       `tfsdk:"field_manager"`
}

// EnvMetadataModel identifies the target object, which this resource does not own.
type EnvMetadataModel struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}

type EnvVarModel struct {
	Name      types.String        `tfsdk:"name"`
	Value     types.String        `tfsdk:"value"`
	ValueFrom []EnvVarSourceModel `tfsdk:"value_from"`
}

type EnvVarSourceModel struct {
	ConfigMapKeyRef  []EnvKeySelectorModel           `tfsdk:"config_map_key_ref"`
	FieldRef         []EnvFieldSelectorModel         `tfsdk:"field_ref"`
	ResourceFieldRef []EnvResourceFieldSelectorModel `tfsdk:"resource_field_ref"`
	SecretKeyRef     []EnvKeySelectorModel           `tfsdk:"secret_key_ref"`
}

// EnvKeySelectorModel is shared by config_map_key_ref and secret_key_ref, which have the
// same attributes.
type EnvKeySelectorModel struct {
	Key      types.String `tfsdk:"key"`
	Name     types.String `tfsdk:"name"`
	Optional types.Bool   `tfsdk:"optional"`
}

type EnvFieldSelectorModel struct {
	APIVersion types.String `tfsdk:"api_version"`
	FieldPath  types.String `tfsdk:"field_path"`
}

type EnvResourceFieldSelectorModel struct {
	ContainerName types.String `tfsdk:"container_name"`
	Divisor       types.String `tfsdk:"divisor"`
	Resource      types.String `tfsdk:"resource"`
}
