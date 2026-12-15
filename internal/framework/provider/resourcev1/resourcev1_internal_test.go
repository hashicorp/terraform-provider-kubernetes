// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package resourcev1

import (
	"strings"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"
)

func TestSameJSON(t *testing.T) {
	for name, c := range map[string]struct {
		a, b string
		want bool
	}{
		"key order and whitespace": {`{"a":1,"b":{"c":[1,2]}}`, "{ \"b\": {\"c\": [1, 2]},\n \"a\": 1 }", true},
		"number spelling":          {`{"a":1}`, `{"a":1.0}`, false},
		"escaped characters":       {`{"a":"<&>/"}`, `{"a":"\u003c\u0026\u003e\/"}`, true},
		"large integers":           {`{"a":12345678901234567890}`, `{"a":12345678901234567891}`, false},
		"array order":              {`{"a":[1,2]}`, `{"a":[2,1]}`, false},
		"null and absent":          {`{"a":null}`, `{}`, false},
		"string and number":        {`{"a":"1"}`, `{"a":1}`, false},
		"invalid document":         {`{"a":1}`, `{"a":1`, false},
	} {
		if got := sameJSON(c.a, c.b); got != c.want {
			t.Errorf("%s: sameJSON(%s, %s) = %t, want %t", name, c.a, c.b, got, c.want)
		}
	}
}

// The canonical form is the one a patch leaves unchanged on the API server.
func TestCanonicalJSON(t *testing.T) {
	for document, want := range map[string]string{
		"{ \"b\" : 1.0,\n  \"a\": [1, 2] }": `{"b":1.0,"a":[1,2]}`,
		`{"a":"<&> é","b":1e3}`:             `{"a":"\u003c\u0026\u003e é","b":1e3}`,
		`{"a":`:                             `{"a":`,
	} {
		if got := string(canonicalJSON(document)); got != want {
			t.Errorf("canonicalJSON(%s) = %s, want %s", document, got, want)
		}
	}
}

func TestClaimSpecDropped(t *testing.T) {
	spec := func(change func(*resourcev1.ExactDeviceRequest, *resourcev1.DeviceSubRequest)) resourcev1.ResourceClaimSpec {
		exactly, sub := &resourcev1.ExactDeviceRequest{}, resourcev1.DeviceSubRequest{Name: "any"}
		change(exactly, &sub)
		return resourcev1.ResourceClaimSpec{Devices: resourcev1.DeviceClaim{Requests: []resourcev1.DeviceRequest{
			{Name: "gpu", Exactly: exactly}, {Name: "nic", FirstAvailable: []resourcev1.DeviceSubRequest{sub}},
		}}}
	}
	plain := spec(func(*resourcev1.ExactDeviceRequest, *resourcev1.DeviceSubRequest) {})
	for name, c := range map[string]struct {
		sent resourcev1.ResourceClaimSpec
		want string
	}{
		"nothing gated": {plain, ""},
		"admin access": {spec(func(exactly *resourcev1.ExactDeviceRequest, _ *resourcev1.DeviceSubRequest) {
			exactly.AdminAccess = ptr.To(true)
		}), `admin_access of request "gpu". The API server drops it unless the DRAAdminAccess feature`},
		"capacity": {spec(func(exactly *resourcev1.ExactDeviceRequest, _ *resourcev1.DeviceSubRequest) {
			exactly.Capacity = &resourcev1.CapacityRequirements{}
		}), `the capacity of request "gpu". The API server drops it unless the DRAConsumableCapacity feature`},
		"subrequest tolerations": {spec(func(_ *resourcev1.ExactDeviceRequest, sub *resourcev1.DeviceSubRequest) {
			sub.Tolerations = []resourcev1.DeviceToleration{{Operator: resourcev1.DeviceTolerationOpExists}}
		}), `the tolerations of request "nic/any". The API server drops it unless the DRADeviceTaints feature`},
	} {
		if err := claimSpecDropped(c.sent, c.sent); err != nil {
			t.Errorf("%s: kept spec reported as dropped: %s", name, err)
		}
		err := claimSpecDropped(c.sent, plain)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: claimSpecDropped = %v, want %q", name, err, c.want)
		}
	}
}
