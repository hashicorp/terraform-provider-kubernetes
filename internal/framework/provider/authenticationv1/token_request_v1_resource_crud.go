// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package authenticationv1

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	authv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

func (r *TokenRequestV1) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan TokenRequestV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	meta := r.SDKv2Meta().(kubernetes.KubeClientsets)
	conn, err := meta.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("kubernetes client error", err.Error())
		return
	}

	k8sMeta, diags := common.ExpandNamespacedMetadata(ctx, plan.Metadata)
	resp.Diagnostics.Append(diags...)
	spec, diags := expandTokenRequestV1Spec(ctx, plan.Spec)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	request := authv1.TokenRequest{
		ObjectMeta: k8sMeta,
		Spec:       spec,
	}

	// metadata.name names the service account. With generate_name it is empty and the
	// request fails, as it did in SDKv2.
	tflog.Info(ctx, "Creating new TokenRequest", map[string]any{
		"namespace":       k8sMeta.Namespace,
		"service_account": k8sMeta.Name,
	})
	out, err := conn.CoreV1().ServiceAccounts(k8sMeta.Namespace).CreateToken(ctx, k8sMeta.Name, &request, metav1.CreateOptions{})
	if err != nil {
		resp.Diagnostics.AddError("Error creating TokenRequest", err.Error())
		return
	}

	plan.ID = types.StringValue(kubernetes.BuildId(out.ObjectMeta))
	common.PopulateNamespacedMetadataFromResponse(&plan.Metadata[0], out.ObjectMeta)
	plan.Spec, diags = tokenRequestV1SpecState(ctx, plan.Spec, out.Spec)
	resp.Diagnostics.Append(diags...)
	plan.Token = types.StringValue(out.Status.Token)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read does not call the API: the API server keeps no TokenRequest to read, and SDKv2 Read
// was a no-op. It only normalises the "" SDKv2 stored for an unset generate_name to the null
// the framework plans, so an upgraded resource configured with name plans no changes.
// generate_name cannot be configured as "", so this never rewrites a configured value.
func (r *TokenRequestV1) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state TokenRequestV1Model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if len(state.Metadata) == 1 && state.Metadata[0].GenerateName.ValueString() == "" {
		state.Metadata[0].GenerateName = types.StringNull()
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes only Terraform-side values: every field the API receives requires
// replacement, so what is left (labels, annotations, and the "" to null normalisation after
// an upgrade) never reached the API server in SDKv2 either. No request is sent, and every
// computed value is carried from state by UseStateForUnknown.
func (r *TokenRequestV1) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan TokenRequestV1Model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only removes the resource from state: a token cannot be revoked, and SDKv2 Delete
// was a no-op.
func (r *TokenRequestV1) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func expandTokenRequestV1Spec(ctx context.Context, in types.List) (authv1.TokenRequestSpec, diag.Diagnostics) {
	var out authv1.TokenRequestSpec
	var diags diag.Diagnostics
	if in.IsNull() || in.IsUnknown() || len(in.Elements()) == 0 {
		return out, diags
	}

	var specs []tokenRequestV1SpecModel
	diags.Append(in.ElementsAs(ctx, &specs, false)...)
	if diags.HasError() {
		return out, diags
	}
	spec := specs[0]

	// An empty list sends no audiences, as SDKv2 did, and the API server applies its default.
	if !spec.Audiences.IsNull() && !spec.Audiences.IsUnknown() && len(spec.Audiences.Elements()) > 0 {
		diags.Append(spec.Audiences.ElementsAs(ctx, &out.Audiences, false)...)
	}

	if !spec.BoundObjectRef.IsNull() && !spec.BoundObjectRef.IsUnknown() && len(spec.BoundObjectRef.Elements()) > 0 {
		var refs []tokenRequestV1BoundObjectRefModel
		diags.Append(spec.BoundObjectRef.ElementsAs(ctx, &refs, false)...)
		if diags.HasError() {
			return out, diags
		}
		out.BoundObjectRef = &authv1.BoundObjectReference{
			APIVersion: refs[0].APIVersion.ValueString(),
			Kind:       refs[0].Kind.ValueString(),
			Name:       refs[0].Name.ValueString(),
			UID:        k8stypes.UID(refs[0].UID.ValueString()),
		}
	}

	if !spec.ExpirationSeconds.IsNull() && !spec.ExpirationSeconds.IsUnknown() && spec.ExpirationSeconds.ValueInt64() != 0 {
		out.ExpirationSeconds = ptr.To(spec.ExpirationSeconds.ValueInt64())
	}

	return out, diags
}

// tokenRequestV1SpecState keeps every planned spec value and fills only the unknown ones,
// left by an omitted spec or omitted Optional+Computed fields, from the API response. Writing
// the response over a configured value would fail Terraform's apply consistency check.
func tokenRequestV1SpecState(ctx context.Context, planned types.List, in authv1.TokenRequestSpec) (types.List, diag.Diagnostics) {
	var diags diag.Diagnostics
	specType := types.ObjectType{AttrTypes: tokenRequestV1SpecAttrTypes}

	fromAPI, d := flattenTokenRequestV1Spec(ctx, in)
	diags.Append(d...)
	if diags.HasError() {
		return planned, diags
	}

	if planned.IsUnknown() || planned.IsNull() {
		out, d := types.ListValueFrom(ctx, specType, []tokenRequestV1SpecModel{fromAPI})
		diags.Append(d...)
		return out, diags
	}
	if len(planned.Elements()) == 0 {
		return planned, diags
	}

	var specs []tokenRequestV1SpecModel
	diags.Append(planned.ElementsAs(ctx, &specs, false)...)
	if diags.HasError() {
		return planned, diags
	}
	spec := specs[0]
	if spec.Audiences.IsUnknown() {
		spec.Audiences = fromAPI.Audiences
	}
	if spec.BoundObjectRef.IsUnknown() {
		spec.BoundObjectRef = fromAPI.BoundObjectRef
	}
	if spec.ExpirationSeconds.IsUnknown() {
		spec.ExpirationSeconds = fromAPI.ExpirationSeconds
	}

	out, d := types.ListValueFrom(ctx, specType, []tokenRequestV1SpecModel{spec})
	diags.Append(d...)
	return out, diags
}

// flattenTokenRequestV1Spec produces the shape SDKv2 stored: an empty list, not null, for
// absent audiences and bound_object_ref.
func flattenTokenRequestV1Spec(ctx context.Context, in authv1.TokenRequestSpec) (tokenRequestV1SpecModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	refType := types.ObjectType{AttrTypes: tokenRequestV1BoundObjectRefAttrTypes}

	audiences := in.Audiences
	if audiences == nil {
		audiences = []string{}
	}
	audiencesValue, d := types.ListValueFrom(ctx, types.StringType, audiences)
	diags.Append(d...)

	refs := []tokenRequestV1BoundObjectRefModel{}
	if in.BoundObjectRef != nil {
		refs = append(refs, tokenRequestV1BoundObjectRefModel{
			APIVersion: types.StringValue(in.BoundObjectRef.APIVersion),
			Kind:       types.StringValue(in.BoundObjectRef.Kind),
			Name:       types.StringValue(in.BoundObjectRef.Name),
			UID:        types.StringValue(string(in.BoundObjectRef.UID)),
		})
	}
	refsValue, d := types.ListValueFrom(ctx, refType, refs)
	diags.Append(d...)

	expiration := types.Int64Null()
	if in.ExpirationSeconds != nil {
		expiration = types.Int64Value(*in.ExpirationSeconds)
	}

	return tokenRequestV1SpecModel{
		Audiences:         audiencesValue,
		BoundObjectRef:    refsValue,
		ExpirationSeconds: expiration,
	}, diags
}
