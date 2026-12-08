// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

// Package await waits for a Kubernetes object to reach a state.
package await

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/kubectl/pkg/polymorphichelpers"
)

// Expectation is one thing an object must show before a wait is over. Met
// also says where the object stands, for the message of a wait that ends first.
type Expectation struct {
	Description string
	Met         func(*unstructured.Unstructured) (bool, string, error)
}

// Reported returns the expectation with each status it sees passed to report.
func (e Expectation) Reported(report func(string)) Expectation {
	met := e.Met
	e.Met = func(obj *unstructured.Unstructured) (bool, string, error) {
		done, seen, err := met(obj)
		if seen != "" {
			report(seen)
		}
		return done, seen, err
	}
	return e
}

// SameObject expects the object to still be the one with this UID. An object
// that was deleted and created again under the same name is another object,
// and its state says nothing about the one that is waited for.
func SameObject(uid types.UID) Expectation {
	return Expectation{Description: "the object to stay in place", Met: func(obj *unstructured.Unstructured) (bool, string, error) {
		if obj.GetUID() != uid {
			return false, "", errors.New("the object was deleted and another one was created under its name")
		}
		return true, "", nil
	}}
}

// Rollout expects the rollout of a Deployment, StatefulSet or DaemonSet to be
// complete, by the rules of kubectl rollout status.
func Rollout(kind schema.GroupKind) (Expectation, error) {
	const description = "the rollout to complete"
	viewer, err := polymorphichelpers.StatusViewerFor(kind)
	if err != nil {
		err = fmt.Errorf("rollout supports Deployment, StatefulSet and DaemonSet, not %s", kind.Kind)
		return Expectation{description, func(*unstructured.Unstructured) (bool, string, error) { return false, "", err }}, err
	}
	return Expectation{description, func(obj *unstructured.Unstructured) (bool, string, error) {
		message, done, err := viewer.Status(obj, 0)
		if err != nil && done {
			// kubectl has no rollout status for the OnDelete strategy,
			// which updates pods only as they are deleted.
			return podsReady(obj), "", nil
		}
		return done, strings.TrimSpace(message), err
	}}, nil
}

// podsReady reports whether a StatefulSet or DaemonSet has seen its current
// spec and all its pods are ready.
func podsReady(obj *unstructured.Unstructured) bool {
	observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
	if observed < obj.GetGeneration() {
		return false
	}
	if obj.GetKind() == "DaemonSet" {
		desired, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredNumberScheduled")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "numberReady")
		return ready >= desired
	}
	replicas, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	if !found {
		replicas = 1
	}
	ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
	return ready >= replicas
}

// FindCondition returns the status condition of the type, or nil.
func FindCondition(obj *unstructured.Unstructured, kind string) map[string]any {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		if c, ok := item.(map[string]any); ok && c["type"] == kind {
			return c
		}
	}
	return nil
}

// ConditionText tells a condition's status, with its reason and message.
func ConditionText(kind string, c map[string]any) string {
	if c == nil {
		return fmt.Sprintf("no %s condition", kind)
	}
	text := fmt.Sprintf("%s is %v", kind, c["status"])
	reason, _ := c["reason"].(string)
	message, _ := c["message"].(string)
	switch {
	case reason != "" && message != "":
		text += fmt.Sprintf(" (%s: %s)", reason, message)
	case reason != "" || message != "":
		text += fmt.Sprintf(" (%s)", reason+message)
	}
	return text
}

// Transient reports an error that waiting may resolve: the connection, the API
// server being busy or restarting, or a watch that started too late.
func Transient(err error) bool {
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return true
	}
	code := status.Status().Code
	return code == http.StatusGone || code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

// unmet is an expectation that failed, such as a rollout past its progress
// deadline: waiting longer does not help.
type unmet struct{ error }

var errDeleted = errors.New("deleted")

const watchSeconds = 30

// Until waits until the object meets every expectation or ctx ends, and
// returns the object as it was then. It
// watches the object, so it sees every change, including the last state of an
// object that is deleted, such as a Job that removes itself when it finishes.
// Where the credentials do not allow a watch, it polls. Errors that waiting
// may resolve, such as an API server restart, do not end the wait.
func Until(ctx context.Context, client dynamic.ResourceInterface, name string, expected []Expectation) (*unstructured.Unstructured, error) {
	return until(ctx, client, name, nil, expected)
}

// UntilFrom is Until for an object as a request just returned it, such as
// the answer to its creation. That state is looked at first and the object is
// followed from there, so that nothing between the request and the wait is
// missed: an object that reached the state and was removed at once still met it.
func UntilFrom(ctx context.Context, client dynamic.ResourceInterface, obj *unstructured.Unstructured, expected []Expectation) (*unstructured.Unstructured, error) {
	return until(ctx, client, obj.GetName(), obj, expected)
}

func until(ctx context.Context, client dynamic.ResourceInterface, name string, start *unstructured.Unstructured, expected []Expectation) (*unstructured.Unstructured, error) {
	if len(expected) == 0 {
		return nil, nil
	}
	var ready *unstructured.Unstructured
	pending, seen := expected[0].Description, ""
	met := func(obj *unstructured.Unstructured) (bool, error) {
		for _, e := range expected {
			ok, progress, err := e.Met(obj)
			if err != nil || !ok {
				pending, seen = e.Description, progress
				if err != nil {
					return false, unmet{err}
				}
				return false, nil
			}
		}
		ready = obj
		return true, nil
	}
	watching := true
	var last error
	// resourceVersion is where the next watch starts. A watch that ends
	// continues from there, so no change falls between two of them; after an
	// error the object is read again.
	resourceVersion := ""
	var latest *unstructured.Unstructured
	if start != nil {
		done, err := met(start)
		var failed unmet
		switch {
		case done:
			return ready, nil
		case errors.As(err, &failed):
			return nil, failed.error
		}
		latest, resourceVersion = start, start.GetResourceVersion()
	}
	for {
		var done bool
		var err error
		if resourceVersion == "" || !watching {
			if latest, err = client.Get(ctx, name, metav1.GetOptions{}); err == nil {
				resourceVersion = latest.GetResourceVersion()
				done, err = met(latest)
			}
		}
		began := time.Now()
		if err == nil && !done && watching {
			done, resourceVersion, latest, err = watchUntil(ctx, client, name, resourceVersion, latest, met)
			if apierrors.IsForbidden(err) || apierrors.IsMethodNotSupported(err) {
				watching, err = false, nil
			}
		}
		var failed unmet
		switch {
		case done:
			return ready, nil
		case ctx.Err() != nil:
			return nil, stopped(ctx, pending, seen, last)
		case errors.As(err, &failed):
			return nil, failed.error
		case errors.Is(err, errDeleted) || apierrors.IsNotFound(err):
			return nil, fmt.Errorf("the object was deleted while waiting for %s", pending)
		case err != nil && !Transient(err):
			return nil, err
		case err != nil:
			last, resourceVersion = err, ""
		case watching && time.Since(began) > time.Second:
			continue
		}
		select {
		case <-ctx.Done():
			return nil, stopped(ctx, pending, seen, last)
		case <-time.After(2 * time.Second):
		}
	}
}

// watchUntil follows the object's changes after resourceVersion until it meets
// the expectations, is deleted, or the watch ends, and returns the resource
// version it got to and the object as last seen. The object is also looked at
// again every few seconds, for expectations that depend on time. A watch lasts
// half a minute, so that a proxy that holds back the events until a response
// ends delays the wait by no more than that.
func watchUntil(ctx context.Context, client dynamic.ResourceInterface, name, resourceVersion string, latest *unstructured.Unstructured, met func(*unstructured.Unstructured) (bool, error)) (bool, string, *unstructured.Unstructured, error) {
	ctx, cancel := context.WithTimeout(ctx, watchSeconds*time.Second+15*time.Second)
	defer cancel()
	seconds := int64(watchSeconds)
	w, err := client.Watch(ctx, metav1.ListOptions{
		FieldSelector:       fields.OneTermEqualSelector("metadata.name", name).String(),
		ResourceVersion:     resourceVersion,
		TimeoutSeconds:      &seconds,
		AllowWatchBookmarks: true,
	})
	if err != nil {
		return false, resourceVersion, latest, err
	}
	defer w.Stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		var event watch.Event
		select {
		case <-tick.C:
			if latest != nil {
				if done, err := met(latest); done || err != nil {
					return done, resourceVersion, latest, err
				}
			}
			continue
		case received, open := <-w.ResultChan():
			if !open {
				return false, resourceVersion, latest, nil
			}
			event = received
		}
		if event.Type == watch.Error {
			return false, resourceVersion, latest, apierrors.FromObject(event.Object)
		}
		obj, ok := event.Object.(*unstructured.Unstructured)
		if !ok {
			continue
		}
		resourceVersion = obj.GetResourceVersion()
		if event.Type == watch.Bookmark {
			continue
		}
		latest = obj
		if done, err := met(obj); done || err != nil {
			return done, resourceVersion, latest, err
		}
		if event.Type == watch.Deleted {
			return false, resourceVersion, latest, errDeleted
		}
	}
}

// stopped explains why a wait ended before its condition held, and where the
// object stood.
func stopped(ctx context.Context, pending, seen string, last error) error {
	reason := "timed out"
	if errors.Is(ctx.Err(), context.Canceled) {
		reason = "interrupted"
	}
	message := fmt.Sprintf("%s waiting for %s", reason, pending)
	if seen != "" {
		message += "; last status: " + seen
	}
	if last != nil {
		return fmt.Errorf("%s; the last error was: %w", message, last)
	}
	return errors.New(message)
}
