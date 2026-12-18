// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

// Package resourcev1 holds the Dynamic Resource Allocation resources of the
// resource.k8s.io/v1 API, which Kubernetes serves from 1.34.
package resourcev1

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	kvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	k8sclient "k8s.io/client-go/kubernetes"
)

const (
	apiVersion     = "resource.k8s.io/v1"
	defaultTimeout = 10 * time.Minute
)

// base is embedded by the resources of this package. It resolves the client
// per request, because the mux configures the SDKv2 provider on its own.
type base struct {
	meta func() any
}

func (p *base) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	meta, ok := req.ProviderData.(func() any)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected func() any, got %T.", req.ProviderData))
		return
	}
	p.meta = meta
}

// ModifyPlan plans no change when the plan differs from state only in computed
// values. The Framework marks those unknown as soon as the configuration
// spells driver parameters or a quantity differently from state.
func (p *base) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	plan, unchanged, err := common.NoOpPlan(req.Config.Raw, req.Plan.Raw, req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Unable to compare the plan with state", err.Error())
		return
	}
	if unchanged {
		resp.Plan.Raw = plan
	}
}

func (p *base) clientset() (*k8sclient.Clientset, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(p.meta)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
		return nil, nil, diags
	}
	return conn, filters, diags
}

// explain names the cause when a NotFound comes from a cluster that does not
// serve the resource, which only Kubernetes 1.34 and later do.
func explain(discover discovery.DiscoveryInterface, resource string, err error) error {
	return common.NotServed(discover, apiVersion, resource, "Dynamic Resource Allocation requires Kubernetes 1.34 or later", err)
}

// objectClient is the part of a typed client that the resources share.
type objectClient[T any] interface {
	Get(ctx context.Context, name string, opts metav1.GetOptions) (*T, error)
	Patch(ctx context.Context, name string, pt ktypes.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*T, error)
	Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error
}

type object[T any] interface {
	*T
	metav1.Object
}

// patch applies the planned labels and annotations, and any further
// operations, as one JSON patch. Keys that other clients manage are kept.
func patch[T any, P object[T]](ctx context.Context, client objectClient[T], name string, state, plan common.MetadataModel, ops ...kubernetes.PatchOperation) (*T, error) {
	current, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	live := metav1.ObjectMeta{Labels: P(current).GetLabels(), Annotations: P(current).GetAnnotations()}
	ops = append(common.MetadataPatchOpsAgainstLive("/metadata/", state, plan, live), ops...)
	if len(ops) == 0 {
		return current, nil
	}
	data, err := kubernetes.PatchOperations(ops).MarshalJSON()
	if err != nil {
		return nil, err
	}
	return client.Patch(ctx, name, ktypes.JSONPatchType, data, metav1.PatchOptions{})
}

// deleteAndWait deletes an object and waits until it is gone, so that a
// replacement can reuse its name. A ResourceClaim in use keeps a finalizer
// until its Pods are gone; finalizers are reported, never removed.
func deleteAndWait[T any, P object[T]](ctx context.Context, discover discovery.DiscoveryInterface, resource string, client objectClient[T], name string) error {
	err := explain(discover, resource, client.Delete(ctx, name, metav1.DeleteOptions{}))
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var finalizers []string
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		current, err := client.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		finalizers = P(current).GetFinalizers()
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for the deletion to complete: %w. Remaining finalizers: %v", err, finalizers)
	}
	return nil
}

func clusterIdentity(kind, name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(apiVersion), Kind: types.StringValue(kind), Name: types.StringValue(name),
	}
}

func namespacedIdentity(kind, namespace, name string) common.NamespacedResourceIdentity {
	return common.NamespacedResourceIdentity{ResourceIdentity: clusterIdentity(kind, name), Namespace: types.StringValue(namespace)}
}

// importID returns the ID to import, name or namespace/name: the one given, or
// the one a resource identity describes, whose omitted namespace means default.
func importID(ctx context.Context, req resource.ImportStateRequest, kind string, namespaced bool) (string, diag.Diagnostics) {
	var diags diag.Diagnostics
	id := req.ID
	if id == "" && req.Identity != nil {
		var identity common.NamespacedResourceIdentity
		if namespaced {
			diags.Append(req.Identity.Get(ctx, &identity)...)
		} else {
			diags.Append(req.Identity.Get(ctx, &identity.ResourceIdentity)...)
		}
		if diags.HasError() {
			return "", diags
		}
		if identity.APIVersion.ValueString() != apiVersion || identity.Kind.ValueString() != kind {
			diags.AddError("Invalid import identity", fmt.Sprintf("Expected api_version %q and kind %q.", apiVersion, kind))
			return "", diags
		}
		id = identity.Name.ValueString()
		if namespaced {
			id = cmp.Or(identity.Namespace.ValueString(), "default") + "/" + id
		}
	}
	name, format := id, "name"
	if namespaced {
		var namespace string
		namespace, name, _ = strings.Cut(id, "/")
		if len(kvalidation.IsDNS1123Label(namespace)) > 0 {
			name = ""
		}
		format = "namespace/name"
	}
	if len(kvalidation.IsDNS1123Subdomain(name)) > 0 {
		diags.AddError("Invalid import ID", fmt.Sprintf("Expected a %s ID in %s format, got %q.", kind, format, id))
	}
	return id, diags
}
