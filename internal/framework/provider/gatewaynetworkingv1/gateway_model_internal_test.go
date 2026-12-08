// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestGatewayListenersDuplicateNameOwner(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		owner      string
		wantDetail string
	}{
		{owner: "Gateway", wantDetail: "Listener names must be unique within a Gateway."},
		{owner: "ListenerSet", wantDetail: "Listener names must be unique within a ListenerSet."},
	} {
		t.Run(test.owner, func(t *testing.T) {
			listener := func(port int64) types.Object {
				return types.ObjectValueMust(gatewayListenerTypes, map[string]attr.Value{
					"name":           types.StringValue("http"),
					"hostname":       types.StringNull(),
					"port":           types.Int64Value(port),
					"protocol":       types.StringValue("HTTP"),
					"tls":            types.ObjectNull(gatewayListenerTLSTypes),
					"allowed_routes": types.ObjectNull(gatewayAllowedRoutesTypes),
				})
			}
			listeners := types.ListValueMust(types.ObjectType{AttrTypes: gatewayListenerTypes}, []attr.Value{
				listener(80), listener(81),
			})
			diagnostics := validateGatewayListeners(ctx, listeners, test.owner)
			if len(diagnostics) != 1 {
				t.Fatalf("got %d diagnostics, want exactly one error diagnostic: %v", len(diagnostics), diagnostics)
			}
			diagnostic := diagnostics[0]
			if diagnostic.Severity() != diag.SeverityError {
				t.Fatalf("diagnostic severity = %s, want Error", diagnostic.Severity())
			}
			if diagnostic.Summary() != "Duplicate listener name" {
				t.Errorf("diagnostic summary = %q, want %q", diagnostic.Summary(), "Duplicate listener name")
			}
			if diagnostic.Detail() != test.wantDetail {
				t.Errorf("diagnostic detail = %q, want %q", diagnostic.Detail(), test.wantDetail)
			}
			diagnosticWithPath, ok := diagnostic.(diag.DiagnosticWithPath)
			if !ok {
				t.Fatalf("diagnostic %T has no attribute path", diagnostic)
			}
			wantPath := path.Root("spec").AtName("listeners").AtListIndex(1).AtName("name")
			if !diagnosticWithPath.Path().Equal(wantPath) {
				t.Errorf("diagnostic path = %s, want %s", diagnosticWithPath.Path(), wantPath)
			}
		})
	}
}
