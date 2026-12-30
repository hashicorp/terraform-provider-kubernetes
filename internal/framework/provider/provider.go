// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/admissionregistrationv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/appsv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/authenticationv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/autoscalingv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/autoscalingv2"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/batchv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/certificatesv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/corev1"
	pfunctions "github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/functions"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/gatewaynetworkingv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/manifestv2"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/networkingv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/policyv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/rbacv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/resourcev1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/schedulingv1"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider/storagev1"
)

// Ensure KubernetesProvider satisfies various provider interfaces.
var (
	_ provider.Provider                       = &KubernetesProvider{}
	_ provider.ProviderWithFunctions          = &KubernetesProvider{}
	_ provider.ProviderWithEphemeralResources = &KubernetesProvider{}
	_ provider.ProviderWithActions            = &KubernetesProvider{}
)

// KubernetesProvider defines the provider implementation.
type KubernetesProvider struct {
	// version is set to the provider version on release, "dev" when the
	// provider is built and ran locally, and "test" when running acceptance
	// testing.
	version string

	// Resolve shared clients lazily because the mux configures its servers independently.
	SDKv2Meta func() any
}

// KubernetesProviderModel describes the provider data model.
type KubernetesProviderModel struct {
	Host     types.String `tfsdk:"host"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	Insecure types.Bool   `tfsdk:"insecure"`

	TLSServerName        types.String `tfsdk:"tls_server_name"`
	ClientCertificate    types.String `tfsdk:"client_certificate"`
	ClientKey            types.String `tfsdk:"client_key"`
	ClusterCACertificate types.String `tfsdk:"cluster_ca_certificate"`

	ConfigPaths []types.String `tfsdk:"config_paths"`
	ConfigPath  types.String   `tfsdk:"config_path"`

	ConfigContext         types.String `tfsdk:"config_context"`
	ConfigContextAuthInfo types.String `tfsdk:"config_context_auth_info"`
	ConfigContextCluster  types.String `tfsdk:"config_context_cluster"`

	Token types.String `tfsdk:"token"`

	ProxyURL types.String `tfsdk:"proxy_url"`

	IgnoreAnnotations types.List `tfsdk:"ignore_annotations"`
	IgnoreLabels      types.List `tfsdk:"ignore_labels"`

	Exec []struct {
		APIVersion types.String            `tfsdk:"api_version"`
		Command    types.String            `tfsdk:"command"`
		Env        map[string]types.String `tfsdk:"env"`
		Args       []types.String          `tfsdk:"args"`
	} `tfsdk:"exec"`

	Experiments []struct {
		ManifestResource types.Bool `tfsdk:"manifest_resource"`
	} `tfsdk:"experiments"`
}

func (p *KubernetesProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "kubernetes"
	resp.Version = p.version
}

func (p *KubernetesProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				Description: "The hostname (in form of URI) of Kubernetes master.",
				Optional:    true,
			},
			"username": schema.StringAttribute{
				Description: "The username to use for HTTP basic authentication when accessing the Kubernetes master endpoint.",
				Optional:    true,
			},
			"password": schema.StringAttribute{
				Description: "The password to use for HTTP basic authentication when accessing the Kubernetes master endpoint.",
				Optional:    true,
			},
			"insecure": schema.BoolAttribute{
				Description: "Whether server should be accessed without verifying the TLS certificate.",
				Optional:    true,
			},
			"tls_server_name": schema.StringAttribute{
				Description: "Server name passed to the server for SNI and is used in the client to check server certificates against.",
				Optional:    true,
			},
			"client_certificate": schema.StringAttribute{
				Description: "PEM-encoded client certificate for TLS authentication.",
				Optional:    true,
			},
			"client_key": schema.StringAttribute{
				Description: "PEM-encoded client certificate key for TLS authentication.",
				Optional:    true,
			},
			"cluster_ca_certificate": schema.StringAttribute{
				Description: "PEM-encoded root certificates bundle for TLS authentication.",
				Optional:    true,
			},
			"config_paths": schema.ListAttribute{
				ElementType: types.StringType,
				Description: "A list of paths to kube config files. Can be set with KUBE_CONFIG_PATHS environment variable.",
				Optional:    true,
			},
			"config_path": schema.StringAttribute{
				Description: "Path to the kube config file. Can be set with KUBE_CONFIG_PATH.",
				Optional:    true,
			},
			"config_context": schema.StringAttribute{
				Description: "",
				Optional:    true,
			},
			"config_context_auth_info": schema.StringAttribute{
				Description: "",
				Optional:    true,
			},
			"config_context_cluster": schema.StringAttribute{
				Description: "",
				Optional:    true,
			},
			"token": schema.StringAttribute{
				Description: "Token to authenticate an service account",
				Optional:    true,
			},
			"proxy_url": schema.StringAttribute{
				Description: "URL to the proxy to be used for all API requests",
				Optional:    true,
			},
			"ignore_annotations": schema.ListAttribute{
				ElementType: types.StringType,
				Description: "List of Kubernetes metadata annotations to ignore across all resources handled by this provider for situations where external systems are managing certain resource annotations. Each item is a regular expression.",
				Optional:    true,
			},
			"ignore_labels": schema.ListAttribute{
				ElementType: types.StringType,
				Description: "List of Kubernetes metadata labels to ignore across all resources handled by this provider for situations where external systems are managing certain resource labels. Each item is a regular expression.",
				Optional:    true,
			},
		},
		Blocks: map[string]schema.Block{
			"exec": schema.ListNestedBlock{
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"api_version": schema.StringAttribute{
							Required: true,
						},
						"command": schema.StringAttribute{
							Required: true,
						},
						"env": schema.MapAttribute{
							ElementType: types.StringType,
							Optional:    true,
						},
						"args": schema.ListAttribute{
							ElementType: types.StringType,
							Optional:    true,
						},
					},
				},
			},
			"experiments": schema.ListNestedBlock{
				Description: "Enable and disable experimental features.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"manifest_resource": schema.BoolAttribute{
							Description:        "Enable the `kubernetes_manifest` resource.",
							Optional:           true,
							DeprecationMessage: "The kubernetes_manifest resource is now permanently enabled and no longer considered an experiment. This flag has no effect and will be removed in the near future.",
						},
					},
				},
			},
		},
	}
}

func (p *KubernetesProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		admissionregistrationv1.NewMutatingWebhookConfigurationV1,
		admissionregistrationv1.NewValidatingAdmissionPolicy,
		admissionregistrationv1.NewValidatingAdmissionPolicyBinding,
		admissionregistrationv1.NewValidatingWebhookConfigurationV1,
		rbacv1.NewClusterRoleV1,
		autoscalingv1.NewHorizontalPodAutoscalerV1,
		autoscalingv2.NewHorizontalPodAutoscalerV2,
		appsv1.NewDeploymentV1,
		appsv1.NewDaemonSetV1,
		appsv1.NewStatefulSetV1,
		batchv1.NewJobV1,
		batchv1.NewCronJobV1,
		corev1.NewConfigMapV1,
		corev1.NewConfigMapV1Data,
		corev1.NewDefaultServiceAccountV1,
		corev1.NewLimitRangeV1,
		corev1.NewNamespaceV1,
		corev1.NewPersistentVolumeClaimV1,
		corev1.NewPersistentVolumeV1,
		corev1.NewPodV1,
		corev1.NewResourceQuotaV1,
		corev1.NewSecretV1Data,
		corev1.NewServiceAccountV1,
		corev1.NewServiceV1,
		manifestv2.NewManifestPatch,
		manifestv2.NewManifestV2,
		networkingv1.NewIngressV1,
		networkingv1.NewIngressClassV1,
		networkingv1.NewNetworkPolicyV1,
		policyv1.NewPodDisruptionBudgetV1,
		rbacv1.NewClusterRoleBindingV1,
		rbacv1.NewRoleBindingV1,
		storagev1.NewStorageClassV1,
		rbacv1.NewRoleV1,
		resourcev1.NewDeviceClass,
		resourcev1.NewResourceClaim,
		resourcev1.NewResourceClaimTemplate,
		gatewaynetworkingv1.NewGatewayClass,
		gatewaynetworkingv1.NewReferenceGrant,
		gatewaynetworkingv1.NewGateway,
		gatewaynetworkingv1.NewGRPCRoute,
		gatewaynetworkingv1.NewListenerSet,
		gatewaynetworkingv1.NewHTTPRoute,
		gatewaynetworkingv1.NewTLSRoute,
		gatewaynetworkingv1.NewBackendTLSPolicy,
		gatewaynetworkingv1.NewTCPRoute,
		gatewaynetworkingv1.NewUDPRoute,
		storagev1.NewVolumeAttributesClassV1,
		schedulingv1.NewPriorityClassV1,
	}
}

func (p *KubernetesProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		corev1.NewAllNamespacesDataSource,
		corev1.NewNamespaceV1DataSource,
		gatewaynetworkingv1.NewGatewayClassDataSource,
		gatewaynetworkingv1.NewReferenceGrantDataSource,
		gatewaynetworkingv1.NewGatewayDataSource,
		gatewaynetworkingv1.NewGRPCRouteDataSource,
		gatewaynetworkingv1.NewListenerSetDataSource,
		gatewaynetworkingv1.NewHTTPRouteDataSource,
		gatewaynetworkingv1.NewTLSRouteDataSource,
		gatewaynetworkingv1.NewBackendTLSPolicyDataSource,
		gatewaynetworkingv1.NewTCPRouteDataSource,
		gatewaynetworkingv1.NewUDPRouteDataSource,
	}
}

func (p *KubernetesProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		authenticationv1.NewTokenRequestEphemeralResource,
		certificatesv1.NewCertificateSigningRequestEphemeralResource,
		corev1.NewSecretV1EphemeralResource,
	}
}

func (p *KubernetesProvider) Actions(ctx context.Context) []func() action.Action {
	return []func() action.Action{
		appsv1.NewRolloutRestartAction,
		batchv1.NewJobRunAction,
		corev1.NewNodeCordonAction,
		corev1.NewNodeDrainAction,
		corev1.NewNodeUncordonAction,
		manifestv2.NewManifestCreateAction,
	}
}

func (p *KubernetesProvider) Functions(ctx context.Context) []func() function.Function {
	return []func() function.Function{
		pfunctions.NewManifestDecodeFunction,
		pfunctions.NewManifestDecodeMapFunction,
		pfunctions.NewManifestDecodeMultiFunction,
		pfunctions.NewManifestEncodeFunction,
	}
}

func New(version string, sdkv2Meta func() any) provider.Provider {
	return &KubernetesProvider{
		version:   version,
		SDKv2Meta: sdkv2Meta,
	}
}
