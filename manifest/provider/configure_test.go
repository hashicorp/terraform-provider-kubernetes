// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// newConfigureProviderRequest encodes the given attribute values against the
// provider schema. Attributes that are not supplied are null and blocks are empty.
func newConfigureProviderRequest(t *testing.T, values map[string]tftypes.Value) *tfprotov5.ConfigureProviderRequest {
	t.Helper()

	schema := GetProviderConfigSchema()
	objType := GetObjectTypeFromSchema(schema).(tftypes.Object)

	cfg := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for _, att := range schema.Block.Attributes {
		cfg[att.Name] = tftypes.NewValue(att.Type, nil)
	}
	for _, block := range schema.Block.BlockTypes {
		cfg[block.TypeName] = tftypes.NewValue(objType.AttributeTypes[block.TypeName], []tftypes.Value{})
	}
	for name, v := range values {
		cfg[name] = v
	}

	dv, err := tfprotov5.NewDynamicValue(objType, tftypes.NewValue(objType, cfg))
	if err != nil {
		t.Fatalf("failed to encode provider configuration: %v", err)
	}
	return &tfprotov5.ConfigureProviderRequest{
		TerraformVersion: "1.10.0",
		Config:           &dv,
	}
}

func TestConfigureProvider(t *testing.T) {
	unknown := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	yes := tftypes.NewValue(tftypes.Bool, true)

	const noServer = "invalid configuration: default cluster has no server defined"

	tests := []struct {
		name                    string
		config                  map[string]tftypes.Value
		deferralAllowed         bool
		wantError               string // substring of an error diagnostic; empty means no error
		wantHost                string // empty means no client config is expected
		wantClientConfigUnknown bool
	}{
		{
			name:   "unknown host with insecure",
			config: map[string]tftypes.Value{"host": unknown, "insecure": yes},
		},
		{
			name:   "unknown host with proxy url",
			config: map[string]tftypes.Value{"host": unknown, "proxy_url": str("http://proxy.invalid:3128")},
		},
		{
			name:   "unknown host with tls server name",
			config: map[string]tftypes.Value{"host": unknown, "tls_server_name": str("kubernetes.invalid")},
		},
		{
			name:   "unknown host and cluster ca",
			config: map[string]tftypes.Value{"host": unknown, "cluster_ca_certificate": unknown},
		},
		{
			name:                    "unknown host with insecure and deferral allowed",
			config:                  map[string]tftypes.Value{"host": unknown, "insecure": yes},
			deferralAllowed:         true,
			wantClientConfigUnknown: true,
		},
		{
			name:      "omitted host with insecure",
			config:    map[string]tftypes.Value{"insecure": yes},
			wantError: noServer,
		},
		{
			name:      "omitted host with unknown token and insecure",
			config:    map[string]tftypes.Value{"token": unknown, "insecure": yes},
			wantError: noServer,
		},
		{
			name:      "unknown host with invalid proxy url",
			config:    map[string]tftypes.Value{"host": unknown, "proxy_url": str("://invalid")},
			wantError: "invalid 'proxy-url'",
		},
		{
			name:      "unknown host with malformed cluster ca",
			config:    map[string]tftypes.Value{"host": unknown, "cluster_ca_certificate": str("not a certificate")},
			wantError: "'cluster_ca_certificate' is not a valid PEM encoded certificate",
		},
		{
			name:     "known host",
			config:   map[string]tftypes.Value{"host": str("https://kubernetes.invalid")},
			wantHost: "https://kubernetes.invalid",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Not parallel: the provider reads these from the process environment.
			for _, name := range []string{
				"KUBE_CONFIG_PATH",
				"KUBE_CONFIG_PATHS",
				"KUBE_CLIENT_CERT_DATA",
				"KUBE_CLUSTER_CA_CERT_DATA",
				"KUBE_INSECURE",
				"KUBE_TLS_SERVER_NAME",
				"KUBE_HOST",
				"KUBE_CLIENT_KEY_DATA",
				"KUBE_CTX",
				"KUBE_CTX_CLUSTER",
				"KUBE_CTX_AUTH_INFO",
				"KUBE_USERNAME",
				"KUBE_PASSWORD",
				"KUBE_TOKEN",
				"KUBE_PROXY_URL",
				"KUBERNETES_SERVICE_HOST",
				"KUBERNETES_SERVICE_PORT",
			} {
				t.Setenv(name, "")
			}

			req := newConfigureProviderRequest(t, tc.config)
			if tc.deferralAllowed {
				req.ClientCapabilities = &tfprotov5.ConfigureProviderClientCapabilities{DeferralAllowed: true}
			}

			s := &RawProviderServer{logger: hclog.NewNullLogger()}
			resp, err := s.ConfigureProvider(context.Background(), req)
			if err != nil {
				t.Fatalf("ConfigureProvider returned an error: %v", err)
			}

			var errDetails []string
			for _, d := range resp.Diagnostics {
				if d.Severity == tfprotov5.DiagnosticSeverityError {
					errDetails = append(errDetails, d.Detail)
				}
			}
			switch {
			case tc.wantError == "" && len(errDetails) > 0:
				t.Fatalf("unexpected error diagnostics: %q", errDetails)
			case tc.wantError != "" && !slices.ContainsFunc(errDetails, func(d string) bool { return strings.Contains(d, tc.wantError) }):
				t.Fatalf("expected an error diagnostic containing %q, got %q", tc.wantError, errDetails)
			}

			switch {
			case tc.wantHost == "" && s.clientConfig != nil:
				t.Errorf("expected no client config, got host %q", s.clientConfig.Host)
			case tc.wantHost != "" && s.clientConfig == nil:
				t.Errorf("expected a client config for host %q, got none", tc.wantHost)
			case tc.wantHost != "" && s.clientConfig.Host != tc.wantHost:
				t.Errorf("expected client config host %q, got %q", tc.wantHost, s.clientConfig.Host)
			}

			if s.clientConfigUnknown != tc.wantClientConfigUnknown {
				t.Errorf("expected clientConfigUnknown to be %t, got %t", tc.wantClientConfigUnknown, s.clientConfigUnknown)
			}
		})
	}
}
