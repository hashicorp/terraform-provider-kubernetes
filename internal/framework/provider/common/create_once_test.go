// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// A create whose outcome is not known is not sent again; one the server was
// too busy to take is.
func TestCreateOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		first     int // status of the first answer
		posts     int32
		created   string
		uncertain bool
	}{
		"created":                    {http.StatusCreated, 1, "orders-1", false},
		"server error, retry after":  {http.StatusServiceUnavailable, 1, "", true},
		"too many requests":          {http.StatusTooManyRequests, 2, "orders-2", false},
		"refused, such as forbidden": {http.StatusForbidden, 1, "", false},
	} {
		var posts atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/apis/example.com/v1/namespaces/db/backups" || r.URL.Query().Get("fieldValidation") != "Strict" {
				http.Error(w, "unexpected request "+r.Method+" "+r.URL.String(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			n := posts.Add(1)
			if n == 1 && tc.first != http.StatusCreated {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(tc.first)
				fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"not now","code":%d}`, tc.first)
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"apiVersion":"example.com/v1","kind":"Backup","metadata":{"name":"orders-%d","namespace":"db"}}`, n)
		}))
		conn, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "example.com/v1", "kind": "Backup",
			"metadata": map[string]any{"generateName": "orders-", "namespace": "db"}}}
		created, err := CreateOnce(context.Background(), conn.CoreV1().RESTClient(), schema.GroupVersionResource{Group: "example.com", Version: "v1", Resource: "backups"}, obj, "test")
		server.Close()
		switch {
		case posts.Load() != tc.posts:
			t.Errorf("%s: the create request was sent %d times, want %d", name, posts.Load(), tc.posts)
		case tc.created == "" && (err == nil || Uncertain(err) != tc.uncertain || !strings.Contains(err.Error(), "not now")):
			t.Errorf("%s: error %v, outcome unknown %t", name, err, Uncertain(err))
		case tc.created != "" && (err != nil || created.GetName() != tc.created):
			t.Errorf("%s: created %v, error %v", name, created, err)
		}
	}
}
