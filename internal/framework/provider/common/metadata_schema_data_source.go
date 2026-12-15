// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	corev1 "k8s.io/api/core/v1"
)

// DataSourceMetadataSchema returns the cluster-scoped metadata block. Decode it into
// MetadataBase.
func DataSourceMetadataSchema(objectName string) schema.ListNestedBlock {
	return dataSourceMetadataBlock(objectName, dataSourceMetadataAttributes(objectName))
}

// NamespacedDataSourceMetadataSchema adds namespace to data source metadata. Because data
// sources do not apply schema defaults, Read must use ResolveDataSourceNamespace for the lookup
// and record its result in state. Decode into NamespacedMetadataBase.
func NamespacedDataSourceMetadataSchema(objectName string) schema.ListNestedBlock {
	attributes := dataSourceMetadataAttributes(objectName)
	attributes["namespace"] = schema.StringAttribute{
		Description: fmt.Sprintf("Namespace defines the space within which name of the %s must be unique. Defaults to %q when not set.", objectName, corev1.NamespaceDefault),
		Optional:    true,
		Computed:    true,
	}

	return dataSourceMetadataBlock(objectName, attributes)
}

// dataSourceMetadataAttributes requires a name for lookup and omits generate_name. Labels and
// annotations accept configuration, but Read returns the object's full maps, so both attributes
// are also computed.
func dataSourceMetadataAttributes(objectName string) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"annotations": schema.MapAttribute{
			Description: fmt.Sprintf("An unstructured key value map stored with the %s that may be used to store arbitrary metadata. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/annotations/", objectName),
			ElementType: types.StringType,
			Optional:    true,
			Computed:    true,
			Validators: []validator.Map{
				dataSourceAnnotationsValidator(),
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
			Computed:    true,
			Validators: []validator.Map{
				dataSourceLabelsValidator(),
			},
		},
		"name": schema.StringAttribute{
			Description: fmt.Sprintf("Name of the %s, must be unique. Cannot be updated. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", objectName),
			Required:    true,
			Validators: []validator.String{
				DNSSubdomainNameValidator(),
			},
		},
		"resource_version": schema.StringAttribute{
			Description: fmt.Sprintf("An opaque value that represents the internal version of this %s that can be used by clients to determine when %s has changed. More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#concurrency-control-and-consistency", objectName, objectName),
			Computed:    true,
		},
		"uid": schema.StringAttribute{
			Description: fmt.Sprintf("The unique in time and space value for this %s. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#uids", objectName),
			Computed:    true,
		},
	}
}

// dataSourceMetadataBlock preserves the metadata[0] path in configuration and state.
func dataSourceMetadataBlock(objectName string, attributes map[string]schema.Attribute) schema.ListNestedBlock {
	return schema.ListNestedBlock{
		// "Exactly one" is in the description because tfplugindocs cannot see it
		// otherwise: framework blocks have no Required field, so required-ness lives in
		// the validators, which the docs generator does not read.
		Description: fmt.Sprintf("Standard %s's metadata. Exactly one metadata block is required. More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#metadata", objectName),
		Validators: []validator.List{
			listvalidator.IsRequired(),
			listvalidator.SizeAtMost(1),
		},
		NestedObject: schema.NestedBlockObject{Attributes: attributes},
	}
}
