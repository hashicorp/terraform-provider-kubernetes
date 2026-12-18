// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package certificatesv1

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
)

// csrV1TestProvider is only for defensive unit tests that HCL and Terraform cannot reach,
// such as applying a change after a replacement modifier has been lost.
type csrV1TestProvider struct{}

func (csrV1TestProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "kubernetes"
}

func (csrV1TestProvider) Schema(context.Context, provider.SchemaRequest, *provider.SchemaResponse) {}

func (csrV1TestProvider) Configure(context.Context, provider.ConfigureRequest, *provider.ConfigureResponse) {
}

func (csrV1TestProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewCertificateSigningRequestV1}
}

func (csrV1TestProvider) DataSources(context.Context) []func() datasource.DataSource { return nil }

const csrV1TestTypeName = "kubernetes_certificate_signing_request_v1"

func csrV1TestServer(t *testing.T) tfprotov6.ProviderServer {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(csrV1TestProvider{})()
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func csrV1TestSchemaType(ctx context.Context) tftypes.Type {
	return certificateSigningRequestV1Schema(ctx).Type().TerraformType(ctx)
}

func csrV1TestMap(t *testing.T, values map[string]string) types.Map {
	t.Helper()
	if values == nil {
		return types.MapNull(types.StringType)
	}
	elems := make(map[string]attr.Value, len(values))
	for key, value := range values {
		elems[key] = types.StringValue(value)
	}
	return types.MapValueMust(types.StringType, elems)
}

func csrV1TestTimeouts(create *string) timeouts.Value {
	attrTypes := map[string]attr.Type{"create": types.StringType}
	if create == nil {
		return timeouts.Value{Object: types.ObjectNull(attrTypes)}
	}
	return timeouts.Value{Object: types.ObjectValueMust(attrTypes, map[string]attr.Value{
		"create": types.StringValue(*create),
	})}
}

func csrV1TestModel(t *testing.T, generateName types.String, labels, annotations types.Map) CertificateSigningRequestV1Model {
	t.Helper()
	return CertificateSigningRequestV1Model{
		ID:          types.StringValue("csr-test"),
		AutoApprove: types.BoolValue(true),
		Certificate: types.StringValue("CERT"),
		Metadata: []common.MetadataModel{{
			MetadataBase: common.MetadataBase{
				Name:            types.StringValue("csr-test"),
				Labels:          labels,
				Annotations:     annotations,
				Generation:      types.Int64Value(0),
				ResourceVersion: types.StringValue(""),
				UID:             types.StringValue(""),
			},
			GenerateName: generateName,
		}},
		Spec: []CertificateSigningRequestV1SpecModel{{
			ExpirationSeconds: types.Int64Value(0),
			Request:           types.StringValue("REQUEST"),
			SignerName:        types.StringValue("kubernetes.io/kube-apiserver-client"),
			Usages:            types.SetValueMust(types.StringType, []attr.Value{types.StringValue("client auth")}),
		}},
		Timeouts: csrV1TestTimeouts(nil),
	}
}

func csrV1TestEncode(t *testing.T, ctx context.Context, model any) *tfprotov6.DynamicValue {
	t.Helper()
	schema := certificateSigningRequestV1Schema(ctx)
	typ := csrV1TestSchemaType(ctx)
	state := tfsdk.State{Schema: schema, Raw: tftypes.NewValue(typ, nil)}
	if diags := state.Set(ctx, model); diags.HasError() {
		t.Fatalf("encoding state: %v", diags)
	}
	value, err := tfprotov6.NewDynamicValue(typ, state.Raw)
	if err != nil {
		t.Fatal(err)
	}
	return &value
}
