// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"fmt"
	"maps"
	"slices"

	resourcev1 "k8s.io/api/resource/v1"
)

// An API server drops a field whose feature gate is off without an error, and
// the next plan would show the same change again. These checks compare what
// was sent with what Kubernetes kept. Each gate maps to the Kubernetes version
// that enables it by default.
var gateEnabledFrom = map[string]string{
	"DRAAdminAccess":        "1.34",
	"DRADeviceTaints":       "1.36",
	"DRAConsumableCapacity": "1.36",
	"DRAExtendedResource":   "1.36",
}

func featureDropped(field, gate string) error {
	return fmt.Errorf("Kubernetes did not keep %s. The API server drops it unless the %s feature is enabled, which is the default from Kubernetes %s. Check also that admission policies do not remove it", field, gate, gateEnabledFrom[gate])
}

// gatedFields returns the feature-gated fields that a claim spec sets, each
// with its gate. A dropped first_available or distinct_attribute leaves an
// invalid claim, which the API rejects, so those need no check.
func gatedFields(spec resourcev1.ResourceClaimSpec) map[string]string {
	fields := map[string]string{}
	add := func(request string, tolerations []resourcev1.DeviceToleration, capacity *resourcev1.CapacityRequirements) {
		if len(tolerations) > 0 {
			fields[fmt.Sprintf("the tolerations of request %q", request)] = "DRADeviceTaints"
		}
		if capacity != nil {
			fields[fmt.Sprintf("the capacity of request %q", request)] = "DRAConsumableCapacity"
		}
	}
	for _, request := range spec.Devices.Requests {
		if exactly := request.Exactly; exactly != nil {
			add(request.Name, exactly.Tolerations, exactly.Capacity)
			if exactly.AdminAccess != nil {
				fields[fmt.Sprintf("admin_access of request %q", request.Name)] = "DRAAdminAccess"
			}
		}
		for _, sub := range request.FirstAvailable {
			add(request.Name+"/"+sub.Name, sub.Tolerations, sub.Capacity)
		}
	}
	return fields
}

// claimSpecDropped reports a gated field of the claim spec sent that the spec
// Kubernetes returned lacks.
func claimSpecDropped(sent, kept resourcev1.ResourceClaimSpec) error {
	wanted, got := gatedFields(sent), gatedFields(kept)
	for _, field := range slices.Sorted(maps.Keys(wanted)) {
		if _, ok := got[field]; !ok {
			return featureDropped(field, wanted[field])
		}
	}
	return nil
}

func extendedResourceDropped(sent, kept resourcev1.DeviceClassSpec) error {
	if sent.ExtendedResourceName == nil || kept.ExtendedResourceName != nil {
		return nil
	}
	return featureDropped("extended_resource_name", "DRAExtendedResource")
}
