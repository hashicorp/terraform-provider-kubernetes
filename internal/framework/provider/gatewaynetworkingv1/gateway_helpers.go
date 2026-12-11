// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	kvalidation "k8s.io/apimachinery/pkg/util/validation"
)

// Patterns shared by the namespaced Gateway API schemas. gatewayGroupPattern
// and gatewayKindPattern mirror the upstream validation of the Group and Kind
// types, so most invalid values fail at plan time rather than at the API
// server. gatewayDNSPattern is an unanchored DNS-1123 subdomain.
const (
	gatewayDNSPattern   = `[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*`
	gatewayGroupPattern = `^$|^` + gatewayDNSPattern + `$`
	gatewayKindPattern  = `^[a-zA-Z]([-a-zA-Z0-9]*[a-zA-Z0-9])?$`
)

// gatewayString builds a Required or Optional string attribute with the
// length and pattern limits of the matching Gateway API field. A zero min or
// max, or an empty pattern, adds no validator for that limit. Callers set the
// description, and any default, on the returned attribute.
func gatewayString(required bool, min, max int, pattern string) schema.StringAttribute {
	a := schema.StringAttribute{Required: required, Optional: !required}
	if min > 0 {
		a.Validators = append(a.Validators, stringvalidator.LengthAtLeast(min))
	}
	if max > 0 {
		a.Validators = append(a.Validators, stringvalidator.LengthAtMost(max))
	}
	if pattern != "" {
		a.Validators = append(a.Validators, stringvalidator.RegexMatches(regexp.MustCompile(pattern), "must match "+pattern))
	}
	return a
}

// gatewayList builds a Required or Optional list of nested objects with the
// item limits of the matching Gateway API field. A zero min or max adds no
// size validator for that limit.
func gatewayList(attributes map[string]schema.Attribute, required bool, min, max int) schema.ListNestedAttribute {
	a := schema.ListNestedAttribute{
		Required: required, Optional: !required,
		NestedObject: schema.NestedAttributeObject{Attributes: attributes},
	}
	if min > 0 {
		a.Validators = append(a.Validators, listvalidator.SizeAtLeast(min))
	}
	if max > 0 {
		a.Validators = append(a.Validators, listvalidator.SizeAtMost(max))
	}
	return a
}

// namespacedGatewayAPIIDParts splits a namespace/name ID. The namespace must
// be a DNS-1123 label and the name a DNS-1123 subdomain, the rules the API
// server applies, so a malformed import ID fails with a clear message instead
// of an API error. kind only labels the error message.
func namespacedGatewayAPIIDParts(id, kind string) (string, string, error) {
	parts := strings.Split(id, "/")
	if len(parts) != 2 || len(kvalidation.IsDNS1123Label(parts[0])) != 0 || len(kvalidation.IsDNS1123Subdomain(parts[1])) != 0 {
		return "", "", fmt.Errorf("expected a %s ID in namespace/name format, got %q", kind, id)
	}
	return parts[0], parts[1], nil
}
