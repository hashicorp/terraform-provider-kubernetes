// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package kubernetes

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

// ExpandPersistentVolumeSpec exposes the persistent volume spec expander to
// the Framework resource.
func ExpandPersistentVolumeSpec(spec []interface{}) (*corev1.PersistentVolumeSpec, error) {
	obj, err := expandPersistentVolumeSpec(spec)
	if err != nil || obj == nil {
		return obj, err
	}
	if in := frameworkSpecMap(spec); in != nil {
		if v, _ := in["volume_attributes_class_name"].(string); v != "" {
			obj.VolumeAttributesClassName = ptr.To(v)
		}
	}
	return obj, nil
}

// FlattenPersistentVolumeSpec exposes the persistent volume spec flattener to
// the Framework resource.
func FlattenPersistentVolumeSpec(spec corev1.PersistentVolumeSpec) []interface{} {
	// The flattener dereferences the required node selector.
	if spec.NodeAffinity != nil && spec.NodeAffinity.Required == nil {
		spec.NodeAffinity = nil
	}
	flat := flattenPersistentVolumeSpec(spec)
	if att := frameworkSpecMap(flat); att != nil && spec.VolumeAttributesClassName != nil {
		att["volume_attributes_class_name"] = *spec.VolumeAttributesClassName
	}
	return flat
}

// ExpandPersistentVolumeClaimSpec exposes the persistent volume claim spec
// expander to the Framework resource, with the fields only its schema has.
func ExpandPersistentVolumeClaimSpec(spec []interface{}) (*corev1.PersistentVolumeClaimSpec, error) {
	obj, err := expandPersistentVolumeClaimSpec(spec)
	if err != nil || obj == nil {
		return obj, err
	}
	in := frameworkSpecMap(spec)
	if in == nil {
		return obj, nil
	}
	if ref := expandFrameworkObjectReference(in["data_source"]); ref != nil {
		obj.DataSource = &corev1.TypedLocalObjectReference{APIGroup: ref.APIGroup, Kind: ref.Kind, Name: ref.Name}
	}
	obj.DataSourceRef = expandFrameworkObjectReference(in["data_source_ref"])
	if v, _ := in["volume_attributes_class_name"].(string); v != "" {
		obj.VolumeAttributesClassName = ptr.To(v)
	}
	return obj, nil
}

// FlattenPersistentVolumeClaimSpec exposes the persistent volume claim spec
// flattener to the Framework resource, with the fields only its schema has.
func FlattenPersistentVolumeClaimSpec(spec corev1.PersistentVolumeClaimSpec) []interface{} {
	flat := flattenPersistentVolumeClaimSpec(spec)
	att := frameworkSpecMap(flat)
	if att == nil {
		return flat
	}
	if ref := spec.DataSource; ref != nil {
		att["data_source"] = flattenFrameworkObjectReference(ref.APIGroup, ref.Kind, ref.Name)
	}
	if ref := spec.DataSourceRef; ref != nil {
		att["data_source_ref"] = flattenFrameworkObjectReference(ref.APIGroup, ref.Kind, ref.Name)
	}
	if spec.VolumeAttributesClassName != nil {
		att["volume_attributes_class_name"] = *spec.VolumeAttributesClassName
	}
	return flat
}

func frameworkSpecMap(spec []interface{}) map[string]interface{} {
	if len(spec) == 0 {
		return nil
	}
	in, _ := spec[0].(map[string]interface{})
	return in
}

// expandFrameworkObjectReference reads a single nested attribute, which the
// Framework adapter passes as a list of at most one map.
func expandFrameworkObjectReference(v interface{}) *corev1.TypedObjectReference {
	list, _ := v.([]interface{})
	if len(list) == 0 {
		return nil
	}
	in, _ := list[0].(map[string]interface{})
	if in == nil {
		return nil
	}
	ref := &corev1.TypedObjectReference{}
	ref.Kind, _ = in["kind"].(string)
	ref.Name, _ = in["name"].(string)
	if group, _ := in["api_group"].(string); group != "" {
		ref.APIGroup = ptr.To(group)
	}
	return ref
}

func flattenFrameworkObjectReference(group *string, kind, name string) []interface{} {
	return []interface{}{map[string]interface{}{"api_group": ptr.Deref(group, ""), "kind": kind, "name": name}}
}
