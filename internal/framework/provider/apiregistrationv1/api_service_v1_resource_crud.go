// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package apiregistrationv1

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	pkgApi "k8s.io/apimachinery/pkg/types"
	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	aggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
	"k8s.io/utils/ptr"
)

// client resolves the aggregator clientset from the SDKv2 provider meta at RPC time.
func (r *APIServiceV1) client() (*aggregator.Clientset, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(r.SDKv2Meta)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.AggregatorClientset()
	if err != nil {
		diags.AddError("kubernetes client error", err.Error())
		return nil, nil, diags
	}
	return conn, filters, diags
}

// applyPlanResult resolves server-computed fields and keeps every configured value from
// the plan, so the applied state always matches the plan.
func applyPlanResult(plan *APIServiceV1Model, out *apiregv1.APIService) {
	plan.ID = types.StringValue(out.Name)
	common.PopulateMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
}

func (r *APIServiceV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan APIServiceV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	metadata, diags := common.ExpandMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc := &apiregv1.APIService{
		ObjectMeta: metadata,
		Spec:       expandAPIServiceV1Spec(plan.Spec),
	}

	tflog.Info(ctx, "Creating new API service", map[string]any{"api_service": fmt.Sprintf("%#v", svc)})
	out, err := conn.ApiregistrationV1().APIServices().Create(ctx, svc, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError(
			"error creating API service",
			fmt.Sprintf("Failed to create API service %q: %s", svc.Name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "Submitted new API service", map[string]any{"api_service": fmt.Sprintf("%#v", out)})

	applyPlanResult(&plan, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, apiServiceIdentity(out.Name))...)
}

func (r *APIServiceV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state APIServiceV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	conn, filters, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	name := state.ID.ValueString()
	tflog.Info(ctx, "Reading API service", map[string]any{"name": name})
	out, err := conn.ApiregistrationV1().APIServices().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The framework requires an identity even when Read removes the resource.
			// Terraform before 1.12 sends none (null), and state upgraded from SDKv2
			// carries the all-null identity common.UpgradeIdentity returns; the framework
			// rejects both, so set it from the name in state.
			if resp.Identity != nil && (resp.Identity.Raw.IsNull() || resp.Identity.Raw.IsFullyNull()) {
				resp.Diagnostics.Append(resp.Identity.Set(ctx, apiServiceIdentity(name))...)
				if resp.Diagnostics.HasError() {
					return
				}
			}
			resp.State.RemoveResource(ctx)
			return
		}
		tflog.Debug(ctx, "Received error", map[string]any{"error": fmt.Sprintf("%#v", err)})
		resp.Diagnostics.AddError(
			"error reading API service",
			fmt.Sprintf("Failed to read API service %q: %s", name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "Received API service", map[string]any{"api_service": fmt.Sprintf("%#v", out)})

	metadata, diags := common.FlattenMetadata(ctx, out.ObjectMeta, state.Metadata, filters.GetIgnoreAnnotations(), filters.GetIgnoreLabels())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state.ID = types.StringValue(out.Name)
	state.Metadata = metadata
	state.Spec = flattenAPIServiceV1Spec(out.Spec)
	tflog.Debug(ctx, "Flattened API service spec", map[string]any{"spec": fmt.Sprintf("%#v", state.Spec)})

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, apiServiceIdentity(out.Name))...)
}

func (r *APIServiceV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state APIServiceV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// id is Computed-only with UseStateForUnknown, so state is the authoritative source.
	name := state.ID.ValueString()

	// Guard metadata access: the schema requires one block, but avoid a panic on
	// incomplete state.
	var stateMetadata, planMetadata common.MetadataModel
	if len(state.Metadata) > 0 {
		stateMetadata = state.Metadata[0]
	}
	if len(plan.Metadata) > 0 {
		planMetadata = plan.Metadata[0]
	}

	// Diff prior state against the plan so only Terraform-managed keys are touched;
	// externally added and provider-ignored keys are absent from state.
	ops := common.MetadataPatchOps("/metadata/", stateMetadata, planMetadata)

	// SDKv2 replaced the whole spec when d.HasChange("spec"). Comparing the API objects
	// keeps that: a plan that expands to the same spec sends no spec operation.
	if !apiequality.Semantic.DeepEqual(expandAPIServiceV1Spec(state.Spec), expandAPIServiceV1Spec(plan.Spec)) {
		ops = append(ops, &kubernetes.ReplaceOperation{
			Path:  "/spec",
			Value: expandAPIServiceV1Spec(plan.Spec),
		})
	}

	var out *apiregv1.APIService
	var err error
	if len(ops) == 0 {
		// Nothing to send: the plan differs from state only in Terraform-side values (for
		// example generate_name "" -> null after an upgrade). Read the object instead of
		// sending an empty PATCH.
		out, err = conn.ApiregistrationV1().APIServices().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			resp.Diagnostics.AddError(
				"error reading API service",
				fmt.Sprintf("Failed to read API service %q: %s", name, err.Error()),
			)
			return
		}
	} else {
		data, marshalErr := ops.MarshalJSON()
		if marshalErr != nil {
			resp.Diagnostics.AddError("failed to marshal update operations", marshalErr.Error())
			return
		}
		tflog.Info(ctx, "Updating API service", map[string]any{"name": name, "patch": string(data)})
		out, err = conn.ApiregistrationV1().APIServices().Patch(ctx, name, pkgApi.JSONPatchType, data, metav1.PatchOptions{})
		if err != nil {
			resp.Diagnostics.AddError(
				"error updating API service",
				fmt.Sprintf("Failed to update API service %q: %s", name, err.Error()),
			)
			return
		}
		tflog.Info(ctx, "Submitted updated API service", map[string]any{"api_service": fmt.Sprintf("%#v", out)})
	}

	applyPlanResult(&plan, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(resp.Identity.Set(ctx, apiServiceIdentity(out.Name))...)
}

func (r *APIServiceV1) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state APIServiceV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	conn, _, diags := r.client()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	name := state.ID.ValueString()
	tflog.Info(ctx, "Deleting API service", map[string]any{"name": name})
	err := conn.ApiregistrationV1().APIServices().Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		resp.Diagnostics.AddError(
			"error deleting API service",
			fmt.Sprintf("Failed to delete API service %q: %s", name, err.Error()),
		)
		return
	}
	tflog.Info(ctx, "API service deleted", map[string]any{"name": name})
}

func (r *APIServiceV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := req.ID
	if name == "" {
		var identityData common.ResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identityData)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identityData.Kind.ValueString() != apiServiceKind || identityData.APIVersion.ValueString() != apiServiceAPIVersion {
			resp.Diagnostics.AddError("invalid identity import",
				fmt.Sprintf("Expected kind %q and api_version %q, got kind %q and api_version %q.",
					apiServiceKind, apiServiceAPIVersion, identityData.Kind.ValueString(), identityData.APIVersion.ValueString()))
			return
		}
		name = identityData.Name.ValueString()
		if name == "" {
			resp.Diagnostics.AddError("invalid identity import", "Identity attribute \"name\" must not be empty.")
			return
		}
	}

	// Read fetches the object and populates state and identity.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), name)...)
}

// expandAPIServiceV1Spec mirrors SDKv2 expandAPIServiceV1Spec. Values are bounded by the
// schema validators, so the int32 conversions cannot overflow.
func expandAPIServiceV1Spec(in []APIServiceV1SpecModel) apiregv1.APIServiceSpec {
	if len(in) == 0 {
		return apiregv1.APIServiceSpec{}
	}
	spec := in[0]

	out := apiregv1.APIServiceSpec{
		CABundle:              []byte(spec.CABundle.ValueString()),
		Group:                 spec.Group.ValueString(),
		GroupPriorityMinimum:  int32(spec.GroupPriorityMinimum.ValueInt64()),
		InsecureSkipTLSVerify: spec.InsecureSkipTLSVerify.ValueBool(),
		Version:               spec.Version.ValueString(),
		VersionPriority:       int32(spec.VersionPriority.ValueInt64()),
	}

	if len(spec.Service) > 0 {
		svc := spec.Service[0]
		out.Service = &apiregv1.ServiceReference{
			Name:      svc.Name.ValueString(),
			Namespace: svc.Namespace.ValueString(),
		}
		if port := svc.Port.ValueInt64(); port > 0 {
			out.Service.Port = ptr.To(int32(port))
		}
	}

	return out
}

// flattenAPIServiceV1Spec mirrors SDKv2 flattenAPIServiceV1Spec.
func flattenAPIServiceV1Spec(in apiregv1.APIServiceSpec) []APIServiceV1SpecModel {
	// Empty, not nil: a nil slice is stored as null, while SDKv2 state holds [] for an
	// absent service. This keeps the stored shape identical to SDKv2.
	services := []APIServiceV1ServiceModel{}
	if in.Service != nil {
		// The API server defaults port to 443 (SetDefaults_ServiceReference), so null only
		// appears for a server that did not default it; SDKv2 also left it unset then.
		port := types.Int64Null()
		if in.Service.Port != nil {
			port = types.Int64Value(int64(*in.Service.Port))
		}
		services = append(services, APIServiceV1ServiceModel{
			Name:      types.StringValue(in.Service.Name),
			Namespace: types.StringValue(in.Service.Namespace),
			Port:      port,
		})
	}

	return []APIServiceV1SpecModel{{
		CABundle:              types.StringValue(string(in.CABundle)),
		Group:                 types.StringValue(in.Group),
		GroupPriorityMinimum:  types.Int64Value(int64(in.GroupPriorityMinimum)),
		InsecureSkipTLSVerify: types.BoolValue(in.InsecureSkipTLSVerify),
		Service:               services,
		Version:               types.StringValue(in.Version),
		VersionPriority:       types.Int64Value(int64(in.VersionPriority)),
	}}
}
