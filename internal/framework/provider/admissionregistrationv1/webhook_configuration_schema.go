// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package admissionregistrationv1

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/common"
	arv1 "k8s.io/api/admissionregistration/v1"
)

func webhookConfigurationSchema(kind *webhookConfigurationKind) schema.Schema {
	return schema.Schema{
		Version:             1,
		MarkdownDescription: kind.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The ID of this resource.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"metadata": common.WithEmptyMetadataCompatibility(common.MetadataSchema(kind.object, true)),
			"webhook":  webhooksBlock(kind),
		},
	}
}

func webhooksBlock(kind *webhookConfigurationKind) schema.ListNestedBlock {
	doc := kind.webhookDocs
	clientDoc := arv1.WebhookClientConfig{}.SwaggerDoc()
	serviceDoc := arv1.ServiceReference{}.SwaggerDoc()
	ruleDoc := arv1.Rule{}.SwaggerDoc()

	selector := func(description string) schema.ListNestedBlock {
		return webhookBlock(description, false, 1, schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"match_labels": schema.MapAttribute{
					Description:   common.LabelSelectorMatchLabelsDescription,
					Optional:      true,
					Computed:      true,
					ElementType:   types.StringType,
					Default:       mapdefault.StaticValue(types.MapNull(types.StringType)),
					PlanModifiers: []planmodifier.Map{common.EmptyMapCompatibility{}},
					// A null entry would reach Kubernetes as an empty label value.
					Validators: []validator.Map{mapvalidator.NoNullValues()},
				},
			},
			Blocks: map[string]schema.Block{
				"match_expressions": webhookBlock(common.LabelSelectorMatchExpressionsDescription, false, 0, schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"key":      webhookString(common.LabelSelectorKeyDescription, ""),
						"operator": webhookString(common.LabelSelectorOperatorDescription, ""),
						"values": schema.SetAttribute{
							Description:   common.LabelSelectorValuesDescription,
							Optional:      true,
							Computed:      true,
							ElementType:   types.StringType,
							Default:       setdefault.StaticValue(types.SetNull(types.StringType)),
							PlanModifiers: []planmodifier.Set{common.EmptySetCompatibility{}},
							Validators:    []validator.Set{setvalidator.NoNullValues()},
						},
					},
				}),
			},
		})
	}
	ruleList := func(description string, validators ...validator.List) schema.ListAttribute {
		return schema.ListAttribute{
			Description: description,
			Required:    true,
			ElementType: types.StringType,
			Validators:  append([]validator.List{listvalidator.SizeAtLeast(1), listvalidator.NoNullValues()}, validators...),
		}
	}

	webhook := schema.NestedBlockObject{
		Attributes: map[string]schema.Attribute{
			"admission_review_versions": schema.ListAttribute{
				Description: doc["admissionReviewVersions"],
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.List{listvalidator.NoNullValues()},
			},
			"failure_policy": webhookString(doc["failurePolicy"], string(arv1.Fail),
				stringvalidator.OneOf(string(arv1.Fail), string(arv1.Ignore))),
			"match_policy": webhookString(doc["matchPolicy"], string(arv1.Equivalent),
				stringvalidator.OneOf(string(arv1.Equivalent), string(arv1.Exact))),
			"name": schema.StringAttribute{Description: doc["name"], Required: true},
			// Kubernetes requires side effects, so the empty default is only
			// ever sent to be rejected.
			"side_effects": webhookString(doc["sideEffects"], "", stringvalidator.OneOf(
				string(arv1.SideEffectClassUnknown), string(arv1.SideEffectClassNone),
				string(arv1.SideEffectClassSome), string(arv1.SideEffectClassNoneOnDryRun))),
			"timeout_seconds": schema.Int64Attribute{
				Description: doc["timeoutSeconds"],
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(10),
				Validators:  []validator.Int64{int64validator.Between(1, 30)},
			},
		},
		Blocks: map[string]schema.Block{
			"client_config": webhookBlock(doc["clientConfig"], true, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"ca_bundle": webhookString(clientDoc["caBundle"], ""),
					"url":       webhookString(clientDoc["url"], "", webhookURLValidator{}),
				},
				Blocks: map[string]schema.Block{
					"service": webhookBlock(clientDoc["service"], false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      schema.StringAttribute{Description: serviceDoc["name"], Required: true},
							"namespace": schema.StringAttribute{Description: serviceDoc["namespace"], Required: true},
							"path":      webhookString(serviceDoc["path"], ""),
							"port": schema.Int64Attribute{
								Description: serviceDoc["port"],
								Optional:    true,
								Computed:    true,
								Default:     int64default.StaticInt64(443),
							},
						},
					}),
				},
			}),
			"namespace_selector": selector(doc["namespaceSelector"]),
			"object_selector":    selector(doc["objectSelector"]),
			"rule": webhookBlock(doc["rules"], false, 0, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"api_groups":   ruleList(ruleDoc["apiGroups"]),
					"api_versions": ruleList(ruleDoc["apiVersions"]),
					"operations": ruleList(arv1.RuleWithOperations{}.SwaggerDoc()["operations"], listvalidator.ValueStringsAre(stringvalidator.OneOf(
						string(arv1.OperationAll), string(arv1.Create), string(arv1.Update), string(arv1.Delete), string(arv1.Connect)))),
					"resources": ruleList(ruleDoc["resources"]),
					"scope":     webhookString(ruleDoc["scope"], string(arv1.AllScopes)),
				},
			}),
		},
	}
	if kind.mutating {
		webhook.Attributes["reinvocation_policy"] = webhookString(doc["reinvocationPolicy"], string(arv1.NeverReinvocationPolicy),
			stringvalidator.OneOf(string(arv1.NeverReinvocationPolicy), string(arv1.IfNeededReinvocationPolicy)))
	}
	return webhookBlock(kind.docs["webhooks"], true, 0, webhook)
}

// webhookString is an optional string that holds fallback when omitted.
func webhookString(description, fallback string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Description: description,
		Optional:    true,
		Computed:    true,
		Default:     stringdefault.StaticString(fallback),
		Validators:  validators,
	}
}

// A maximum of zero means unbounded. Include cardinality in the description
// because block validators alone do not expose it in the generated docs.
func webhookBlock(description string, required bool, maximum int, object schema.NestedBlockObject) schema.ListNestedBlock {
	block := schema.ListNestedBlock{NestedObject: object}
	hint := ""
	if required {
		block.Validators = append(block.Validators, listvalidator.IsRequired(), listvalidator.SizeAtLeast(1))
		hint = "At least 1 item(s) are required."
	}
	if maximum > 0 {
		block.Validators = append(block.Validators, listvalidator.SizeAtMost(maximum))
		hint = fmt.Sprintf("At most %d item(s) are allowed.", maximum)
		if required && maximum == 1 {
			hint = "Exactly 1 item(s) are allowed."
		}
	}
	if hint != "" && description != "" && !strings.HasSuffix(description, ".") {
		description += "."
	}
	block.Description = strings.TrimSpace(description + " " + hint)
	return block
}

// webhookURLValidator makes the checks Kubernetes makes on a webhook URL.
type webhookURLValidator struct{}

func (webhookURLValidator) Description(context.Context) string {
	return "must be an https URL with a host and without user info, query parameters or a fragment"
}

func (v webhookURLValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (webhookURLValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, problem := range webhookURLProblems(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid webhook URL", problem)
	}
}

func webhookURLProblems(value string) []string {
	u, err := url.Parse(value)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	if u.Scheme != "https" {
		problems = append(problems, "url: scheme must be https")
	}
	if u.Host == "" {
		problems = append(problems, "url: host must be provided")
	}
	if u.User != nil {
		problems = append(problems, "url: user info is not permitted")
	}
	if u.Fragment != "" || u.RawQuery != "" {
		problems = append(problems, "url: fragments and query parameters are not permitted")
	}
	return problems
}
