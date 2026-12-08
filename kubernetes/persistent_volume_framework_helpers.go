// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package kubernetes

import (
	corev1 "k8s.io/api/core/v1"
)

// ExpandPersistentVolumeSpec exposes the persistent volume spec expander to
// the Framework resource.
func ExpandPersistentVolumeSpec(spec []interface{}) (*corev1.PersistentVolumeSpec, error) {
	return expandPersistentVolumeSpec(spec)
}

// FlattenPersistentVolumeSpec exposes the persistent volume spec flattener to
// the Framework resource.
func FlattenPersistentVolumeSpec(spec corev1.PersistentVolumeSpec) []interface{} {
	// The flattener dereferences the required node selector.
	if spec.NodeAffinity != nil && spec.NodeAffinity.Required == nil {
		spec.NodeAffinity = nil
	}
	return flattenPersistentVolumeSpec(spec)
}

// ExpandPersistentVolumeClaimSpec exposes the persistent volume claim spec
// expander to the Framework resource.
func ExpandPersistentVolumeClaimSpec(spec []interface{}) (*corev1.PersistentVolumeClaimSpec, error) {
	return expandPersistentVolumeClaimSpec(spec)
}

// FlattenPersistentVolumeClaimSpec exposes the persistent volume claim spec
// flattener to the Framework resource.
func FlattenPersistentVolumeClaimSpec(spec corev1.PersistentVolumeClaimSpec) []interface{} {
	return flattenPersistentVolumeClaimSpec(spec)
}
