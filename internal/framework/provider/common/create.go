// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"errors"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

// createAttempts bounds how often a create the server turned away is sent.
const createAttempts = 10

// CreateOnce creates obj for an action that must make exactly one object, and
// returns the object as the server stored it. The Kubernetes client sends a
// request again by itself when the server answers with an error and a time to
// retry after. A create that took effect before such an error would then be
// followed by a second one, which under a generated name is a second object.
// So the request is sent once; only an answer that the server is too busy to
// take it (429) is followed by another attempt. Unknown fields are an error.
func CreateOnce(ctx context.Context, client rest.Interface, resource schema.GroupVersionResource, obj *unstructured.Unstructured, fieldManager string) (*unstructured.Unstructured, error) {
	body, err := obj.MarshalJSON()
	if err != nil {
		return nil, err
	}
	path := []string{"apis", resource.Group, resource.Version}
	if resource.Group == "" {
		path = []string{"api", resource.Version}
	}
	if namespace := obj.GetNamespace(); namespace != "" {
		path = append(path, "namespaces", namespace)
	}
	path = append(path, resource.Resource)
	for attempt := 1; ; attempt++ {
		answer := client.Post().AbsPath(path...).
			Param("fieldManager", fieldManager).
			Param("fieldValidation", metav1.FieldValidationStrict).
			SetHeader("Content-Type", runtime.ContentTypeJSON).
			SetHeader("Accept", runtime.ContentTypeJSON).
			Body(body).MaxRetries(0).Do(ctx)
		// Error, unlike Raw, reads the reason the server gave.
		err := answer.Error()
		if apierrors.IsTooManyRequests(err) && attempt < createAttempts {
			seconds, _ := apierrors.SuggestsClientDelay(err)
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(time.Duration(max(seconds, 1)) * time.Second):
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		stored, err := answer.Raw()
		if err != nil {
			return nil, err
		}
		created := &unstructured.Unstructured{}
		return created, created.UnmarshalJSON(stored)
	}
}

// Uncertain reports an error after which a request may have taken effect: its
// response was lost or cut off, or the server failed while handling it.
func Uncertain(err error) bool {
	var status apierrors.APIStatus
	return err != nil && (!errors.As(err, &status) || status.Status().Code >= http.StatusInternalServerError)
}
