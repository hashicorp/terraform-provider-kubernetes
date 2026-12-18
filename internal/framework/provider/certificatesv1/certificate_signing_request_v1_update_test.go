// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// Update must fail with SDKv2's "doesn't support update" for any ForceNew change that
// reaches it. The schema's RequiresReplace modifiers keep these changes away from Update,
// so this covers the safeguard if a modifier is lost: state must stay as it was, never a
// spec that was not sent to Kubernetes.
func TestCertificateSigningRequestV1Update_replaceOnlyChangeFails(t *testing.T) {
	cases := map[string]func(m *CertificateSigningRequestV1Model){
		"request": func(m *CertificateSigningRequestV1Model) {
			m.Spec[0].Request = types.StringValue("OTHER")
		},
		"signer_name": func(m *CertificateSigningRequestV1Model) {
			m.Spec[0].SignerName = types.StringValue("example.com/other")
		},
		"expiration_seconds": func(m *CertificateSigningRequestV1Model) {
			m.Spec[0].ExpirationSeconds = types.Int64Value(86400)
		},
		"usages": func(m *CertificateSigningRequestV1Model) {
			m.Spec[0].Usages = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("server auth")})
		},
		"usages removed": func(m *CertificateSigningRequestV1Model) {
			m.Spec[0].Usages = types.SetNull(types.StringType)
		},
		"auto_approve": func(m *CertificateSigningRequestV1Model) {
			m.AutoApprove = types.BoolValue(false)
		},
		"metadata.name": func(m *CertificateSigningRequestV1Model) {
			m.Metadata[0].Name = types.StringValue("csr-other")
		},
		"metadata.generate_name": func(m *CertificateSigningRequestV1Model) {
			m.Metadata[0].GenerateName = types.StringValue("other-")
		},
		"metadata.labels": func(m *CertificateSigningRequestV1Model) {
			m.Metadata[0].Labels = types.MapValueMust(types.StringType, map[string]attr.Value{"app": types.StringValue("changed")})
		},
		"metadata.annotations": func(m *CertificateSigningRequestV1Model) {
			m.Metadata[0].Annotations = types.MapValueMust(types.StringType, map[string]attr.Value{"note": types.StringValue("changed")})
		},
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			prior := csrV1TestModel(t, types.StringNull(), csrV1TestMap(t, nil), csrV1TestMap(t, nil))
			planned := csrV1TestModel(t, types.StringNull(), csrV1TestMap(t, nil), csrV1TestMap(t, nil))
			mutate(&planned)

			resp, err := csrV1TestServer(t).ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
				TypeName:     csrV1TestTypeName,
				PriorState:   csrV1TestEncode(t, ctx, &prior),
				PlannedState: csrV1TestEncode(t, ctx, &planned),
				Config:       csrV1TestEncode(t, ctx, &planned),
			})
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, d := range resp.Diagnostics {
				if d.Severity == tfprotov6.DiagnosticSeverityError && d.Summary == certificateSigningRequestV1ErrNoUpdate {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected %q, got %v", certificateSigningRequestV1ErrNoUpdate, resp.Diagnostics)
			}

			typ := csrV1TestSchemaType(ctx)
			got, err := resp.NewState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			want, err := csrV1TestEncode(t, ctx, &prior).Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(want) {
				t.Fatalf("failed update changed state:\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

// The state-only transitions Update accepts must not trip the safeguard: SDKv2's zero
// values ("" for unset strings, 0 for unset expiration_seconds, an empty usages set)
// against the framework's null.
func TestCertificateSigningRequestV1ReplaceOnlyChanged_zeroValues(t *testing.T) {
	ctx := context.Background()
	prior := csrV1TestModel(t, types.StringValue(""), csrV1TestMap(t, nil), csrV1TestMap(t, nil))
	prior.Metadata[0].Name = types.StringValue("")
	prior.Spec[0].Usages = types.SetValueMust(types.StringType, []attr.Value{})
	prior.Spec[0].ExpirationSeconds = types.Int64Value(0)

	planned := csrV1TestModel(t, types.StringNull(), csrV1TestMap(t, nil), csrV1TestMap(t, nil))
	planned.Metadata[0].Name = types.StringNull()
	planned.Spec[0].Usages = types.SetNull(types.StringType)
	planned.Spec[0].ExpirationSeconds = types.Int64Null()

	if certificateSigningRequestV1ReplaceOnlyChanged(ctx, prior, planned) {
		t.Fatal("zero values against null reported as a change")
	}

	// Unknown planned values are not a change (they cannot occur at apply).
	planned.Metadata[0].Name = types.StringUnknown()
	planned.AutoApprove = types.BoolUnknown()
	if certificateSigningRequestV1ReplaceOnlyChanged(ctx, prior, planned) {
		t.Fatal("unknown planned values reported as a change")
	}

	// Same usages in a different order are the same set.
	prior.Spec[0].Usages = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("client auth"), types.StringValue("digital signature")})
	planned.Spec[0].Usages = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("digital signature"), types.StringValue("client auth")})
	if certificateSigningRequestV1ReplaceOnlyChanged(ctx, prior, planned) {
		t.Fatal("equal usages sets reported as a change")
	}

	// A spec element appearing or disappearing is a change.
	planned.Spec = nil
	if !certificateSigningRequestV1ReplaceOnlyChanged(ctx, prior, planned) {
		t.Fatal("removed spec not reported as a change")
	}
}
