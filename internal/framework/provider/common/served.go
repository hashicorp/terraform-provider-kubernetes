// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/discovery"
)

// NotServed returns err unchanged unless it is a NotFound from a cluster that
// does not serve the resource. Such a cluster answers NotFound as it would for
// a missing object, and only a missing object may be removed from state, so the
// result is then an error that is not a NotFound and names the requirement.
func NotServed(discover discovery.DiscoveryInterface, groupVersion, resource, requirement string, err error) error {
	if !apierrors.IsNotFound(err) {
		return err
	}
	list, discoveryErr := discover.ServerResourcesForGroupVersion(groupVersion)
	if discoveryErr == nil {
		for _, served := range list.APIResources {
			if served.Name == resource {
				return err
			}
		}
	}
	if discoveryErr == nil || apierrors.IsNotFound(discoveryErr) {
		return fmt.Errorf("the cluster does not serve %s %s: %s", groupVersion, resource, requirement)
	}
	return fmt.Errorf("%v; could not verify that the cluster serves %s %s: %v", err, groupVersion, resource, discoveryErr)
}
