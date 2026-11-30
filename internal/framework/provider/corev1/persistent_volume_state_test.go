// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// State as provider 3.5.0 wrote it, with the unset volume sources left out.
const legacyPersistentVolumeState = `{
  "id": "pv",
  "metadata": [{"annotations": {}, "generation": 0, "labels": {}, "name": %q, "resource_version": "42", "uid": "u1"}],
  "spec": [{
    "access_modes": ["ReadWriteOnce"],
    "capacity": {"storage": "1Gi"},
    "claim_ref": %s,
    "mount_options": [],
    "node_affinity": [],
    "persistent_volume_reclaim_policy": "Retain",
    "persistent_volume_source": [{"host_path": [{"path": "/tmp/pv", "type": ""}], "nfs": []}],
    "storage_class_name": "",
    "volume_mode": "Filesystem"
  }],
  "timeouts": null
}`

func TestPersistentVolumeV1LegacyState(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		name, claimRef string
		wantClaim      string
		wantError      string
	}{
		"unbound volume":             {name: "pv", claimRef: `[]`},
		"bound volume":               {name: "pv", claimRef: `[{"name": "claim", "namespace": "apps"}]`, wantClaim: "apps/claim"},
		"name of a failed create":    {name: "", claimRef: `[]`},
		"two claim references":       {name: "pv", claimRef: `[{"name": "a", "namespace": "x"}, {"name": "b", "namespace": "x"}]`, wantError: "2 claim_ref blocks"},
		"name that is not the ID":    {name: "other", claimRef: `[]`, wantError: "does not match"},
		"claim reference not a list": {name: "pv", claimRef: `"claim"`, wantError: "unexpected type"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			raw := &tfprotov6.RawState{JSON: []byte(fmt.Sprintf(legacyPersistentVolumeState, c.name, c.claimRef))}
			state, diags := (&PersistentVolumeV1{}).decodeLegacyState(ctx, raw, "upgrade")
			if c.wantError != "" {
				if !diags.HasError() || !strings.Contains(diags[0].Detail(), c.wantError) {
					t.Fatalf("expected an error containing %q, got %v", c.wantError, diags)
				}
				return
			}
			if diags.HasError() {
				t.Fatal(diags)
			}
			var volume types.String
			var claim types.Object
			spec := path.Root("spec").AtListIndex(0)
			diags.Append(state.GetAttribute(ctx, path.Root("metadata").AtListIndex(0).AtName("name"), &volume)...)
			diags.Append(state.GetAttribute(ctx, spec.AtName("claim_ref"), &claim)...)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if volume.ValueString() != "pv" {
				t.Errorf("metadata name is %s", volume)
			}
			got := ""
			if !claim.IsNull() {
				attributes := claim.Attributes()
				got = attributes["namespace"].(types.String).ValueString() + "/" + attributes["name"].(types.String).ValueString()
			}
			if got != c.wantClaim {
				t.Errorf("claim_ref is %q, expected %q", got, c.wantClaim)
			}
		})
	}
}

const legacyPersistentVolumeClaimState = `{
  "id": "apps/claim",
  "metadata": [{"annotations": {}, "generate_name": "", "generation": 0, "labels": {}, "name": "claim", "namespace": %q, "resource_version": "42", "uid": "u1"}],
  "spec": [{
    "access_modes": ["ReadWriteOnce"],
    "resources": [{"limits": {}, "requests": {"storage": "1Gi"}}],
    "selector": [],
    "storage_class_name": "standard",
    "volume_mode": "Filesystem",
    "volume_name": ""
  }],
  "timeouts": {"create": ""}
}`

func TestPersistentVolumeClaimV1LegacyState(t *testing.T) {
	ctx := context.Background()
	raw := &tfprotov6.RawState{JSON: []byte(fmt.Sprintf(legacyPersistentVolumeClaimState, "apps"))}
	state, diags := (&PersistentVolumeClaimV1{}).decodeLegacyState(ctx, raw, "upgrade")
	if diags.HasError() {
		t.Fatal(diags)
	}
	var model PersistentVolumeClaimV1Model
	if diags := state.Get(ctx, &model); diags.HasError() {
		t.Fatal(diags)
	}
	// SDKv2 stored "" for an unset generate_name and timeout, and state from
	// before wait_until_bound existed has no value for it.
	if !model.Metadata[0].GenerateName.IsNull() {
		t.Errorf("generate_name is %s, expected null", model.Metadata[0].GenerateName)
	}
	if !model.Timeouts.Attributes()["create"].IsNull() {
		t.Errorf("timeouts.create is %s, expected null", model.Timeouts.Attributes()["create"])
	}
	if !model.WaitUntilBound.ValueBool() {
		t.Errorf("wait_until_bound is %s, expected true", model.WaitUntilBound)
	}
	var volumeName types.String
	state.GetAttribute(ctx, path.Root("spec").AtListIndex(0).AtName("volume_name"), &volumeName)
	if volumeName.IsNull() || volumeName.ValueString() != "" {
		t.Errorf("volume_name is %s, expected the stored empty string", volumeName)
	}

	raw = &tfprotov6.RawState{JSON: []byte(fmt.Sprintf(legacyPersistentVolumeClaimState, "other"))}
	if _, diags := (&PersistentVolumeClaimV1{}).decodeLegacyState(ctx, raw, "upgrade"); !diags.HasError() {
		t.Error("expected an error for a namespace that does not match the ID")
	}
}

// What refuses a plan that replaces a volume or claim: a dry run that fails
// validation, and a new name that another object holds.
func TestPersistentVolumeReplacementRejection(t *testing.T) {
	claims := schema.GroupResource{Resource: "persistentvolumeclaims"}
	taken := apierrors.NewAlreadyExists(claims, "a")
	for name, tc := range map[string]struct {
		err     error
		renamed bool
		refused bool
	}{
		"accepted":                       {nil, true, false},
		"invalid":                        {apierrors.NewInvalid(schema.GroupKind{Kind: "PersistentVolumeClaim"}, "a", nil), false, true},
		"name held by the current one":   {taken, false, false},
		"name held by another object":    {taken, true, true},
		"may not create":                 {apierrors.NewForbidden(claims, "a", errors.New("read only")), true, false},
		"namespace created by the apply": {apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "other"), true, false},
	} {
		if got := replacementRejection(tc.err, tc.renamed) != ""; got != tc.refused {
			t.Errorf("%s: refused = %t, want %t", name, got, tc.refused)
		}
	}
	for name, tc := range map[string]struct {
		current, next string
		renamed       bool
	}{
		"same name":                      {"ns/a", "ns/a", false},
		"another name":                   {"ns/a", "ns/b", true},
		"same name in another namespace": {"ns/a", "other/a", true},
		"name generated or unknown":      {"ns/a", "", false},
	} {
		if got := takesAnotherName(tc.current, tc.next); got != tc.renamed {
			t.Errorf("%s: renamed = %t, want %t", name, got, tc.renamed)
		}
	}
}
