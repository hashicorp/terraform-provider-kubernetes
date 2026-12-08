// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	backendTLSPolicyAncestorStatusTypes = map[string]attr.Type{
		"ancestor_ref":    types.ObjectType{AttrTypes: gatewayRouteParentRefTypes},
		"controller_name": types.StringType,
		"conditions":      types.ListType{ElemType: types.ObjectType{AttrTypes: conditionTypes}},
	}
	backendTLSPolicyStatusTypes = map[string]attr.Type{
		"ancestors": types.ListType{ElemType: types.ObjectType{AttrTypes: backendTLSPolicyAncestorStatusTypes}},
	}
)

func backendTLSPolicyTargetRefAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	delete(attributes, "namespace")

	group := attributes["group"].(schema.StringAttribute)
	group.Description = "API group of the targeted object. Use an empty string for core API objects such as Service."
	attributes["group"] = group
	kind := attributes["kind"].(schema.StringAttribute)
	kind.Description = "Kind of the targeted object."
	attributes["kind"] = kind
	name := attributes["name"].(schema.StringAttribute)
	name.Description = "Name of the targeted object in the policy namespace."
	attributes["name"] = name

	sectionName := gatewayRouteSectionName()
	sectionName.Description = "Optional name of a section within the target, such as a Service port name."
	attributes["section_name"] = sectionName

	return attributes
}

func backendTLSPolicyCAReferenceAttributes() map[string]schema.Attribute {
	attributes := gatewayReferenceAttributes(false)
	delete(attributes, "namespace")

	group := attributes["group"].(schema.StringAttribute)
	group.Description = "API group of the referenced certificate object. Use an empty string for core API objects."
	attributes["group"] = group
	kind := attributes["kind"].(schema.StringAttribute)
	kind.Description = "Kind of the referenced certificate object."
	attributes["kind"] = kind
	name := attributes["name"].(schema.StringAttribute)
	name.Description = "Name of the referenced certificate object in the policy namespace."
	attributes["name"] = name

	return attributes
}

func backendTLSPolicySubjectAltNameAttributes() map[string]schema.Attribute {
	typeAttribute := gatewayString(true, 0, 0, "")
	typeAttribute.Validators = []validator.String{stringvalidator.OneOf("Hostname", "URI")}
	typeAttribute.Description = "Format of the subject alternative name."

	hostname := gatewayString(false, 1, 253, gatewayHostnamePattern)
	hostname.Description = "DNS hostname subject alternative name. Required when type is Hostname."

	uri := gatewayString(false, 1, 253, "")
	uri.Description = "URI subject alternative name. Required when type is URI; the API server validates its format."

	return map[string]schema.Attribute{
		"type":     typeAttribute,
		"hostname": hostname,
		"uri":      uri,
	}
}

func backendTLSPolicySpecSchema() schema.SingleNestedAttribute {
	validationHostname := gatewayString(true, 1, 253, "^"+gatewayDNSPattern+"$")
	validationHostname.Description = "Hostname used for backend TLS SNI and, unless subject_alt_names are set, certificate authentication."

	wellKnownCAs := gatewayString(false, 1, 253, "")
	wellKnownCAs.Description = "Implementation-specific well-known CA set, such as System. The API server validates its format."

	caCertificateRefs := gatewayList(backendTLSPolicyCAReferenceAttributes(), false, 0, 8)
	caCertificateRefs.Description = "Same-namespace references to objects containing trusted CA certificates."

	subjectAltNames := gatewayList(backendTLSPolicySubjectAltNameAttributes(), false, 0, 5)
	subjectAltNames.Description = "Optional certificate subject alternative names used for backend authentication."

	validation := schema.SingleNestedAttribute{
		Required:    true,
		Description: "Backend TLS certificate validation settings.",
		Attributes: map[string]schema.Attribute{
			"ca_certificate_refs":        caCertificateRefs,
			"well_known_ca_certificates": wellKnownCAs,
			"hostname":                   validationHostname,
			"subject_alt_names":          subjectAltNames,
		},
	}

	targetRefs := gatewayList(backendTLSPolicyTargetRefAttributes(), true, 1, 16)
	targetRefs.Description = "Same-namespace resources to which this policy applies. A Service port can be selected with section_name."

	options := schema.MapAttribute{
		Optional:    true,
		ElementType: types.StringType,
		Description: "Implementation-specific TLS options. Keys are not validated; values may be at most 4096 characters.",
		Validators: []validator.Map{
			mapvalidator.SizeAtMost(16),
			mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(4096)),
		},
	}

	return schema.SingleNestedAttribute{
		Required:    true,
		Description: "Gateway API v1 Standard-channel BackendTLSPolicy specification. Requires the Gateway API CRDs and a compatible controller.",
		Attributes: map[string]schema.Attribute{
			"target_refs": targetRefs,
			"validation":  validation,
			"options":     options,
		},
	}
}

// backendTLSPolicySpecTypes derives nested object types from the schema so the
// resource, data source, and model use the same Terraform value shape.
func backendTLSPolicySpecTypes() map[string]attr.Type {
	return backendTLSPolicySpecSchema().GetType().(types.ObjectType).AttrTypes
}
