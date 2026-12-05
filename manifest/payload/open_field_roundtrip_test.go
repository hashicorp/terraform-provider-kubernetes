// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package payload_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/morph"
	"github.com/hashicorp/terraform-provider-kubernetes/manifest/payload"
)

// TestOpenFieldPlanApplyRoundTrip covers the "open" (schemaless) CRD fields
// reported in https://github.com/hashicorp/terraform-provider-kubernetes/issues/3026.
//
// Such fields translate to tftypes.DynamicPseudoType, and plan and apply must
// agree on the concrete type they produce at every dynamic position:
//
//   - plan runs the configuration value through morph.ValueToType
//   - apply decodes the API server's JSON response through payload.ToTFValue
//
// If the two disagree, Terraform rejects the apply with "Provider produced
// inconsistent result after apply" and taints the resource, which for a
// Karpenter EC2NodeClass means replacing a resource that manages live nodes.
func TestOpenFieldPlanApplyRoundTrip(t *testing.T) {
	stringMap := tftypes.Map{ElementType: tftypes.String}
	openMap := tftypes.Map{ElementType: tftypes.DynamicPseudoType}

	samples := map[string]struct {
		// SchemaType is the type the OpenAPI translation produces for the attribute.
		SchemaType tftypes.Type
		// Config is the value Terraform hands the provider during plan.
		Config tftypes.Value
		// APIResponse is the payload the API server returns during apply.
		APIResponse interface{}
	}{
		// Karpenter 1.15 EC2NodeClass spec.kubelet written as nested objects,
		// where the sub-keys have different shapes.
		"open map with heterogeneous nested objects": {
			SchemaType: openMap,
			Config: tftypes.NewValue(
				tftypes.Object{AttributeTypes: map[string]tftypes.Type{
					"systemReserved": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
						"cpu":    tftypes.String,
						"memory": tftypes.String,
					}},
					"evictionHard": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
						"memory.available": tftypes.String,
						"nodefs.available": tftypes.String,
					}},
				}},
				map[string]tftypes.Value{
					"systemReserved": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"cpu":    tftypes.String,
							"memory": tftypes.String,
						}},
						map[string]tftypes.Value{
							"cpu":    tftypes.NewValue(tftypes.String, "400m"),
							"memory": tftypes.NewValue(tftypes.String, "0.5Gi"),
						}),
					"evictionHard": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"memory.available": tftypes.String,
							"nodefs.available": tftypes.String,
						}},
						map[string]tftypes.Value{
							"memory.available": tftypes.NewValue(tftypes.String, "0.5Gi"),
							"nodefs.available": tftypes.NewValue(tftypes.String, "10%"),
						}),
				}),
			APIResponse: map[string]interface{}{
				"systemReserved": map[string]interface{}{"cpu": "400m", "memory": "0.5Gi"},
				"evictionHard":   map[string]interface{}{"memory.available": "0.5Gi", "nodefs.available": "10%"},
			},
		},

		// The configuration from the issue, which wraps every sub-key in
		// tomap() so the config type is Map[Map[String]] while the API
		// response decodes to objects.
		"open map populated with tomap() values": {
			SchemaType: openMap,
			Config: tftypes.NewValue(
				tftypes.Map{ElementType: stringMap},
				map[string]tftypes.Value{
					"systemReserved": tftypes.NewValue(stringMap, map[string]tftypes.Value{
						"cpu":    tftypes.NewValue(tftypes.String, "400m"),
						"memory": tftypes.NewValue(tftypes.String, "0.5Gi"),
					}),
					"evictionHard": tftypes.NewValue(stringMap, map[string]tftypes.Value{
						"memory.available": tftypes.NewValue(tftypes.String, "0.5Gi"),
						"nodefs.available": tftypes.NewValue(tftypes.String, "10%"),
					}),
				}),
			APIResponse: map[string]interface{}{
				"systemReserved": map[string]interface{}{"cpu": "400m", "memory": "0.5Gi"},
				"evictionHard":   map[string]interface{}{"memory.available": "0.5Gi", "nodefs.available": "10%"},
			},
		},

		// tomap() values that all share the same shape fail the same way,
		// because the mismatch is Map versus Object, not the element shapes.
		"open map populated with uniformly shaped tomap() values": {
			SchemaType: openMap,
			Config: tftypes.NewValue(
				tftypes.Map{ElementType: stringMap},
				map[string]tftypes.Value{
					"systemReserved": tftypes.NewValue(stringMap, map[string]tftypes.Value{
						"cpu": tftypes.NewValue(tftypes.String, "400m"),
					}),
					"kubeReserved": tftypes.NewValue(stringMap, map[string]tftypes.Value{
						"cpu": tftypes.NewValue(tftypes.String, "300m"),
					}),
				}),
			APIResponse: map[string]interface{}{
				"systemReserved": map[string]interface{}{"cpu": "400m"},
				"kubeReserved":   map[string]interface{}{"cpu": "300m"},
			},
		},

		// Karpenter's kubelet block also mixes nested objects with scalars
		// such as maxPods and cpuCFSQuota.
		"open map mixing nested objects and scalars": {
			SchemaType: openMap,
			Config: tftypes.NewValue(
				tftypes.Object{AttributeTypes: map[string]tftypes.Type{
					"systemReserved": tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
					"maxPods":        tftypes.Number,
					"cpuCFSQuota":    tftypes.Bool,
				}},
				map[string]tftypes.Value{
					"systemReserved": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
						map[string]tftypes.Value{"cpu": tftypes.NewValue(tftypes.String, "400m")}),
					"maxPods":     tftypes.NewValue(tftypes.Number, 110),
					"cpuCFSQuota": tftypes.NewValue(tftypes.Bool, true),
				}),
			APIResponse: map[string]interface{}{
				"systemReserved": map[string]interface{}{"cpu": "400m"},
				"maxPods":        int64(110),
				"cpuCFSQuota":    true,
			},
		},

		// A CRD declaring additionalProperties whose values are themselves
		// open translates to Map[Map[DynamicPseudoType]]. The innermost
		// values can still differ in shape.
		"nested open map with heterogeneous values": {
			SchemaType: tftypes.Map{ElementType: openMap},
			Config: tftypes.NewValue(
				tftypes.Object{AttributeTypes: map[string]tftypes.Type{
					"sizes": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
						"small": tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
						"large": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"cpu":   tftypes.String,
							"burst": tftypes.Bool,
						}},
					}},
				}},
				map[string]tftypes.Value{
					"sizes": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"small": tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
							"large": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
								"cpu":   tftypes.String,
								"burst": tftypes.Bool,
							}},
						}},
						map[string]tftypes.Value{
							"small": tftypes.NewValue(
								tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
								map[string]tftypes.Value{"cpu": tftypes.NewValue(tftypes.String, "1")}),
							"large": tftypes.NewValue(
								tftypes.Object{AttributeTypes: map[string]tftypes.Type{
									"cpu":   tftypes.String,
									"burst": tftypes.Bool,
								}},
								map[string]tftypes.Value{
									"cpu":   tftypes.NewValue(tftypes.String, "4"),
									"burst": tftypes.NewValue(tftypes.Bool, true),
								}),
						}),
				}),
			APIResponse: map[string]interface{}{
				"sizes": map[string]interface{}{
					"small": map[string]interface{}{"cpu": "1"},
					"large": map[string]interface{}{"cpu": "4", "burst": true},
				},
			},
		},

		// A nested open map whose outer keys hold differently-shaped values
		// (one an object, one a list) reaches the apply-side conflict check
		// with a declared element type of Map[DynamicPseudoType] rather than
		// DynamicPseudoType itself.
		"nested open map with differently-shaped outer values": {
			SchemaType: tftypes.Map{ElementType: openMap},
			Config: tftypes.NewValue(
				tftypes.Object{AttributeTypes: map[string]tftypes.Type{
					"sizes": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
						"small": tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
					}},
					"other": tftypes.Object{AttributeTypes: map[string]tftypes.Type{
						"x": tftypes.List{ElementType: tftypes.String},
					}},
				}},
				map[string]tftypes.Value{
					"sizes": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"small": tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
						}},
						map[string]tftypes.Value{
							"small": tftypes.NewValue(
								tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cpu": tftypes.String}},
								map[string]tftypes.Value{"cpu": tftypes.NewValue(tftypes.String, "1")}),
						}),
					"other": tftypes.NewValue(
						tftypes.Object{AttributeTypes: map[string]tftypes.Type{
							"x": tftypes.List{ElementType: tftypes.String},
						}},
						map[string]tftypes.Value{
							"x": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{
								tftypes.NewValue(tftypes.String, "a"),
							}),
						}),
				}),
			APIResponse: map[string]interface{}{
				"sizes": map[string]interface{}{"small": map[string]interface{}{"cpu": "1"}},
				"other": map[string]interface{}{"x": []interface{}{"a"}},
			},
		},

		// Lists under an open field are decoded as tuples during apply, so
		// plan has to produce a tuple for tolist()/list literals too.
		"open field populated with a list": {
			SchemaType: tftypes.Object{AttributeTypes: map[string]tftypes.Type{
				"items": tftypes.DynamicPseudoType,
			}},
			Config: tftypes.NewValue(
				tftypes.Object{AttributeTypes: map[string]tftypes.Type{
					"items": tftypes.List{ElementType: tftypes.String},
				}},
				map[string]tftypes.Value{
					"items": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{
						tftypes.NewValue(tftypes.String, "a"),
						tftypes.NewValue(tftypes.String, "b"),
					}),
				}),
			APIResponse: map[string]interface{}{"items": []interface{}{"a", "b"}},
		},
	}

	for n, s := range samples {
		t.Run(n, func(t *testing.T) {
			planned, diags := morph.ValueToType(s.Config, s.SchemaType, tftypes.NewAttributePath())
			for _, d := range diags {
				if d.Severity == tfprotov5.DiagnosticSeverityError {
					t.Fatalf("plan conversion failed: %s: %s", d.Summary, d.Detail)
				}
			}

			applied, err := payload.ToTFValue(s.APIResponse, s.SchemaType, map[string]string{}, tftypes.NewAttributePath())
			if err != nil {
				t.Fatalf("apply conversion failed: %s", err)
			}

			if !planned.Type().Equal(applied.Type()) {
				t.Fatalf("planned and applied types differ, which Terraform reports as an inconsistent result after apply\n\tPlanned:\t%s\n\tApplied:\t%s",
					planned.Type(), applied.Type())
			}
		})
	}
}
