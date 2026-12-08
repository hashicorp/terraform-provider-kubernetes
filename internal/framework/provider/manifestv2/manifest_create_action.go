// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package manifestv2

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common/await"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var (
	_ action.Action                   = (*ManifestCreateAction)(nil)
	_ action.ActionWithConfigure      = (*ManifestCreateAction)(nil)
	_ action.ActionWithValidateConfig = (*ManifestCreateAction)(nil)
)

const defaultCreateTimeout = 10 * time.Minute

// errNotKnown says that a part of the manifest is not known until apply.
var errNotKnown = errors.New("the manifest is not known yet")

// ManifestCreateAction creates one object of any kind from a manifest, such
// as the request an operator acts on, and can wait for the outcome the object
// reports. It is not idempotent: every invocation creates an object, and the
// action never changes or deletes one.
type ManifestCreateAction struct {
	SDKv2Meta func() any
}

type createModel struct {
	Manifest types.Dynamic `tfsdk:"manifest"`
	YAMLBody types.String  `tfsdk:"yaml_body"`
	Wait     types.Object  `tfsdk:"wait"`
	Failure  types.Object  `tfsdk:"failure"`
	Timeout  types.String  `tfsdk:"timeout"`
}

type createWaitModel struct {
	Ready      types.Bool       `tfsdk:"ready"`
	Fields     types.Map        `tfsdk:"fields"`
	Conditions []conditionModel `tfsdk:"condition"`
}

type createFailureModel struct {
	Fields     types.Map        `tfsdk:"fields"`
	Conditions []conditionModel `tfsdk:"condition"`
}

func NewManifestCreateAction() action.Action {
	return &ManifestCreateAction{}
}

func (a *ManifestCreateAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_manifest_create"
}

func (a *ManifestCreateAction) Configure(_ context.Context, req action.ConfigureRequest, _ *action.ConfigureResponse) {
	if req.ProviderData != nil {
		a.SDKv2Meta = req.ProviderData.(func() any)
	}
}

func (a *ManifestCreateAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	fields := func(description string) schema.MapAttribute {
		return schema.MapAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: description}
	}
	condition := func(description string) schema.ListNestedBlock {
		return schema.ListNestedBlock{
			MarkdownDescription: description,
			NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
				"type":   schema.StringAttribute{Required: true, MarkdownDescription: "The type of the condition."},
				"status": schema.StringAttribute{Optional: true, MarkdownDescription: "The status of the condition. Defaults to `True`."},
			}},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates one Kubernetes object of any kind from its manifest, such as the request object an operator acts on, " +
			"and can wait for the outcome the object reports. Every invocation creates an object. The action never changes or deletes one.",
		Attributes: map[string]schema.Attribute{
			"manifest": schema.DynamicAttribute{
				Optional: true,
				MarkdownDescription: "The object to create, as an object value with `apiVersion`, `kind` and `metadata`. " +
					"Give it `metadata.generateName` rather than `metadata.name` when the action runs more than once. Set either `manifest` or `yaml_body`.",
			},
			"yaml_body": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The object to create, as YAML or JSON text holding one object. Set either `yaml_body` or `manifest`.",
			},
			"timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for the conditions of `wait`, as a duration such as `90s` or `30m`. Defaults to `10m`.",
				Validators:          []validator.String{common.DurationValidator()},
			},
		},
		Blocks: map[string]schema.Block{
			"wait": schema.SingleNestedBlock{
				MarkdownDescription: "What the created object must show before the action succeeds. All of it must hold, and at least one of its arguments must be set. Without this block the action ends when the object is created.",
				Attributes: map[string]schema.Attribute{
					"ready": schema.BoolAttribute{
						Optional: true,
						MarkdownDescription: "Wait until the object is ready by the rules of its kind, such as a Job that completed. " +
							"A kind without such rules and without status conditions counts as ready after 10 seconds, so give `fields` or `condition` for it.",
					},
					"fields": fields("Fields to wait for, as a map of field path to a regular expression the value must match, " +
						"for example `{ \"status.phase\" = \"^completed$\" }`. Use `*` to wait for any value."),
				},
				Blocks: map[string]schema.Block{"condition": condition("An entry of `status.conditions` to wait for.")},
			},
			"failure": schema.SingleNestedBlock{
				MarkdownDescription: "What shows that the object failed. As soon as any of it holds, the action fails without waiting for the timeout. Needs `wait`, and at least one of its arguments.",
				Attributes: map[string]schema.Attribute{
					"fields": fields("Fields that show a failure, as a map of field path to a regular expression, " +
						"for example `{ \"status.phase\" = \"^failed$\" }`. Use `*` for any value."),
				},
				Blocks: map[string]schema.Block{"condition": condition("An entry of `status.conditions` that shows a failure.")},
			},
		},
	}
}

func (a *ManifestCreateAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var config createModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Manifest.IsUnknown() || config.YAMLBody.IsUnknown() {
		return
	}
	var id identity
	obj, err := config.requested()
	switch {
	case err == nil:
		id = identity{APIVersion: obj.GetAPIVersion(), Kind: obj.GetKind()}
	case !errors.Is(err, errNotKnown):
		resp.Diagnostics.AddError("Invalid manifest", err.Error())
		return
	}
	if _, err := config.expectations(ctx, id); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("wait"), "Invalid wait condition", err.Error())
	}
}

func (a *ManifestCreateAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config createModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The arguments are checked again: schema validators and ValidateConfig
	// only see values that are known at plan.
	obj, err := config.requested()
	if err != nil {
		resp.Diagnostics.AddError("Invalid manifest", err.Error())
		return
	}
	timeout, err := common.ActionTimeout(config.Timeout, defaultCreateTimeout)
	if err != nil {
		resp.Diagnostics.AddError("Invalid timeout", err.Error())
		return
	}
	id := identity{APIVersion: obj.GetAPIVersion(), Kind: obj.GetKind(), Namespace: obj.GetNamespace(), Name: obj.GetName()}
	expected, err := config.expectations(ctx, id)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("wait"), "Invalid wait condition", err.Error())
		return
	}
	client, resource, id, err := objectResource(a.SDKv2Meta, id, false)
	if err != nil {
		resp.Diagnostics.AddError("Object not created", err.Error())
		return
	}
	clients, _, diags := common.ResolveSDKv2Meta(a.SDKv2Meta)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	conn, err := clients.MainClientset()
	if err != nil {
		resp.Diagnostics.AddError("Kubernetes client unavailable", err.Error())
		return
	}
	obj.SetNamespace(id.Namespace)

	created, err := common.CreateOnce(ctx, conn.CoreV1().RESTClient(), resource, obj, "terraform-manifest-create")
	switch {
	case apierrors.IsAlreadyExists(err):
		resp.Diagnostics.AddError("Object not created",
			fmt.Sprintf("%s. The action does not take over an object that exists: set `metadata.generateName` in place of `metadata.name` to create a new one each time.", err))
		return
	case common.Uncertain(err):
		resp.Diagnostics.AddError("Creation outcome unknown",
			fmt.Sprintf("%s. The request may have reached the cluster, and it was not sent again. Check whether the object exists before invoking the action again.", strings.TrimRight(err.Error(), ".")))
		return
	case err != nil:
		resp.Diagnostics.AddError("Object not created", err.Error())
		return
	}
	id.Name = created.GetName()
	report := common.ActionProgress(resp)
	report("%s created", id)
	if len(expected) == 0 {
		return
	}

	// The wait follows the object that was created, not whichever object has its name.
	following := []await.Expectation{await.SameObject(created.GetUID())}
	for _, e := range expected {
		following = append(following, e.Reported(func(status string) { report("%s", status) }))
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, err := await.UntilFrom(waitCtx, client, created, following); err != nil {
		detail := fmt.Sprintf("%s was created, but did not reach the state to wait for: %s. The object was left as it is.", id, strings.TrimRight(err.Error(), "."))
		if problems := common.PodProblems(ctx, conn, created); problems != "" {
			detail += "\n\n" + problems
		}
		resp.Diagnostics.AddError("Object not in the expected state", detail)
		return
	}
	report("%s reached the state to wait for", id)
}

// requested returns the object to create, from whichever argument holds it.
// It returns errNotKnown while a part of the manifest is not known.
func (m createModel) requested() (*unstructured.Unstructured, error) {
	fromManifest := !m.Manifest.IsNull() && !m.Manifest.IsUnderlyingValueNull()
	var manifest map[string]any
	switch {
	case fromManifest == !m.YAMLBody.IsNull():
		return nil, errors.New("set exactly one of manifest and yaml_body")
	case !fromManifest:
		decoded, err := decodeYAML(m.YAMLBody.ValueString())
		if err != nil {
			return nil, fmt.Errorf("yaml_body: %w", err)
		}
		manifest = decoded
	default:
		if m.Manifest.IsUnknown() || m.Manifest.IsUnderlyingValueUnknown() {
			return nil, errNotKnown
		}
		if _, isString := m.Manifest.UnderlyingValue().(basetypes.StringValue); isString {
			return nil, errors.New("the manifest is a string: give YAML text in yaml_body")
		}
		value, err := common.ValueToJSON(m.Manifest)
		if err != nil {
			return nil, errNotKnown
		}
		object, isObject := value.(map[string]any)
		if !isObject {
			return nil, errors.New("the manifest must be an object with apiVersion, kind and metadata")
		}
		manifest = object
	}
	obj := &unstructured.Unstructured{Object: manifest}
	switch {
	case obj.GetAPIVersion() == "" || obj.GetKind() == "":
		return nil, errors.New("the manifest must set apiVersion and kind")
	case obj.GetName() == "" && obj.GetGenerateName() == "":
		return nil, errors.New("the manifest must set metadata.generateName or metadata.name")
	}
	return obj, nil
}

// expectations returns what the created object must show: no sign of failure,
// then every condition of the wait block.
func (m createModel) expectations(ctx context.Context, id identity) ([]await.Expectation, error) {
	options := basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true}
	var wait createWaitModel
	if !m.Wait.IsNull() && !m.Wait.IsUnknown() {
		if diags := m.Wait.As(ctx, &wait, options); diags.HasError() {
			return nil, errors.New(diags[0].Detail())
		}
	}
	var failure createFailureModel
	if !m.Failure.IsNull() && !m.Failure.IsUnknown() {
		if diags := m.Failure.As(ctx, &failure, options); diags.HasError() {
			return nil, errors.New(diags[0].Detail())
		}
	}
	expected, err := waitModel{Ready: wait.Ready, Fields: wait.Fields, Conditions: wait.Conditions}.expectations(id)
	if err != nil {
		return nil, err
	}
	failures, err := waitModel{Fields: failure.Fields, Conditions: failure.Conditions}.expectations(id)
	if err != nil {
		return nil, fmt.Errorf("failure: %w", err)
	}
	// A block that is there but asks for nothing would end the action as if
	// it were left out. While a part of a block is not known, that cannot be told.
	if known(m.Wait) && known(m.Failure) {
		switch {
		case !m.Wait.IsNull() && len(expected) == 0:
			return nil, errors.New("the wait block has no condition: set ready, fields or condition")
		case !m.Failure.IsNull() && len(failures) == 0:
			return nil, errors.New("the failure block has no condition: set fields or condition")
		case len(failures) > 0 && len(expected) == 0:
			return nil, errors.New("failure needs a wait block: without one the action ends when the object is created")
		}
	}
	if len(failures) == 0 {
		return expected, nil
	}
	healthy := await.Expectation{Description: "no sign of failure", Met: func(obj *unstructured.Unstructured) (bool, string, error) {
		for _, sign := range failures {
			if met, seen, _ := sign.Met(obj); met {
				return false, seen, fmt.Errorf("the object reports a failure: %s", seen)
			}
		}
		return true, "", nil
	}}
	return append([]await.Expectation{healthy}, expected...), nil
}

// known reports a block whose arguments are all known.
func known(block types.Object) bool {
	_, err := common.ValueToJSON(block)
	return err == nil
}
