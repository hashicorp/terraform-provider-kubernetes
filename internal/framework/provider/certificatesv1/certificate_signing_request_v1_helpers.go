// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	certificatesapi "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// certificateSigningRequestV1MinExpirationSeconds is the API's minimum for
// spec.expirationSeconds. The schema rejects smaller values at plan time.
const certificateSigningRequestV1MinExpirationSeconds = 600

// expandCertificateSigningRequestV1Spec mirrors SDKv2 expandCertificateSigningRequestV1Spec
// (kubernetes/structures_certificate_signing_request_v1.go), including its guards:
//   - no spec element yields an empty spec (SDKv2: len(csr) == 0 || csr[0] == nil);
//   - expiration_seconds is sent when set (the schema keeps it within 600..MaxInt32);
//   - usages are sent only when the set is non-empty;
//   - signer_name is sent only when non-empty;
//   - request is always sent.
//
// Null and unknown values are treated as SDKv2's zero values. Apply never sees unknowns
// here; the checks keep the helper safe if it is called from plan-time code.
func expandCertificateSigningRequestV1Spec(ctx context.Context, in []CertificateSigningRequestV1SpecModel) (certificatesapi.CertificateSigningRequestSpec, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := certificatesapi.CertificateSigningRequestSpec{}
	if len(in) == 0 {
		return out, diags
	}
	spec := in[0]

	if !spec.ExpirationSeconds.IsNull() && !spec.ExpirationSeconds.IsUnknown() {
		out.ExpirationSeconds = ptr.To(int32(spec.ExpirationSeconds.ValueInt64()))
	}

	if !spec.Request.IsUnknown() {
		out.Request = []byte(spec.Request.ValueString())
	}

	if !spec.Usages.IsNull() && !spec.Usages.IsUnknown() && len(spec.Usages.Elements()) > 0 {
		var usages []string
		diags.Append(spec.Usages.ElementsAs(ctx, &usages, false)...)
		if diags.HasError() {
			return out, diags
		}
		out.Usages = expandCertificateSigningRequestV1Usages(usages)
	}

	if !spec.SignerName.IsNull() && !spec.SignerName.IsUnknown() && spec.SignerName.ValueString() != "" {
		out.SignerName = spec.SignerName.ValueString()
	}

	return out, diags
}

// expandCertificateSigningRequestV1Usages mirrors SDKv2 expandCertificateSigningRequestV1Usages.
func expandCertificateSigningRequestV1Usages(in []string) []certificatesapi.KeyUsage {
	out := make([]certificatesapi.KeyUsage, len(in))
	for i, v := range in {
		out[i] = certificatesapi.KeyUsage(v)
	}
	return out
}

// expandCertificateSigningRequestV1 builds the object Create posts: metadata from the plan
// (common.ExpandMetadata skips an unknown name, so generate_name is honoured) and the spec.
// Status is left empty, as in SDKv2.
func expandCertificateSigningRequestV1(ctx context.Context, plan CertificateSigningRequestV1Model) (certificatesapi.CertificateSigningRequest, diag.Diagnostics) {
	metadata, diags := common.ExpandMetadata(ctx, plan.Metadata)
	if diags.HasError() {
		return certificatesapi.CertificateSigningRequest{}, diags
	}

	spec, specDiags := expandCertificateSigningRequestV1Spec(ctx, plan.Spec)
	diags.Append(specDiags...)

	return certificatesapi.CertificateSigningRequest{
		ObjectMeta: metadata,
		Spec:       spec,
	}, diags
}

// certificateSigningRequestV1ApprovalCondition is the condition SDKv2 appended when
// auto_approve is true. The reason and message constants are shared with the ephemeral
// resource in this package and match SDKv2's exported constants.
func certificateSigningRequestV1ApprovalCondition() certificatesapi.CertificateSigningRequestCondition {
	return certificatesapi.CertificateSigningRequestCondition{
		Status:  corev1.ConditionTrue,
		Type:    certificatesapi.CertificateApproved,
		Reason:  TerraformAutoApproveReason,
		Message: TerraformAutoApproveMessage,
	}
}

// certificateSigningRequestV1Issued is SDKv2's wait condition: the CSR carries an
// Approved condition and a non-empty certificate. "Issued" is never a condition type, so
// the certificate is the signal. A Denied or Failed condition does not end the wait, as in
// SDKv2; the create timeout does.
func certificateSigningRequestV1Issued(status certificatesapi.CertificateSigningRequestStatus) bool {
	if len(status.Certificate) == 0 {
		return false
	}
	for _, condition := range status.Conditions {
		if condition.Type == certificatesapi.CertificateApproved {
			return true
		}
	}
	return false
}

// flattenCertificateSigningRequestV1Certificate converts the issued certificate to the
// certificate attribute, as SDKv2's d.Set("certificate", string(issued.Status.Certificate)).
func flattenCertificateSigningRequestV1Certificate(status certificatesapi.CertificateSigningRequestStatus) types.String {
	return types.StringValue(string(status.Certificate))
}

// resolveCertificateSigningRequestV1MetadataComputed fills the computed metadata fields
// that the plan left unknown, without touching anything the configuration set.
//
// This resource is logical: SDKv2 never wrote metadata back from the API (Create only set
// id and certificate, and Read is a no-op), so its state kept the planned metadata and the
// zero value for every computed field nobody set: name "" under generate_name (the
// generated name is only in id), uid "", resource_version "" and generation 0. The
// framework must store known values after apply, so:
//   - with prior state (Update), an unknown field keeps its prior value. resource_version
//     and generation have no UseStateForUnknown in common.MetadataSchema and plan unknown
//     on every update, but nothing can change them,
//     because no server object exists;
//   - without prior state (Create), an unknown field gets SDKv2's zero value.
//
// labels, annotations and generate_name are left as planned: the framework keeps what is
// configured.
func resolveCertificateSigningRequestV1MetadataComputed(plan []common.MetadataModel, prior []common.MetadataModel) []common.MetadataModel {
	if len(plan) == 0 {
		return plan
	}
	out := make([]common.MetadataModel, len(plan))
	copy(out, plan)

	var priorMeta *common.MetadataModel
	if len(prior) > 0 {
		priorMeta = &prior[0]
	}

	m := &out[0]
	m.Name = resolveCertificateSigningRequestV1String(m.Name, priorMeta, func(p *common.MetadataModel) types.String { return p.Name })
	m.UID = resolveCertificateSigningRequestV1String(m.UID, priorMeta, func(p *common.MetadataModel) types.String { return p.UID })
	m.ResourceVersion = resolveCertificateSigningRequestV1String(m.ResourceVersion, priorMeta, func(p *common.MetadataModel) types.String { return p.ResourceVersion })

	if m.Generation.IsUnknown() || m.Generation.IsNull() {
		m.Generation = types.Int64Value(0)
		if priorMeta != nil && !priorMeta.Generation.IsUnknown() && !priorMeta.Generation.IsNull() {
			m.Generation = priorMeta.Generation
		}
	}

	return out
}

// resolveCertificateSigningRequestV1String returns v when it is known and not null, else
// the prior value when there is a known one, else "".
func resolveCertificateSigningRequestV1String(v types.String, prior *common.MetadataModel, get func(*common.MetadataModel) types.String) types.String {
	if !v.IsUnknown() && !v.IsNull() {
		return v
	}
	if prior != nil {
		if p := get(prior); !p.IsUnknown() && !p.IsNull() {
			return p
		}
	}
	return types.StringValue("")
}

// certificateSigningRequestV1MetadataMapsChanged is an Update safeguard for a real map
// change that should have been intercepted by the metadata block's ForceNew modifier.
//
// null and {} compare equal, because SDKv2 stored null for a configured {} and planned no
// change between them. Every other in-place update the framework can plan is a state-only
// transition that SDKv2 never showed and that Update must accept without an API call:
// null <-> {} maps, generate_name "" -> null and timeouts.
func certificateSigningRequestV1MetadataMapsChanged(state, plan []common.MetadataModel) bool {
	var stateMeta, planMeta common.MetadataModel
	if len(state) > 0 {
		stateMeta = state[0]
	}
	if len(plan) > 0 {
		planMeta = plan[0]
	}
	// ExpandMapForPatch maps null and unknown to an empty map, so null and {} are equal.
	return !reflect.DeepEqual(common.ExpandMapForPatch(stateMeta.Labels), common.ExpandMapForPatch(planMeta.Labels)) ||
		!reflect.DeepEqual(common.ExpandMapForPatch(stateMeta.Annotations), common.ExpandMapForPatch(planMeta.Annotations))
}

// certificateSigningRequestV1ReplaceOnlyChanged reports whether an update changes anything
// that only a replacement can change: the spec (any attribute, or the element count),
// auto_approve, metadata.name, or a set metadata.generate_name. The schema's replacement
// modifiers cover all of these (spec and usages through RequiresReplaceIf with the same
// comparison as here), so Terraform never sends such a change to Update. This check is a
// second line of defence: SDKv2 had no Update and failed every in-place update, so if a
// plan modifier were ever lost, Update must fail with SDKv2's error instead of writing a
// new request, signer or expiration to state without issuing a certificate.
//
// The comparison uses SDKv2's zero values, so the state-only transitions Update accepts are
// not caught: null and "" compare equal for metadata.name, generate_name and signer_name
// (generate_name "" -> null), null and 0 for
// expiration_seconds (SDKv2 stored 0 for unset), and null and an empty set for usages.
// Unknown values are skipped; they cannot occur at apply.
func certificateSigningRequestV1ReplaceOnlyChanged(ctx context.Context, state, plan CertificateSigningRequestV1Model) bool {
	if certificateSigningRequestV1BoolChanged(state.AutoApprove, plan.AutoApprove) {
		return true
	}

	if len(state.Metadata) > 0 && len(plan.Metadata) > 0 {
		if certificateSigningRequestV1StringChanged(state.Metadata[0].Name, plan.Metadata[0].Name) ||
			certificateSigningRequestV1StringChanged(state.Metadata[0].GenerateName, plan.Metadata[0].GenerateName) {
			return true
		}
	}

	return certificateSigningRequestV1SpecChanged(ctx, state.Spec, plan.Spec)
}

// certificateSigningRequestV1SpecChanged reports whether the spec changes in a way only a
// replacement can apply: the element count, or any attribute compared with SDKv2's zero
// values (null and "" equal, null and 0 equal, null and an empty usages set equal).
// Unknown values are skipped; callers that can see them must check for them first.
func certificateSigningRequestV1SpecChanged(ctx context.Context, state, plan []CertificateSigningRequestV1SpecModel) bool {
	if len(state) != len(plan) {
		return true
	}
	for i := range state {
		stateSpec, planSpec := state[i], plan[i]
		if certificateSigningRequestV1Int64Changed(stateSpec.ExpirationSeconds, planSpec.ExpirationSeconds) ||
			certificateSigningRequestV1StringChanged(stateSpec.Request, planSpec.Request) ||
			certificateSigningRequestV1StringChanged(stateSpec.SignerName, planSpec.SignerName) ||
			certificateSigningRequestV1StringSetChanged(ctx, stateSpec.Usages, planSpec.Usages) {
			return true
		}
	}
	return false
}

// certificateSigningRequestV1MetadataRequiresReplace mirrors metadataSchemaForceNew on
// the SDKv2 metadata block. Null and empty maps, and null and "" strings, are equivalent
// only because SDKv2's legacy type system represented unset values both ways.
func certificateSigningRequestV1MetadataRequiresReplace(ctx context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsUnknown() || req.PlanValue.IsUnknown() {
		resp.RequiresReplace = true
		return
	}

	var state, plan []common.MetadataModel
	if !req.StateValue.IsNull() {
		if diags := req.StateValue.ElementsAs(ctx, &state, false); diags.HasError() {
			resp.RequiresReplace = true
			return
		}
	}
	if !req.PlanValue.IsNull() {
		if diags := req.PlanValue.ElementsAs(ctx, &plan, false); diags.HasError() {
			resp.RequiresReplace = true
			return
		}
	}

	if len(state) != len(plan) {
		resp.RequiresReplace = true
		return
	}
	for i := range state {
		// A label or annotation value unknown at plan time (for example another resource's
		// output) may change, so it must replace; Update cannot apply it.
		if certificateSigningRequestV1MapHasUnknown(state[i].Labels) || certificateSigningRequestV1MapHasUnknown(plan[i].Labels) ||
			certificateSigningRequestV1MapHasUnknown(state[i].Annotations) || certificateSigningRequestV1MapHasUnknown(plan[i].Annotations) {
			resp.RequiresReplace = true
			return
		}
		if certificateSigningRequestV1StringChanged(state[i].Name, plan[i].Name) ||
			certificateSigningRequestV1StringChanged(state[i].GenerateName, plan[i].GenerateName) ||
			!reflect.DeepEqual(common.ExpandMapForPatch(state[i].Labels), common.ExpandMapForPatch(plan[i].Labels)) ||
			!reflect.DeepEqual(common.ExpandMapForPatch(state[i].Annotations), common.ExpandMapForPatch(plan[i].Annotations)) {
			resp.RequiresReplace = true
			return
		}
	}
}

// certificateSigningRequestV1SpecRequiresReplace is the spec block's RequiresReplaceIf
// function. SDKv2 marked every spec argument ForceNew, so any real change replaces; the one
// exception is null <-> an empty usages set, which SDKv2's diff treated as no change and
// which sends the same request to the API (expand drops an empty set). That transition is
// planned as an in-place, state-only update, which Update accepts
// (certificateSigningRequestV1ReplaceOnlyChanged uses the same comparison).
//
// An unknown value anywhere in the spec replaces, as RequiresReplace would; the nested
// attributes' own modifiers do the same.
func certificateSigningRequestV1SpecRequiresReplace(ctx context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsUnknown() || req.PlanValue.IsUnknown() {
		resp.RequiresReplace = true
		return
	}

	var state, plan []CertificateSigningRequestV1SpecModel
	if !req.StateValue.IsNull() {
		if diags := req.StateValue.ElementsAs(ctx, &state, false); diags.HasError() {
			resp.RequiresReplace = true
			return
		}
	}
	if !req.PlanValue.IsNull() {
		if diags := req.PlanValue.ElementsAs(ctx, &plan, false); diags.HasError() {
			resp.RequiresReplace = true
			return
		}
	}

	for _, spec := range plan {
		if spec.ExpirationSeconds.IsUnknown() || spec.Request.IsUnknown() || spec.SignerName.IsUnknown() ||
			certificateSigningRequestV1SetHasUnknown(spec.Usages) {
			resp.RequiresReplace = true
			return
		}
	}

	resp.RequiresReplace = certificateSigningRequestV1SpecChanged(ctx, state, plan)
}

// certificateSigningRequestV1UsagesRequiresReplace is spec.usages' RequiresReplaceIf
// function: any change replaces except null <-> an empty set, which SDKv2 planned as no
// change (see certificateSigningRequestV1SpecRequiresReplace). The framework calls it only
// when the plan and state values differ.
func certificateSigningRequestV1UsagesRequiresReplace(_ context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
	if certificateSigningRequestV1SetHasUnknown(req.StateValue) || certificateSigningRequestV1SetHasUnknown(req.PlanValue) {
		resp.RequiresReplace = true
		return
	}
	resp.RequiresReplace = len(req.StateValue.Elements()) > 0 || len(req.PlanValue.Elements()) > 0
}

// certificateSigningRequestV1ExpirationSecondsRequiresReplace is spec.expiration_seconds'
// RequiresReplaceIf function: any change replaces except null <-> 0. SDKv2 stored an unset
// expiration_seconds as 0 and treated a missing value as 0, so it planned no change between
// them; expand sends neither (only values >= 600 reach the API). The case that matters is
// state written with a provider version where the value was absent or represented as the
// SDKv2 integer zero. The spec block's modifier and Update use the same comparison
// (certificateSigningRequestV1Int64Changed), so the transition is a state-only update. The
// framework calls this only when the plan and state values differ; unknown replaces, as
// RequiresReplace would.
func certificateSigningRequestV1ExpirationSecondsRequiresReplace(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsUnknown() || req.PlanValue.IsUnknown() {
		resp.RequiresReplace = true
		return
	}
	resp.RequiresReplace = certificateSigningRequestV1Int64Changed(req.StateValue, req.PlanValue)
}

// certificateSigningRequestV1MapHasUnknown reports whether the map or any of its values
// is unknown. A known map can hold unknown values.
func certificateSigningRequestV1MapHasUnknown(v types.Map) bool {
	if v.IsUnknown() {
		return true
	}
	for _, e := range v.Elements() {
		if e.IsUnknown() {
			return true
		}
	}
	return false
}

// certificateSigningRequestV1SetHasUnknown reports whether the set or any of its elements
// is unknown.
func certificateSigningRequestV1SetHasUnknown(v types.Set) bool {
	if v.IsUnknown() {
		return true
	}
	for _, e := range v.Elements() {
		if e.IsUnknown() {
			return true
		}
	}
	return false
}

// certificateSigningRequestV1StringChanged compares two strings with null read as "". Unknown never counts as a change.
func certificateSigningRequestV1StringChanged(a, b types.String) bool {
	if a.IsUnknown() || b.IsUnknown() {
		return false
	}
	return a.ValueString() != b.ValueString()
}

// certificateSigningRequestV1Int64Changed compares two integers with null read as 0. Unknown never counts as a change.
func certificateSigningRequestV1Int64Changed(a, b types.Int64) bool {
	if a.IsUnknown() || b.IsUnknown() {
		return false
	}
	return a.ValueInt64() != b.ValueInt64()
}

// certificateSigningRequestV1BoolChanged compares two booleans when both are set. auto_approve has a default, so it
// is null only in an imported stub, which a configured plan replaces anyway.
func certificateSigningRequestV1BoolChanged(a, b types.Bool) bool {
	if a.IsUnknown() || b.IsUnknown() || a.IsNull() || b.IsNull() {
		return false
	}
	return a.ValueBool() != b.ValueBool()
}

// certificateSigningRequestV1StringSetChanged compares two string sets with null read as the empty set. Unknown never
// counts as a change.
func certificateSigningRequestV1StringSetChanged(ctx context.Context, a, b types.Set) bool {
	if a.IsUnknown() || b.IsUnknown() {
		return false
	}
	var as, bs []string
	if !a.IsNull() {
		if diags := a.ElementsAs(ctx, &as, false); diags.HasError() {
			return true
		}
	}
	if !b.IsNull() {
		if diags := b.ElementsAs(ctx, &bs, false); diags.HasError() {
			return true
		}
	}
	if len(as) != len(bs) {
		return true
	}
	seen := make(map[string]int, len(as))
	for _, v := range as {
		seen[v]++
	}
	for _, v := range bs {
		if seen[v] == 0 {
			return true
		}
		seen[v]--
	}
	return false
}
