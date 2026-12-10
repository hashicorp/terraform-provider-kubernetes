// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package kubernetes

import (
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
)

// The webhook expanders and flatteners are exposed to the Framework resources,
// which share them with the deprecated resources and the data source.

func ExpandMutatingWebhooks(in []interface{}) []admissionregistrationv1.MutatingWebhook {
	return expandMutatingWebhooks(in)
}

func FlattenMutatingWebhooks(in []admissionregistrationv1.MutatingWebhook) []interface{} {
	return flattenMutatingWebhooks(in)
}

func ExpandValidatingWebhooks(in []interface{}) []admissionregistrationv1.ValidatingWebhook {
	return expandValidatingWebhooks(in)
}

func FlattenValidatingWebhooks(in []admissionregistrationv1.ValidatingWebhook) []interface{} {
	return flattenValidatingWebhooks(in)
}
