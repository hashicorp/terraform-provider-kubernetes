// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"k8s.io/utils/ptr"

	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
)

// expandAPIServiceV1Spec mirrors SDKv2 expandAPIServiceV1Spec. Values are bounded by the
// schema validators, so the int32 conversions cannot overflow.
func expandAPIServiceV1Spec(in []APIServiceV1SpecModel) apiregv1.APIServiceSpec {
	if len(in) == 0 {
		return apiregv1.APIServiceSpec{}
	}
	spec := in[0]

	out := apiregv1.APIServiceSpec{
		CABundle:              []byte(spec.CABundle.ValueString()),
		Group:                 spec.Group.ValueString(),
		GroupPriorityMinimum:  int32(spec.GroupPriorityMinimum.ValueInt64()),
		InsecureSkipTLSVerify: spec.InsecureSkipTLSVerify.ValueBool(),
		Version:               spec.Version.ValueString(),
		VersionPriority:       int32(spec.VersionPriority.ValueInt64()),
	}

	if len(spec.Service) > 0 {
		svc := spec.Service[0]
		out.Service = &apiregv1.ServiceReference{
			Name:      svc.Name.ValueString(),
			Namespace: svc.Namespace.ValueString(),
		}
		if port := svc.Port.ValueInt64(); port > 0 {
			out.Service.Port = ptr.To(int32(port))
		}
	}

	return out
}

// flattenAPIServiceV1Spec mirrors SDKv2 flattenAPIServiceV1Spec.
func flattenAPIServiceV1Spec(in apiregv1.APIServiceSpec) []APIServiceV1SpecModel {
	// Empty, not nil: a nil slice is stored as null, and SDKv2 state holds [] for an
	// absent service. null against [] would trigger RequiresReplace on service.
	services := []APIServiceV1ServiceModel{}
	if in.Service != nil {
		// The API server defaults port to 443 (SetDefaults_ServiceReference), so null only
		// appears for a server that did not default it; SDKv2 also left it unset then.
		port := types.Int64Null()
		if in.Service.Port != nil {
			port = types.Int64Value(int64(*in.Service.Port))
		}
		services = append(services, APIServiceV1ServiceModel{
			Name:      types.StringValue(in.Service.Name),
			Namespace: types.StringValue(in.Service.Namespace),
			Port:      port,
		})
	}

	return []APIServiceV1SpecModel{{
		CABundle:              types.StringValue(string(in.CABundle)),
		Group:                 types.StringValue(in.Group),
		GroupPriorityMinimum:  types.Int64Value(int64(in.GroupPriorityMinimum)),
		InsecureSkipTLSVerify: types.BoolValue(in.InsecureSkipTLSVerify),
		Service:               services,
		Version:               types.StringValue(in.Version),
		VersionPriority:       types.Int64Value(int64(in.VersionPriority)),
	}}
}

// apiServiceV1SpecEqual reports whether two specs produce the same API object, the
// framework equivalent of SDKv2's d.HasChange("spec").
func apiServiceV1SpecEqual(a, b []APIServiceV1SpecModel) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if !x.CABundle.Equal(y.CABundle) ||
			!x.Group.Equal(y.Group) ||
			!x.GroupPriorityMinimum.Equal(y.GroupPriorityMinimum) ||
			!x.InsecureSkipTLSVerify.Equal(y.InsecureSkipTLSVerify) ||
			!x.Version.Equal(y.Version) ||
			!x.VersionPriority.Equal(y.VersionPriority) ||
			len(x.Service) != len(y.Service) {
			return false
		}
		for j := range x.Service {
			if !x.Service[j].Name.Equal(y.Service[j].Name) ||
				!x.Service[j].Namespace.Equal(y.Service[j].Namespace) ||
				!x.Service[j].Port.Equal(y.Service[j].Port) {
				return false
			}
		}
	}
	return true
}
