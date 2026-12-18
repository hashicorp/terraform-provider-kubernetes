// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// State as an apply of provider 3.6.0 left it, for both the versioned and the
// deprecated type.
const legacyWebhookConfigurationState = `{
  "id": "example.terraform.io",
  "metadata": [{"annotations": null, "generate_name": "", "generation": 1, "labels": {}, "name": "example.terraform.io", "resource_version": "42", "uid": "u1"}],
  "webhook": [{
    "admission_review_versions": ["v1"],
    "client_config": [{"ca_bundle": "", "service": [{"name": "svc", "namespace": "default", "path": "", "port": 443}], "url": ""}],
    "failure_policy": "Fail",
    "match_policy": "Equivalent",
    "name": "example.terraform.io",
    "namespace_selector": [],
    "object_selector": [{"match_expressions": [{"key": "tier", "operator": "Exists", "values": null}], "match_labels": null}],
    "reinvocation_policy": "Never",
    "rule": [],
    "side_effects": "None",
    "timeout_seconds": 10
  }]
}`

func TestWebhookConfigurationV1LegacyState(t *testing.T) {
	ctx := context.Background()
	r := NewMutatingWebhookConfigurationV1().(*WebhookConfigurationV1)
	raw := &tfprotov6.RawState{JSON: []byte(legacyWebhookConfigurationState)}

	// Both upgrade and move normalize the unset name prefix and selector
	// collections without changing the configured service port.
	check := func(t *testing.T, state tfsdk.State) {
		t.Helper()
		webhook := path.Root("webhook").AtListIndex(0)
		selector := webhook.AtName("object_selector").AtListIndex(0)
		var generateName types.String
		var port types.Int64
		var matchLabels types.Map
		var values types.Set
		diags := state.GetAttribute(ctx, path.Root("metadata").AtListIndex(0).AtName("generate_name"), &generateName)
		diags.Append(state.GetAttribute(ctx, webhook.AtName("client_config").AtListIndex(0).AtName("service").AtListIndex(0).AtName("port"), &port)...)
		diags.Append(state.GetAttribute(ctx, selector.AtName("match_labels"), &matchLabels)...)
		diags.Append(state.GetAttribute(ctx, selector.AtName("match_expressions").AtListIndex(0).AtName("values"), &values)...)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if !generateName.IsNull() {
			t.Errorf("generate_name is %s, expected null", generateName)
		}
		if port.ValueInt64() != 443 {
			t.Errorf("service port is %s, expected 443", port)
		}
		if matchLabels.IsNull() || values.IsNull() {
			t.Errorf("match_labels is %s and values is %s, expected both empty", matchLabels, values)
		}
	}

	var upgraded resource.UpgradeStateResponse
	r.UpgradeState(ctx)[0].StateUpgrader(ctx, resource.UpgradeStateRequest{RawState: raw}, &upgraded)
	if upgraded.Diagnostics.HasError() {
		t.Fatal(upgraded.Diagnostics)
	}
	check(t, upgraded.State)

	moved := resource.MoveStateResponse{TargetIdentity: &tfsdk.ResourceIdentity{Schema: common.IdentitySchema()}}
	r.MoveState(ctx)[0].StateMover(ctx, resource.MoveStateRequest{
		SourceTypeName:        "kubernetes_mutating_webhook_configuration",
		SourceProviderAddress: "registry.terraform.io/hashicorp/kubernetes",
		SourceRawState:        raw,
	}, &moved)
	if moved.Diagnostics.HasError() {
		t.Fatal(moved.Diagnostics)
	}
	check(t, moved.TargetState)
	var identity common.ResourceIdentity
	if diags := moved.TargetIdentity.Get(ctx, &identity); diags.HasError() || identity != r.identity("example.terraform.io") {
		t.Errorf("identity is %v (%v)", identity, diags)
	}

	// The validating kind takes no state of the mutating one.
	other := resource.MoveStateResponse{}
	NewValidatingWebhookConfigurationV1().(*WebhookConfigurationV1).MoveState(ctx)[0].StateMover(ctx, resource.MoveStateRequest{
		SourceTypeName:        "kubernetes_mutating_webhook_configuration",
		SourceProviderAddress: "registry.terraform.io/hashicorp/kubernetes",
		SourceRawState:        raw,
	}, &other)
	if !other.TargetState.Raw.IsNull() || other.Diagnostics.HasError() {
		t.Errorf("expected the move to be skipped, got %s %v", other.TargetState.Raw, other.Diagnostics)
	}
}

func TestWebhookURLProblems(t *testing.T) {
	for value, want := range map[string][]string{
		"https://example.com/hook": nil,
		"https://10.0.0.1:8443":    nil,
		"http://example.com":       {"url: scheme must be https"},
		"https:///hook":            {"url: host must be provided"},
		"https://user@example.com": {"url: user info is not permitted"},
		"https://example.com?a=b":  {"url: fragments and query parameters are not permitted"},
		"https://example.com#a":    {"url: fragments and query parameters are not permitted"},
		"":                         {"url: scheme must be https", "url: host must be provided"},
	} {
		if got := webhookURLProblems(value); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", value, got, want)
		}
	}
}
