// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package gatewaynetworkingv1

import "testing"

func TestTLSRouteHostnameIsIP(t *testing.T) {
	tests := []struct {
		name     string
		hostname string
		want     bool
	}{
		{name: "ipv4", hostname: "10.0.0.1", want: true},
		{name: "ipv6 loopback", hostname: "::1", want: true},
		{name: "ipv6", hostname: "2001:db8::1", want: true},
		{name: "ipv4 leading zero", hostname: "010.0.0.1", want: false},
		{name: "ipv4 octet out of range", hostname: "10.0.0.256", want: false},
		{name: "ipv4 mapped ipv6", hostname: "::ffff:1.2.3.4", want: false},
		{name: "ipv6 zone", hostname: "fe80::1%eth0", want: false},
		{name: "hostname", hostname: "foo.example.com", want: false},
		{name: "wildcard hostname", hostname: "*.example.com", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := tlsRouteHostnameIsIP(test.hostname); got != test.want {
				t.Errorf("tlsRouteHostnameIsIP(%q) = %t, want %t", test.hostname, got, test.want)
			}
		})
	}
}
