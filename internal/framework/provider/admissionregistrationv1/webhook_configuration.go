// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"
	"fmt"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"
	arv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	k8sclient "k8s.io/client-go/kubernetes"
)

var (
	_ resource.Resource                    = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithConfigure       = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithIdentity        = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithImportState     = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithModifyPlan      = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithMoveState       = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithUpgradeIdentity = (*WebhookConfigurationV1)(nil)
	_ resource.ResourceWithUpgradeState    = (*WebhookConfigurationV1)(nil)
)

const webhookConfigurationAPIVersion = "admissionregistration.k8s.io/v1"

// WebhookConfigurationV1 manages a MutatingWebhookConfiguration or a
// ValidatingWebhookConfiguration. The two kinds share everything but their
// names, the reinvocation policy of a mutating webhook and the typed client.
type WebhookConfigurationV1 struct {
	SDKv2Meta func() any
	kind      *webhookConfigurationKind
}

type webhookConfigurationModel struct {
	ID       types.String           `tfsdk:"id"`
	Metadata []common.MetadataModel `tfsdk:"metadata"`
	Webhook  types.List             `tfsdk:"webhook"`
}

// webhookConfiguration holds the metadata and flattened webhooks for either kind.
type webhookConfiguration struct {
	metav1.ObjectMeta
	webhooks []interface{}
}

// webhookConfigurationAPI is the typed client of one kind.
type webhookConfigurationAPI interface {
	// expand returns the typed webhooks, the value of a patch.
	expand(webhooks []interface{}) any
	create(ctx context.Context, conn *k8sclient.Clientset, metadata metav1.ObjectMeta, webhooks []interface{}) (*webhookConfiguration, error)
	get(ctx context.Context, conn *k8sclient.Clientset, name string) (*webhookConfiguration, error)
	patch(ctx context.Context, conn *k8sclient.Clientset, name string, data []byte) (*webhookConfiguration, error)
	delete(ctx context.Context, conn *k8sclient.Clientset, name string) error
}

type webhookConfigurationKind struct {
	kind string
	// name is the resource type name without the provider prefix or version suffix.
	name        string
	object      string
	description string
	// docs and webhookDocs are the Kubernetes API descriptions of the object
	// and of one of its webhooks.
	docs, webhookDocs map[string]string
	mutating          bool
	api               webhookConfigurationAPI
	schema            func() schema.Schema
	adapter           func() *common.SDKv2BlockAdapter
}

func newWebhookConfigurationKind(kind webhookConfigurationKind) *webhookConfigurationKind {
	k := &kind
	k.schema = sync.OnceValue(func() schema.Schema { return webhookConfigurationSchema(k) })
	// The resources and data source share the same webhook converters.
	k.adapter = sync.OnceValue(func() *common.SDKv2BlockAdapter {
		return common.NewSDKv2BlockAdapter("webhook", webhooksBlock(k))
	})
	return k
}

var mutatingWebhookConfiguration = newWebhookConfigurationKind(webhookConfigurationKind{
	kind:        "MutatingWebhookConfiguration",
	name:        "mutating_webhook_configuration",
	object:      "mutating webhook configuration",
	description: "Mutating Webhook Configuration configures a [mutating admission webhook](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#what-are-admission-webhooks).",
	docs:        arv1.MutatingWebhookConfiguration{}.SwaggerDoc(),
	webhookDocs: arv1.MutatingWebhook{}.SwaggerDoc(),
	mutating:    true,
	api:         mutatingWebhooks{},
})

var validatingWebhookConfiguration = newWebhookConfigurationKind(webhookConfigurationKind{
	kind:        "ValidatingWebhookConfiguration",
	name:        "validating_webhook_configuration",
	object:      "validating webhook configuration",
	description: "Validating Webhook Configuration configures a [validating admission webhook](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#what-are-admission-webhooks).",
	docs:        arv1.ValidatingWebhookConfiguration{}.SwaggerDoc(),
	webhookDocs: arv1.ValidatingWebhook{}.SwaggerDoc(),
	api:         validatingWebhooks{},
})

func NewMutatingWebhookConfigurationV1() resource.Resource {
	return &WebhookConfigurationV1{kind: mutatingWebhookConfiguration}
}

func NewValidatingWebhookConfigurationV1() resource.Resource {
	return &WebhookConfigurationV1{kind: validatingWebhookConfiguration}
}

func (r *WebhookConfigurationV1) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.kind.name + "_v1"
}

func (r *WebhookConfigurationV1) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	meta, ok := req.ProviderData.(func() any)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected func() any, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.SDKv2Meta = meta
}

func (r *WebhookConfigurationV1) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.kind.schema()
}

func (r *WebhookConfigurationV1) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = common.IdentitySchema()
}

// UpgradeIdentity accepts the empty version 0 identity of state written
// before the provider had resource identity.
func (r *WebhookConfigurationV1) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	return common.UpgradeIdentity(r.kind.kind, webhookConfigurationAPIVersion)
}

func (r *WebhookConfigurationV1) identity(name string) common.ResourceIdentity {
	return common.ResourceIdentity{
		APIVersion: types.StringValue(webhookConfigurationAPIVersion),
		Kind:       types.StringValue(r.kind.kind),
		Name:       types.StringValue(name),
	}
}

// ImportState takes the name of the object, as the import ID or from a
// resource identity. Read fills in the rest.
func (r *WebhookConfigurationV1) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := req.ID
	if req.Identity != nil && !req.Identity.Raw.IsNull() {
		var identity common.ResourceIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identity.Kind.ValueString() != r.kind.kind || identity.APIVersion.ValueString() != webhookConfigurationAPIVersion {
			resp.Diagnostics.AddError("Invalid import identity",
				fmt.Sprintf("Import requires api_version = %q and kind = %q.", webhookConfigurationAPIVersion, r.kind.kind))
			return
		}
		name = identity.Name.ValueString()
	}
	if name == "" {
		resp.Diagnostics.AddError("Invalid import ID", "The import ID is the name of the "+r.kind.object+".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), name)...)
	resp.Diagnostics.Append(common.SetIdentity(ctx, resp.Identity, r.identity(name))...)
}

// ModifyPlan plans no change when the plan differs from state only in computed
// values, which the Framework marks unknown when an omitted label or selector
// map keeps the empty value in state.
func (r *WebhookConfigurationV1) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	plan, unchanged, err := common.NoOpPlan(req.Config.Raw, req.Plan.Raw, req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Unable to compare the plan with state", err.Error())
		return
	}
	if unchanged {
		resp.Plan.Raw = plan
	}
}

func (r *WebhookConfigurationV1) clientset() (*k8sclient.Clientset, kubernetes.MetadataFilters, diag.Diagnostics) {
	clients, filters, diags := common.ResolveSDKv2Meta(r.SDKv2Meta)
	if diags.HasError() {
		return nil, nil, diags
	}
	conn, err := clients.MainClientset()
	if err != nil {
		diags.AddError("Kubernetes client error", err.Error())
		return nil, nil, diags
	}
	return conn, filters, diags
}

type mutatingWebhooks struct{}

func (mutatingWebhooks) expand(webhooks []interface{}) any {
	return kubernetes.ExpandMutatingWebhooks(webhooks)
}

func (mutatingWebhooks) result(object *arv1.MutatingWebhookConfiguration, err error) (*webhookConfiguration, error) {
	if err != nil {
		return nil, err
	}
	return &webhookConfiguration{ObjectMeta: object.ObjectMeta, webhooks: kubernetes.FlattenMutatingWebhooks(object.Webhooks)}, nil
}

func (a mutatingWebhooks) create(ctx context.Context, conn *k8sclient.Clientset, metadata metav1.ObjectMeta, webhooks []interface{}) (*webhookConfiguration, error) {
	object := &arv1.MutatingWebhookConfiguration{ObjectMeta: metadata, Webhooks: kubernetes.ExpandMutatingWebhooks(webhooks)}
	return a.result(conn.AdmissionregistrationV1().MutatingWebhookConfigurations().Create(ctx, object, metav1.CreateOptions{}))
}

func (a mutatingWebhooks) get(ctx context.Context, conn *k8sclient.Clientset, name string) (*webhookConfiguration, error) {
	return a.result(conn.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(ctx, name, metav1.GetOptions{}))
}

func (a mutatingWebhooks) patch(ctx context.Context, conn *k8sclient.Clientset, name string, data []byte) (*webhookConfiguration, error) {
	return a.result(conn.AdmissionregistrationV1().MutatingWebhookConfigurations().Patch(ctx, name, k8stypes.JSONPatchType, data, metav1.PatchOptions{}))
}

func (mutatingWebhooks) delete(ctx context.Context, conn *k8sclient.Clientset, name string) error {
	return conn.AdmissionregistrationV1().MutatingWebhookConfigurations().Delete(ctx, name, metav1.DeleteOptions{})
}

type validatingWebhooks struct{}

func (validatingWebhooks) expand(webhooks []interface{}) any {
	return kubernetes.ExpandValidatingWebhooks(webhooks)
}

func (validatingWebhooks) result(object *arv1.ValidatingWebhookConfiguration, err error) (*webhookConfiguration, error) {
	if err != nil {
		return nil, err
	}
	return &webhookConfiguration{ObjectMeta: object.ObjectMeta, webhooks: kubernetes.FlattenValidatingWebhooks(object.Webhooks)}, nil
}

func (a validatingWebhooks) create(ctx context.Context, conn *k8sclient.Clientset, metadata metav1.ObjectMeta, webhooks []interface{}) (*webhookConfiguration, error) {
	object := &arv1.ValidatingWebhookConfiguration{ObjectMeta: metadata, Webhooks: kubernetes.ExpandValidatingWebhooks(webhooks)}
	return a.result(conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Create(ctx, object, metav1.CreateOptions{}))
}

func (a validatingWebhooks) get(ctx context.Context, conn *k8sclient.Clientset, name string) (*webhookConfiguration, error) {
	return a.result(conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, name, metav1.GetOptions{}))
}

func (a validatingWebhooks) patch(ctx context.Context, conn *k8sclient.Clientset, name string, data []byte) (*webhookConfiguration, error) {
	return a.result(conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Patch(ctx, name, k8stypes.JSONPatchType, data, metav1.PatchOptions{}))
}

func (validatingWebhooks) delete(ctx context.Context, conn *k8sclient.Clientset, name string) error {
	return conn.AdmissionregistrationV1().ValidatingWebhookConfigurations().Delete(ctx, name, metav1.DeleteOptions{})
}
