// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const generateNameRequiresReplaceDescription = "Replaces the object when generate_name changes. An empty string and null both mean unset."

// GenerateNameRequiresReplace treats null and "" as the same unset prefix; normalizing between
// them must not replace the object.
func GenerateNameRequiresReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.ValueString() != req.PlanValue.ValueString()
		},
		generateNameRequiresReplaceDescription,
		generateNameRequiresReplaceDescription,
	)
}

// MetadataSchema builds cluster-scoped metadata. When generatableName is true, use
// MetadataModel; otherwise use MetadataBase. The generated-name variant rejects configuring
// both name and generate_name.
func MetadataSchema(objectName string, generatableName bool) schema.ListNestedBlock {
	return metadataBlock(objectName, metadataAttributes(objectName, generatableName, false))
}

// NamespacedMetadataSchema defaults namespace to "default". Use NamespacedMetadataModel when
// generatableName is true and a model without GenerateName otherwise. Supplying both names on a
// namespaced object is a warning, not an error.
func NamespacedMetadataSchema(objectName string, generatableName bool) schema.ListNestedBlock {
	attributes := metadataAttributes(objectName, generatableName, true)

	attributes["namespace"] = schema.StringAttribute{
		Description: fmt.Sprintf("Namespace defines the space within which name of the %s must be unique.", objectName),
		Optional:    true,
		Computed:    true,
		Default:     stringdefault.StaticString("default"),
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.RequiresReplace(),
		},
	}
	return metadataBlock(objectName, attributes)
}

// metadataAttributes defines the fields shared by the resource metadata schemas.
func metadataAttributes(objectName string, generatableName, namespaced bool) map[string]schema.Attribute {
	// ConflictsWith comes before the syntax validator so an error names the conflict
	// rather than complaining about a value the user is about to remove.
	nameValidators := []validator.String{}
	generateNameValidators := []validator.String{}
	switch {
	case generatableName && namespaced:
		generateNameValidators = append(generateNameValidators, generateNameIgnoredValidator{})
	case generatableName:
		nameValidators = append(nameValidators, stringvalidator.ConflictsWith(
			path.MatchRelative().AtParent().AtName("generate_name"),
		))
		generateNameValidators = append(generateNameValidators, stringvalidator.ConflictsWith(
			path.MatchRelative().AtParent().AtName("name"),
		))
	}
	nameValidators = append(nameValidators, DNSSubdomainNameValidator())
	generateNameValidators = append(generateNameValidators, DNSLabelPrefixValidator())

	attributes := map[string]schema.Attribute{
		"annotations": schema.MapAttribute{
			Description: fmt.Sprintf("An unstructured key value map stored with the %s that may be used to store arbitrary metadata. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/annotations/", objectName),
			ElementType: types.StringType,
			Optional:    true,
			Validators: []validator.Map{
				AnnotationsValidator(),
			},
		},
		"generation": schema.Int64Attribute{
			Description: "A sequence number representing a specific generation of the desired state.",
			Computed:    true,
		},
		"labels": schema.MapAttribute{
			Description: fmt.Sprintf("Map of string keys and values that can be used to organize and categorize (scope and select) the %s. May match selectors of replication controllers and services. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/", objectName),
			ElementType: types.StringType,
			Optional:    true,
			Validators: []validator.Map{
				LabelsValidator(),
			},
		},
		"name": schema.StringAttribute{
			Description: fmt.Sprintf("Name of the %s, must be unique. Cannot be updated. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", objectName),
			Optional:    true,
			Computed:    true,
			// Resolve computed unknowns before checking replacement on unrelated edits.
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
				stringplanmodifier.RequiresReplace(),
			},
			Validators: nameValidators,
		},
		"resource_version": schema.StringAttribute{
			Description: fmt.Sprintf("An opaque value that represents the internal version of this %s that can be used by clients to determine when %s has changed. More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#concurrency-control-and-consistency", objectName, objectName),
			Computed:    true,
		},
		"uid": schema.StringAttribute{
			Description: fmt.Sprintf("The unique in time and space value for this %s. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#uids", objectName),
			Computed:    true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
	}
	if generatableName {
		attributes["generate_name"] = schema.StringAttribute{
			Description: "Prefix, used by the server, to generate a unique name ONLY IF the `name` field has not been provided. This value will also be combined with a unique suffix. More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#idempotency",
			Optional:    true,
			PlanModifiers: []planmodifier.String{
				GenerateNameRequiresReplace(),
			},
			Validators: generateNameValidators,
		}
	}

	return attributes
}

// generateNameIgnoredValidator warns when name is also set, since Kubernetes then
// ignores generate_name.
type generateNameIgnoredValidator struct{}

func (v generateNameIgnoredValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (generateNameIgnoredValidator) MarkdownDescription(context.Context) string {
	return "warns that generate_name is ignored when name is set"
}

func (generateNameIgnoredValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() == "" {
		return
	}
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, req.Path.ParentPath().AtName("name"), &name)...)
	if name.IsNull() || name.IsUnknown() || name.ValueString() == "" {
		return
	}
	resp.Diagnostics.AddAttributeWarning(req.Path, "generate_name is ignored when name is set",
		fmt.Sprintf("Kubernetes ignores generate_name when name is set. Remove generate_name from the configuration, "+
			"and add %s to lifecycle ignore_changes so that the existing object is not replaced.", req.Path))
}

// metadataBlock keeps metadata addressable as metadata[0].
func metadataBlock(objectName string, attributes map[string]schema.Attribute) schema.ListNestedBlock {
	return schema.ListNestedBlock{
		// tfplugindocs cannot infer required blocks from validators.
		Description: fmt.Sprintf("Standard %s's metadata. Exactly one metadata block is required. More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#metadata", objectName),
		Validators: []validator.List{
			listvalidator.SizeAtLeast(1),
			listvalidator.IsRequired(),
			listvalidator.SizeAtMost(1),
		},
		NestedObject: schema.NestedBlockObject{Attributes: attributes},
	}
}

// MetadataSchemaRBAC validates name and generate_name as Kubernetes path segments. A name such
// as "system:controller:foo" is valid for RBAC but is not a DNS subdomain. Build the validator
// lists together so changing the name syntax does not discard the conflict checks.
func MetadataSchemaRBAC(objectName string, generatableName, namespaced bool) schema.ListNestedBlock {
	block := MetadataSchema(objectName, generatableName)
	if namespaced {
		block = NamespacedMetadataSchema(objectName, generatableName)
	}

	attributes := block.NestedObject.Attributes

	name, ok := attributes["name"].(schema.StringAttribute)
	if !ok {
		panic(fmt.Sprintf("metadata name attribute is %T, want schema.StringAttribute", attributes["name"]))
	}
	name.Validators = rbacNameValidators(generatableName, "generate_name")
	attributes["name"] = name

	if generatableName {
		generateName, ok := attributes["generate_name"].(schema.StringAttribute)
		if !ok {
			panic(fmt.Sprintf("metadata generate_name attribute is %T, want schema.StringAttribute", attributes["generate_name"]))
		}
		generateName.Validators = rbacNameValidators(true, "name")
		attributes["generate_name"] = generateName
	}

	return block
}

// rbacNameValidators builds the validator list for an RBAC name attribute: the conflict with
// its counterpart when generate_name is in play, then the RBAC syntax check. ConflictsWith
// comes first so an error names the conflict rather than complaining about a value the
// practitioner is about to remove.
func rbacNameValidators(conflicts bool, counterpart string) []validator.String {
	validators := []validator.String{}
	if conflicts {
		validators = append(validators, stringvalidator.ConflictsWith(
			path.MatchRelative().AtParent().AtName(counterpart),
		))
	}
	return append(validators, RBACNameValidator())
}
