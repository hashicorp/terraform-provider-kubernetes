## 4.0.0-beta1 (Dec 03, 2026)

BREAKING CHANGES:

* **Back up state before upgrading to 4.0.** All 14 managed resources listed in the [v4 upgrade guide](docs/guides/v4-upgrade-guide.md#who-is-affected) write a newer state schema, including Services, PersistentVolumes, and PersistentVolumeClaims. Once 4.0 saves any of those instances, rolling back to 3.x requires restoring the pre-upgrade state backup; pinning 3.x alone is not enough. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Migrate to the Terraform Plugin Framework. Container and init container `resources`, Deployment and DaemonSet `strategy` and its `rolling_update`, StatefulSet `persistent_volume_claim_retention_policy` and Job and CronJob `selector` change from blocks to object arguments, for example `resources = { ... }`, so references and `ignore_changes` paths drop their `[0]`. Pod spec `image_pull_secrets` and `readiness_gate` and Job and CronJob `selector.match_expressions` become lists of objects. See the v4 upgrade guide. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2`: An omitted `behavior` is no longer sent as an empty object, and an omitted `stabilization_window_seconds` is no longer sent as `0`, so Kubernetes applies its own defaults. New autoscalers without `stabilization_window_seconds` use a 300 second scale-down window instead of 0. Existing autoscalers keep their current values. [[GH-3050](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3050)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2`: `spec.metric` and `spec.behavior` change from blocks to arguments, for example `metric = [{ ... }]` and `behavior = { ... }`. Inside them, the metric sources, `target`, `described_object`, the metric identifier, `selector`, `scale_up` and `scale_down` become objects; `policy` and `match_expressions` become lists of objects. Drop `[0]` from references and `ignore_changes` paths only where a block became a single object. [[GH-3050](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3050)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2beta2`: Removed. Use `kubernetes_horizontal_pod_autoscaler_v2` and update any `metric` and `behavior` blocks to the v4 argument syntax. With Terraform 1.8 or later, include a `moved` block from the removed type to keep the existing autoscaler. [[GH-3042](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3042)]
* `resource/kubernetes_ingress_v1`, `resource/kubernetes_ingress_class_v1`, `resource/kubernetes_network_policy_v1`: Selected singleton backends, HTTP rules, parameters, selectors, and IP blocks now use object arguments (`field = { ... }`) instead of blocks. Ingress HTTP paths and selector match expressions remain repeated values and now use list-of-object arguments. Update only the converted object indexes in references and lifecycle paths. Metadata/spec and other repeated blocks retain their syntax. IngressClass state containing multiple historical parameters blocks is rejected; consolidate to the one active parameters object and refresh with the previous provider before upgrading. Follow each resource's migration guide and preserve absent versus empty selectors. [[GH-2994](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2994)]
* `resource/kubernetes_persistent_volume_v1`, `resource/kubernetes_persistent_volume_claim_v1`: Null entries in `metadata.labels` or `metadata.annotations` are now rejected. Remove those entries or supply a string value. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_persistent_volume_v1`: `spec.claim_ref` changes from a block to an object argument, `claim_ref = { ... }`, so references and `ignore_changes` paths drop its `[0]`. `spec` accepts exactly one block. See the resource's upgrade section. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_pod_disruption_budget_v1`: Change `spec.selector` to a required object (`selector = { ... }`) and `match_expressions` to a list of objects. Remove the selector's `[0]` from references and lifecycle paths. See the resource upgrade guide for module, conditional and Terraform JSON examples. [[GH-2995](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2995)]
* `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`: Review replacement plans before applying. Changing a Pod spec replaces the Pod, except when setting or lowering `active_deadline_seconds`, which updates it in place. Changing a Job's Pod template or `pod_failure_policy` replaces the Job. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_service_v1`: `session_affinity_config` and its nested `client_ip` now use object assignment syntax instead of blocks. Remove the two affinity `[0]` indexes from references and lifecycle paths. API-allocation markers (`node_port = 0` when allocation is enabled, empty/zero `target_port`, and empty `cluster_ips`/`ip_families` for non-ExternalName Services) are rejected; omit these arguments or use `null` instead. [[GH-2992](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2992)]

FEATURES:

* New action: `kubernetes_job_run`. Runs a Job once, from the job template of a CronJob or from a manifest, and waits for it to complete. [[GH-3064](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3064)]
* New action: `kubernetes_manifest_create`. Creates one object of any kind from its manifest, such as the request object an operator acts on, and can wait for the outcome the object reports. [[GH-3064](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3064)]
* New action: `kubernetes_rollout_restart`. Restarts the pods of a Deployment, StatefulSet or DaemonSet as `kubectl rollout restart` does and waits for the rollout, for example when a ConfigMap or Secret they read changes. Actions need Terraform 1.14 or later. [[GH-3064](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3064)]
* New actions: `kubernetes_node_cordon`, `kubernetes_node_drain` and `kubernetes_node_uncordon`, for one node or the nodes a label selector matches. Cordon makes the nodes unschedulable, drain also evicts their pods as `kubectl drain` does, and uncordon makes them schedulable again. [[GH-3064](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3064)]
* New ephemeral resource: `kubernetes_secret_v1`. Reads a Secret without storing its values in the Terraform plan or state. [[GH-3054](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3054)]
* New function: `manifest_decode_map`. Decodes multi-document YAML into a map keyed by `Kind[.group]/[namespace/]name`, a stable `for_each` key for one resource instance per object. [[GH-3054](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3054)]
* New resource: `kubernetes_manifest_patch`. Applies fields of an object that something else creates and manages, such as a cluster add-on or an operator, with server-side apply under its own field manager, and keeps them set. It never creates or deletes the object: destroying it gives up the fields, or removes them with `destroy_behavior = "remove_fields"`. [[GH-3058](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3058)]
* New resource: `kubernetes_manifest_v2`, the successor of `kubernetes_manifest`. It uses server-side apply for HCL or YAML manifests. Planning a new object does not require its kind to exist: a CustomResourceDefinition and its custom resources can be created in one apply when the custom resources depend on the definition. Terraform 1.8+ supports `moved` blocks from `kubernetes_manifest` or from another provider's `kubectl_manifest`. [[GH-3054](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3054)]
* `kubernetes_gateway_class_v1`: Add a new data source for reading a Gateway API v1 GatewayClass. [[GH-3051](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3051)]
* `kubernetes_gateway_v1`: Add a new data source for reading a Gateway API v1 Gateway. [[GH-3065](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3065)]
* `kubernetes_http_route_v1`: Add a new data source for reading a Gateway API v1 HTTPRoute. [[GH-3065](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3065)]
* `kubernetes_reference_grant_v1`: Add a new data source for reading a Gateway API v1 ReferenceGrant. [[GH-3066](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3066)]
* `kubernetes_gateway_class_v1`: Add a new resource for managing a Gateway API v1 GatewayClass. [[GH-3051](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3051)]
* `kubernetes_gateway_v1`: Add a new resource for managing a Gateway API v1 Gateway. [[GH-3065](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3065)]
* `kubernetes_http_route_v1`: Add a new resource for managing a Gateway API v1 HTTPRoute. [[GH-3065](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3065)]
* `kubernetes_reference_grant_v1`: Add a new resource for managing a Gateway API v1 ReferenceGrant. [[GH-3066](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3066)]

ENHANCEMENTS:

* Workload Pod specs: Add Linux user namespaces (`host_users`), `proc_mount`, AppArmor profiles, Windows security options, and supplemental group and SELinux policies. `proc_mount = "Unmasked"` requires `host_users = false` and a cluster that supports it. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* Workload Pod specs: Add Pod-level `resources`, Dynamic Resource Allocation claims (`resource_claims` and container `resources.claims`), container `resize_policy`, `restart_policy_rules`, and `OnFailure` and `Never` restart policies on supported clusters. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* Workload Pod specs: Add `set_hostname_as_fqdn`, `hostname_override`, affinity label keys, probe termination grace periods, lifecycle sleep, TCP probe host, and `env.value_from.file_key_ref`. See the [Pod feature guide](docs/guides/v4-upgrade-guide.md#additional-pod-spec-features) for Kubernetes version requirements. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* Workload Pod specs: Mount OCI images with `volume.image`, project `cluster_trust_bundle` and `pod_certificate` sources, and set recursive read-only mounts or `volume_attributes_class_name` in ephemeral volume claim templates. Availability depends on cluster and node support. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_ingress_v1`, `resource/kubernetes_ingress_class_v1`, `resource/kubernetes_network_policy_v1`: Existing versioned resources upgrade at the same address without re-import. Terraform 1.8+ also supports `moved` blocks from `kubernetes_ingress_class` and `kubernetes_network_policy` to their `_v1` types. The v1beta1 `kubernetes_ingress` type cannot move to `kubernetes_ingress_v1` this way. [[GH-2994](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2994)]
* `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Add Job `suspend`, `success_policy`, `pod_replacement_policy`, and `managed_by`. A suspended standalone Job skips waiting for completion. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_persistent_volume_v1`, `resource/kubernetes_persistent_volume_claim_v1`: Migrate to the Terraform Plugin Framework. Resource type names, import IDs and existing state are kept, and `kubernetes_persistent_volume_claim_v1` keeps its configuration syntax. Explicitly empty values that 3.x stored as null, such as `labels = {}` or `mount_options = []`, and a `node_affinity` that is set in Kubernetes but not in the configuration, can show a one-time in-place update that changes only Terraform state. With Terraform 1.8 or later, `moved` blocks can move resources from the deprecated `kubernetes_persistent_volume` and `kubernetes_persistent_volume_claim` types. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_pod_disruption_budget_v1`: Existing versioned PDBs upgrade at the same address without re-import. Spec changes still require replacement. Empty selector and metadata collections may need a one-time state update without changing the PDB. [[GH-2995](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2995)]
* `resource/kubernetes_service_v1`: Add `spec.traffic_distribution` attribute. [[GH-3055](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3055)]
* `resource/kubernetes_service_v1`: Existing Services upgrade in place without re-import. To change from the deprecated `kubernetes_service` type, use a `moved` block with Terraform 1.8 or later. [[GH-2992](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2992)]
* `resource/kubernetes_stateful_set_v1`: Set the starting Pod ordinal with `ordinals`, limit unavailable Pods with `update_strategy.rolling_update.max_unavailable`, and select a volume attributes class with `volume_claim_template.spec.volume_attributes_class_name` on supported clusters. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]

BUG FIXES:

* `resource/kubernetes_daemon_set_v1`: Accept `"0%"` for rolling-update limits when the other limit permits progress. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: A pod `security_context` block that sets only empty values, such as `supplemental_groups = []`, no longer plans a change on every run. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Accept SCTP container ports, downward API volume items that use only `resource_field_ref`, and huge page sizes beyond 2Mi and 1Gi in `empty_dir.medium`. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Accept a single dot, a trailing dot and underscores in `dns_config.searches`, as Kubernetes does. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Keep the configured spelling of numeric strings, such as `run_as_user = "01000"` or `replicas = "01"`, to avoid repeated planned changes or Pod and Job replacements for equivalent values. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2`: A metric `value` or `average_value` that Kubernetes stores in a different but equal form, such as `1000m` stored as `1`, no longer plans a change. [[GH-3050](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3050)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2`: `select_policy` can be omitted from `scale_up` and `scale_down`. Previously the provider sent an empty value and Kubernetes rejected it with `Unsupported value: ""`. [[GH-3050](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3050)]
* `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Accept exit code zero with the `NotIn` operator in Pod failure policy rules. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_job_v1`: Apply changes to `ttl_seconds_after_finished` and `max_failed_indexes` to the Job. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_persistent_volume_v1`, `resource/kubernetes_persistent_volume_claim_v1`: Planning rejects a known-invalid PVC storage request or a replacement whose destination name is confirmed occupied. These checks do not guarantee that Kubernetes will accept the replacement at apply. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_persistent_volume_v1`: Adding `claim_ref` for the claim that already holds the volume no longer makes Kubernetes mark the claim `Lost`. A volume that does not become available within the create timeout is recorded in state as tainted instead of being left in Kubernetes without state. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_pod_v1`: Keep a configured toleration of a built-in taint, such as `node.kubernetes.io/not-ready` with `toleration_seconds`, instead of replacing the Pod on every plan. A Pod whose state 3.x last wrote is replaced once more. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_pod_v1`: Keep several projections in one `projected` volume `sources` block without reporting a change on every plan. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_pod_v1`: Record the priority class Kubernetes assigns to a Pod that leaves out `priority_class_name`, such as a `globalDefault` PriorityClass, instead of replacing the Pod on every plan. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_stateful_set_v1`: Update `revision_history_limit` in place and accept zero. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* provider: Interrupting Terraform (Ctrl-C) stops an operation that is waiting, such as `wait` in `kubernetes_manifest` or the rollout wait of `kubernetes_deployment_v1`. Before, the wait continued until its timeout. [[GH-3054](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3054)]

NOTES:

* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_cron_job_v1`: Updates now use patches rather than rebuilding the whole spec or Pod template from the Terraform configuration. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: After a create or update, state records the planned values, and only values the plan leaves unknown come from Kubernetes. Fields that admission webhooks or other clients add, such as an injected sidecar container, show as drift on the next refreshed plan instead of being recorded by the apply; `lifecycle.ignore_changes` handles them as before. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Resource type names, `namespace/name` import IDs, import identities and existing state are kept, and an unchanged configuration normally plans no change. Values that earlier versions stored differently, such as explicitly empty `labels = {}`, can show a one-time in-place update that changes only Terraform state. With Terraform 1.8 or later, `moved` blocks can move resources from the deprecated `kubernetes_deployment`, `kubernetes_daemonset`, `kubernetes_stateful_set`, `kubernetes_pod`, `kubernetes_job` and `kubernetes_cron_job` types. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`, `resource/kubernetes_daemon_set_v1`, `resource/kubernetes_stateful_set_v1`, `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`, `resource/kubernetes_cron_job_v1`: Setting both `name` and `generate_name` in `metadata` gives a warning, since Kubernetes ignores `generate_name` when `name` is set. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_deployment_v1`: Setting `rolling_update` with the `Recreate` strategy is reported during planning. Kubernetes rejects the combination. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_horizontal_pod_autoscaler_v2`: Existing resources keep their address and `namespace/name` import ID. Terraform 1.8+ also supports moving from the unversioned `kubernetes_horizontal_pod_autoscaler` when its state has `metric` or `behavior`. `target_cpu_utilization_percentage` is still accepted but is not part of `autoscaling/v2` and is never sent. [[GH-3050](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3050)]
* `resource/kubernetes_horizontal_pod_autoscaler`: Now uses `autoscaling/v2` instead of `autoscaling/v2beta2` when `metric` or `behavior` is set. Configurations without those fields continue to use `autoscaling/v1`. Existing state does not need to be migrated. [[GH-3042](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3042)]
* `resource/kubernetes_ingress_v1`, `resource/kubernetes_ingress_class_v1`, `resource/kubernetes_network_policy_v1`: Explicitly empty selector label maps and expression values can require a one-time state-only update from null to an empty collection. The update preserves the Kubernetes policy. After create or update, state retains known planned specification values; admission changes appear as drift on the next refresh. [[GH-2994](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2994)]
* `resource/kubernetes_ingress_v1`, `resource/kubernetes_ingress_class_v1`, `resource/kubernetes_network_policy_v1`: Updates patch configured fields while preserving unrelated fields managed by other clients. [[GH-2994](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2994)]
* `resource/kubernetes_persistent_volume_v1`, `resource/kubernetes_persistent_volume_claim_v1`: An unknown value alone does not trigger replacement. If it resolves to an immutable change during apply, Terraform fails the apply without changing the object. Adding `node_affinity` to a volume that has none is an in-place update. [[GH-3061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3061)]
* `resource/kubernetes_pod_v1`, `resource/kubernetes_job_v1`: A plan that changes a Pod spec or a Job pod template reads the object from Kubernetes, even with `-refresh=false`, to decide whether it must be replaced. Planning fails if that read fails or takes longer than 30 seconds. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* `resource/kubernetes_service_v1`: Explicitly empty maps and sets may produce a one-time state update from `null` to an empty collection without changing the Service. [[GH-2992](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2992)]
* `resource/kubernetes_stateful_set_v1`: Warn during planning when changes to the `requests`, labels or annotations of a `volume_claim_template` cannot be applied to the existing StatefulSet. Replace the StatefulSet to apply such a change. [[GH-3017](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3017)]
* provider: Upgraded Kubernetes client libraries to v0.37.2 (`k8s.io/kubernetes` v1.37.2). [[GH-3042](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3042)]

## 3.6.0 (Nov 27, 2026)

BREAKING CHANGES:

* `resource/kubernetes_priority_class_v1`: `null` is no longer accepted as a value in `metadata.labels` or `metadata.annotations`. Earlier versions accepted it and silently dropped the entry. Remove the entry or provide a string value; omitting the whole map or setting it to `null` remains supported. [[GH-2974](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2974)]

* `resource/kubernetes_priority_class_v1`: Plans now reject `value` outside the signed 32-bit range instead of silently wrapping it. The maximum for user-defined classes is `1000000000`. If you manage an imported built-in class above that limit and previously omitted its name, set `metadata.name` to the existing class name (for example, `system-node-critical`). No re-import is required. [[GH-2974](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2974)]

NOTES:

* `resource/kubernetes_priority_class_v1`: Migrated from SDKv2 to the Plugin Framework, keeping the existing configuration syntax and supporting existing state without re-import. After upgrading, omitted or explicitly empty `labels` and `annotations` may show a one-time in-place update between `{}` and `null`. A first plan with `-refresh=false` may also normalize an unset `generate_name` from `""` to `null` for a priority class configured with `name`. Neither change replaces the priority class. `moved` blocks from the deprecated `kubernetes_priority_class` resource are supported with Terraform 1.8 or later. Import by resource identity is new and requires Terraform 1.12 or later. See the Plugin Framework upgrade guide for details. [[GH-2974](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2974)]

## 3.5.0 (Nov 5, 2026)

NOTES:

* `resource/kubernetes_cluster_role_binding_v1`: Migrated from SDKv2 to the Plugin Framework, keeping the existing configuration syntax and supporting existing state without re-import. `moved` blocks from the deprecated `kubernetes_cluster_role_binding` resource are supported with Terraform 1.8 or later. Some bindings show a one-time in-place update after upgrading, never a replacement: explicitly empty `labels` or `annotations`, a `User` or `Group` subject with `api_group = ""` (shown as `- api_group = "rbac.authorization.k8s.io" -> null`; only Terraform state changes, not the binding), and a binding named with `name` when planned with `-refresh=false`. [[GH-2976](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2976)]
* `resource/kubernetes_role_binding_v1`: Migrated from SDKv2 to the Plugin Framework, preserving configuration syntax and supporting existing state without re-import. Some bindings show a one-time in-place update after upgrading, never a replacement: explicitly empty `labels` or `annotations`, a `User` or `Group` subject with `api_group = ""` (shown as `- api_group = "rbac.authorization.k8s.io" -> null`; only Terraform state changes, not the binding), and a binding named with `name` when planned with `-refresh=false`. Moving from the deprecated `kubernetes_role_binding` type is supported with Terraform 1.8 or later. See the Plugin Framework upgrade guide for details. [[GH-2978](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2978)]

BREAKING CHANGES:

* `resource/kubernetes_cluster_role_binding_v1`: `null` is no longer accepted as a value in `metadata.labels` or `metadata.annotations`. Earlier versions accepted it and silently dropped the entry. [[GH-2976](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2976)]
* `resource/kubernetes_role_binding_v1`: `null` is no longer accepted as a value in `metadata.labels` or `metadata.annotations`. Earlier versions accepted it and silently dropped the entry. [[GH-2978](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2978)]
* `resource/kubernetes_role_binding_v1`: Setting both `metadata.name` and `metadata.generate_name` is now rejected at plan time, including `generate_name = ""`. Previously the Kubernetes API silently ignored `generate_name` when `name` was set. To keep the existing RoleBinding, remove `generate_name` if it is empty; otherwise remove `name` and retain the original `generate_name`. Removing or changing a stored non-empty prefix replaces the RoleBinding. [[GH-2978](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2978)]

DEPRECATIONS:

* `resource/kubernetes_horizontal_pod_autoscaler_v2beta2`: Deprecated and will be removed in version 4.0 of the provider. Use `kubernetes_horizontal_pod_autoscaler_v2` instead. [[GH-3031](https://github.com/hashicorp/terraform-provider-kubernetes/issues/3031)]

## 3.4.0 (Oct 16, 2026)

BREAKING CHANGES:

* `resource/kubernetes_role_v1`: Setting both `metadata.name` and `metadata.generate_name` is now rejected during plan, including `generate_name = ""`. Earlier versions allowed it, but the Kubernetes API ignores `generate_name` whenever `name` is set. To keep the existing Role, remove `generate_name` if it is empty (`""`); otherwise remove `name` and keep `generate_name`. Making the other change replaces the Role. [[GH-2964](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2964)]
* `resource/kubernetes_role_v1`: `null` is no longer accepted as a value in `metadata.labels` or `metadata.annotations`. Earlier versions accepted it and silently dropped the entry. [[GH-2964](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2964)]

BUG FIXES:

* provider: Bump `google.golang.org/grpc` to v1.83.2 and `github.com/moby/spdystream` to v0.5.1 to resolve GO-2026-6348, GO-2026-6443, and CVE-2026-35469. [[GH-2986](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2986)]

NOTES:

* `resource/kubernetes_role_v1`: Import IDs require a non-empty namespace and name. [[GH-2964](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2964)]
* `resource/kubernetes_role_v1`: Migrated from SDKv2 to the Plugin Framework, preserving configuration syntax and resource identity, including upgrades from versions before identity support. `moved` blocks from the deprecated `kubernetes_role` resource are supported with Terraform 1.8 or later. Explicit empty metadata maps may require a one-time in-place update. Roles imported with an earlier provider version may show a one-time in-place update setting empty `labels` and `annotations` to null, and a `terraform plan -refresh=false` immediately after upgrading may show a one-time in-place update adding `resource_names = []`; neither replaces the Role. Identity imports default an omitted namespace to `default`. See the Plugin Framework upgrade guide for details. [[GH-2964](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2964)]

## 3.3.0 (Oct 1,2026)

BREAKING CHANGES:

* `resource/kubernetes_namespace_v1`: Validate that `metadata.labels` and `metadata.annotations` entries contain non-null strings. Previously accepted null entries are now rejected during planning; omit those entries or provide string values. Entire maps may still be omitted or set to `null`. [[GH-2979](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2979)]

BUG FIXES:

* `data-source/kubernetes_namespace_v1`: Report a missing `metadata.name` during validation instead of failing during the namespace lookup. [[GH-2960](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2960)]
* `resource/kubernetes_stateful_set_v1`: Fix `Missing Resource Identity After Update` error when `wait_for_rollout` is `true` and the StatefulSet is updated in place [[GH-2967](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2967)]
* provider: Bump `google.golang.org/grpc` to v1.82.1 and `golang.org/x/crypto` to v0.52.0 to resolve upstream security advisories. [[GH-2959](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2959)]

NOTES:

* `data-source/kubernetes_all_namespaces`: Migrated from SDKv2 to the Plugin Framework. [[GH-2962](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2962)]
* `data-source/kubernetes_namespace_v1`: Migrated from SDKv2 to the Plugin Framework. [[GH-2960](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2960)]
* `resource/kubernetes_namespace_v1`: Migrated from terraform-plugin-sdk/v2 to terraform-plugin-framework, retaining the existing resource name and configuration block syntax. `moved` blocks from the deprecated `kubernetes_namespace` resource are supported. Explicitly empty metadata maps may produce a one-time in-place update after upgrading. [[GH-2979](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2979)]

## 3.2.1 (Jun 30, 2026)

BUG FIXES:

* `resource/*`: Fix `Unexpected Identity Change` error after apply when a resource takes a long time to become ready; bump `terraform-plugin-sdk` to v2.38.2 [[GH-2859](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2859)]
* `resource/kubernetes_secret_v1`: Fix `Missing Resource Identity After Create` error when using `data_wo` or `binary_data_wo` write-only attributes [[GH-2859](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2859)]

## 3.2.0 (Jun 4, 2026)

ENHANCEMENTS:

* Added linux/s390x build target for IBM Z platform [[GH-2897](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2897)]

NOTES:

* Upgrade Go to 1.26.3 [[GH-2896](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2896)]

## 3.1.0 (Apr 15, 2026)

FEATURES:

* kubernetes: Add `kubernetes_endpoint_slice_v1` data source [[GH-2847](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2847)]

## 3.0.1 (Dec 5, 2025)

HOTFIX:

* Fix missing `ip_mode` attribute in `kubernetes_service_v1` data source. [[GH-2807](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2807)]
 

## 3.0.0 (Dec 3, 2025)

ENHANCEMENTS:

* * Add support for sidecar containers via restart_policy field in init_container spec [[GH-2786](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2786)]
* Add `ip_mode` attribute to service status [[GH-2784](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2784)]
* Add support for ValidatingAdmissionPolicy [[GH-2794](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2794)]
* Bump Kubernetes dependencies to v1.33 [[GH-2774](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2774)]

DEPRECATIONS:

* **Data Sources**
- `kubernetes_config_map` → use `kubernetes_config_map_v1`
- `kubernetes_namespace` → use `kubernetes_namespace_v1`
- `kubernetes_secret` → use `kubernetes_secret_v1`
- `kubernetes_service` → use `kubernetes_service_v1`
- `kubernetes_pod` → use `kubernetes_pod_v1`
- `kubernetes_service_account` → use `kubernetes_service_account_v1`
- `kubernetes_persistent_volume_claim` → use `kubernetes_persistent_volume_claim_v1`
- `kubernetes_storage_class` → use `kubernetes_storage_class_v1`
- `kubernetes_ingress` → use `kubernetes_ingress_v1`

**Resources**
- `kubernetes_namespace` → use `kubernetes_namespace_v1`
- `kubernetes_service` → use `kubernetes_service_v1`
- `kubernetes_service_account` → use `kubernetes_service_account_v1`
- `kubernetes_default_service_account` → use `kubernetes_default_service_account_v1`
- `kubernetes_config_map` → use `kubernetes_config_map_v1`
- `kubernetes_secret` → use `kubernetes_secret_v1`
- `kubernetes_pod` → use `kubernetes_pod_v1`
- `kubernetes_endpoints` → use `kubernetes_endpoints_v1`
- `kubernetes_limit_range` → use `kubernetes_limit_range_v1`
- `kubernetes_persistent_volume` → use `kubernetes_persistent_volume_v1`
- `kubernetes_persistent_volume_claim` → use `kubernetes_persistent_volume_claim_v1`
- `kubernetes_replication_controller` → use `kubernetes_replication_controller_v1`
- `kubernetes_resource_quota` → use `kubernetes_resource_quota_v1`
- `kubernetes_api_service` → use `kubernetes_api_service_v1`
- `kubernetes_deployment` → use `kubernetes_deployment_v1`
- `kubernetes_daemonset` → use `kubernetes_daemon_set_v1`
- `kubernetes_stateful_set` → use `kubernetes_stateful_set_v1`
- `kubernetes_job` → use `kubernetes_job_v1`
- `kubernetes_cron_job` → use `kubernetes_cron_job_v1`
- `kubernetes_horizontal_pod_autoscaler` → use `kubernetes_horizontal_pod_autoscaler_v1` or `kubernetes_horizontal_pod_autoscaler_v2`
- `kubernetes_certificate_signing_request` → use `kubernetes_certificate_signing_request_v1`
- `kubernetes_role` → use `kubernetes_role_v1`
- `kubernetes_role_binding` → use `kubernetes_role_binding_v1`
- `kubernetes_cluster_role` → use `kubernetes_cluster_role_v1`
- `kubernetes_cluster_role_binding` → use `kubernetes_cluster_role_binding_v1`
- `kubernetes_ingress` → use `kubernetes_ingress_v1`
- `kubernetes_ingress_class` → use `kubernetes_ingress_class_v1`
- `kubernetes_network_policy` → use `kubernetes_network_policy_v1`
- `kubernetes_pod_disruption_budget` → use `kubernetes_pod_disruption_budget_v1`
- `kubernetes_pod_security_policy` → removed upstream; use Pod Security Admission instead
- `kubernetes_priority_class` → use `kubernetes_priority_class_v1`
- `kubernetes_validating_webhook_configuration` → use `kubernetes_validating_webhook_configuration_v1`
- `kubernetes_mutating_webhook_configuration` → use `kubernetes_mutating_webhook_configuration_v1`
- `kubernetes_storage_class` → use `kubernetes_storage_class_v1`
- `kubernetes_csi_driver` → use `kubernetes_csi_driver_v1` [[GH-2770](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2770)]

BUG FIXES:

* Environment variables should not override configuration when using `kubernetes_manifest`. [[GH-2788](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2788)]
* `resource/kubernetes_daemon_set_v1`: fix an issue with the provider not waiting for rollout with `wait_for_rollout = true`. [[GH-2789](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2789)]

## 2.38.0 (Jul 21, 2025)

ENHANCEMENTS:

* Add ResourceIdentity support to kubernetes_manifest [[GH-2737](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2737)]
* Add `sub_path_expr` to volume mount options pod spec [[GH-2622](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2622)]
* Add support for ResourceIdentity to SDKv2 resources [[GH-2751](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2751)]

BUG FIXES:

* Fixed goroutine-safety in the CRD and metadata cache, resulting in far fewer provider metadata requests. [[GH-2699](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2699)]
* `data_source/kubernetes_pod_v1`: fix an issue when the provider cuts out toleration under pod spec(`spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `data_source/kubernetes_pod`: fix an issue when the provider cuts out toleration under pod spec(`spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_cron_job: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_cron_job_v1: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_daemon_set_v1: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_daemonset: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_deployment: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_deployment_v1: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_job: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_job_v1: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_replication_controller_v1`: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_replication_controller`: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_stateful_set: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]
* `resource/kubernetes_stateful_set_v1: fix an issue when the provider cuts out toleration under pod spec template(`*.template.spec.toleration`) if it uses a well-known [taint](https://kubernetes.io/docs/reference/labels-annotations-taints/). That could lead to a perpetual diff behavior. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]

NOTES:

* We have updated the logic of resources that use the Pod specification template, such as `kubernetes_deployment_v1`, `kubernetes_stateful_set_v1`, etc, and now the provider will keep all tolerations(`spec.toleration`) returned by Kubernetes. The same is applicable for the data sources `kubernetes_pod_v1` and `kubernetes_pod`. The behavior of resources `kubernetes_pod_v1` and `kubernetes_pod` remains unchanged, i.e. the provider will keep removing tolerations with well-known [taints](https://kubernetes.io/docs/reference/labels-annotations-taints/) since they might be attached to the object by Kubernetes controller and could lead to a perpetual diff. [[GH-2380](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2380)]

## 2.37.1 (May 21, 2025)

BUG FIXES:

* Fixes issue #2732 where the provider would fail when used with Terraform >= v1.12.1 due to missing `GetResourceIdentitySchemas` implementation. [[GH-2732](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2732)]

## 2.37.0 (May 20, 2025)

ENHANCEMENTS:

* `kubernetes_config_map_v1`: Add support for ResourceIdentity [[GH-2721](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2721)]


## 2.36.0 (Feb 26, 2025)

ENHANCEMENTS:

* `resource/kubernetes_secret_v1`: Add support for write only attributes for `data_wo` and `binary_data_wo`. [[GH-2692](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2692)]

## 2.35.1 (Dec 20, 2024)

BUG FIXES:

* `resource/kubernetes_job_v1`: revert the changes introduced in v2.34.0, where `ttl_seconds_after_finished` was set to `0`. [[GH-2650](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2650)]
* `resource/kubernetes_daemon_set_v1`: fix issue where fields `spec.strategy.rolling_update.max_surge` and `spec.strategy.rolling_update.max_unavailable` were not being validated correctly. [[GH-2653](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2653)]

## 2.35.0 (Dec 12, 2024)

FEATURES:

* `resources_kubernetes_daemon_set_v1` : Added `max_surge` argument for to `rolling_update` block. [[GH-2630](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2630)]

## 2.34.0 (Nov 25, 2024)

ENHANCEMENTS:

* Added `conditions` attribute to `kubernetes_nodes` data source, which will provide detailed node health and status information [[GH-2612](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2612)]
* Adding the `kubernetes_secret_v1_data` resource to the kubernetes provider. This resource will allow users to manage kubernetes secrets [[GH-2604](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2604)]
* Properly handle Kubernetes Jobs with ttl_seconds_after_finished = 0 to prevent unnecessary recreation. [[GH-2596](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2596)]

FEATURES:
* New ephemeral resource: `kubernetes_certificate_signing_request_v1` [[GH-2628](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2628)] 
* New ephemeral resource: `kubernetes_token_request_v1` [[GH-2628](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2628)]

## 2.33.0 (Oct 10, 2024)

ENHANCEMENTS:

* Add `backoff_per_limit_index` and `max_failed_indexes` fields in `structure_job.go` [[GH-2421](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2421)]
* Added support for `namespace_selector` field in `PodAffinityTerm` to enhance pod affinity and anti-affinity rules, allowing selection of namespaces based on label selectors. [[GH-2577](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2577)]
* `kubernetes_manifest` - handling "404 Not Found" errors during the deletion of Kubernetes resources, particularly in cases where the resource may have already been deleted by an operator managing the CRD before Terraform attempts to delete it. [[GH-2592](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2592)]
* `schema_container.go`: Add VolumeDevices [[GH-2573](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2573)]

## 2.32.0 (Aug 14, 2024)

FEATURES:

* New data source: `kubernetes_server_version` [[GH-2306](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2306)]

ENHANCEMENTS:

* `resource/kubernetes_certificate_signing_request_v1`: Add argument `spec.expiration_seconds` [[GH-2559](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2559)]
* `resource/kubernetes_persistent_volume_v1`: support `ReadWriteOncePod` access mode for PVs [[GH-2488](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2488)]

## 2.30.0 (May 8, 2024)

BUG FIXES:

* `data_source/kubernetes_resources`: fix an issue where the provider exit with an error when the data source `kubernetes_resources` receives multiple Kubernetes objects containing tuples with different numbers of elements. [[GH-2372](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2372)]
* `kubernetes_manifest`: fix issue preventing KUBE_PROXY_URL environment variable from being used in client configuration (#1733) [[GH-2485](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2485)]
* `resource/kubernetes_node_taint`: Fix the error check for nonexistant nodes so that terraform does not fail if there is a taint in the state file for a node that has been deleted. [[GH-2402](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2402)]

DOCS:

* Migrate legacy structure to new tfplugindocs template structure [[GH-2470](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2470)]

## 2.29.0 (April 11, 2024)

BUG FIXES:

* data-sources: revert a recently introduced deviation on datasources where querying a non-existent resource would cause an error (#2434). [[GH-2464](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2464)]

## 2.28.1 (April 9, 2024)

HOTFIX:

* `manifest_decode()`: fix handling of manifests containing null values [[GH-2461](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2461)]

## 2.28.0 (April 8, 2024)

ENHANCEMENTS:

**NOTE: Using [Provider Defined Functions](https://developer.hashicorp.com/terraform/plugin/framework/functions/concepts) requires Terraform version 1.8.0.**

* Add provider defined functions: `manifest_encode`, `manifest_decode`, `manifest_decode_multi` [[GH-2428](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2428)]

## 2.27.0 (Mar, 6 2024)

ENHANCEMENTS:

* `resource/kubernetes_pod_v1`: add missing `topology_spread_constraints`: `node_affinity_policy`, `node_taints_policy`, `match_label_keys`, `min_domains` [[GH-2429](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2429)]

## 2.26.0 (Feb 15, 2024)

ENHANCEMENTS:

* `kubernetes/kubernetes_deployment_v1`: Add support for `HugePages` in `emptyDir.medium` [[GH-2395](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2395)]
* `resource/kubernetes_job_v1`: add new attribute `spec.pod_failure_policy` to job spec [[GH-2394](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2394)]

NOTES:

* Bump Kubernetes dependencies from x.27.8 to x.28.6. [[GH-2404](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2404)]

## 2.25.2 (Jan 8, 2024)

BUG FIXES:

* `resource/kubernetes_cron_job_v1`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* `resource/kubernetes_cron_job`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* `resource/kubernetes_daemon_set_v1`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* `resource/kubernetes_daemonset`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* `resource/kubernetes_stateful_set_v1`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* `resource/kubernetes_stateful_set`: fix an issue when the provider forces a resource recreation after upgrading to `2.25.0` and `2.25.1` due to changes in the resource schema. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]

NOTES:

* Resources `kubernetes_cron_job_v1` and `kubernetes_cron_job` got a new attribute `spec.job_template.metadata.namespace`. It is a stub attribute that does not affect the namespace in which the Pod will be created. The Pod will be created in the same namespace as the main resource. However, modifying this field will force the resource recreation. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]
* Resources `kubernetes_stateful_set_v1`, `kubernetes_stateful_set`, `kubernetes_daemon_set_v1`, and `kubernetes_daemonset` got a new attribute `spec.template.metadata.namespace`. It is a stub attribute that does not affect the namespace in which the Pod will be created. The Pod will be created in the same namespace as the main resource. However, modifying this field will force the resource recreation. [[GH-2387](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2387)]

## 2.25.1 (Jan 4, 2024)

HOTFIX:

* `kubernetes_manifest`: Implement response for GetMetadata protocol function [[GH-2384](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2384)]

## 2.25.0 (Jan 4, 2024)

ENHANCEMENTS:

* Add terraform-plugin-framework provider [[GH-2347](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2347)]
* `data_source/kubernetes_persistent_volume_claim_v1`: add a new attribute `spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]
* `data_source/kubernetes_persistent_volume_claim`: add a new attribute `spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]
* `kubernetes/schema_stateful_set_spec.go`: Add `spec.persistentVolumeClaimRetentionPolicy` in `kubernetes_stateful_set` [[GH-2333](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2333)]
* `resource/kubernetes_persistent_volume_claim_v1`: add a new attribute `spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]
* `resource/kubernetes_persistent_volume_claim`: add a new attribute `spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]
* `resource/kubernetes_stateful_set_v1`: add a new attribute `spec.volume_claim_template.spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]
* `resource/kubernetes_stateful_set`: add a new attribute `spec.volume_claim_template.spec.volume_mode`. [[GH-2353](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2353)]

BUG FIXES:

* `resource/kubernetes_cron_job_v1`: Change the schema to include a namespace in `jobTemplate`
`resource/kubernetes_stateful_set_v1`: Change the schema to include a namespace in `template` [[GH-2362](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2362)]
* `resource/kubernetes_ingress_v1`: Fix an issue where the empty `tls` attribute in the configuration does not generate the corresponding Ingress object without any TLS configuration. [[GH-2344](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2344)]
* `resource/kubernetes_ingress`: Fix an issue where the empty `tls` attribute in the configuration does not generate the corresponding Ingress object without any TLS configuration. [[GH-2344](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2344)]

NOTES:

* We have updated the logic of data sources and now the provider will return all annotations and labels attached to the object, regardless of the `ignore_annotations` and `ignore_labels` provider settings. In addition to that, a list of ignored labels when they are attached to `kubernetes_job(_v1)` and `kubernetes_cron_job(_v1)` resources were extended with labels `batch.kubernetes.io/controller-uid` and `batch.kubernetes.io/job-name` since they aim to replace `controller-uid` and `job-name` in the future Kubernetes releases. [[GH-2345](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2345)]

A special and warm welcome to the first contribution from our teammate @SarahFrench! 🚀

## Community Contributors :raised_hands:

- @tbobm made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2348
- @andremarianiello made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2344
- @adinhodovic made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2333
- @wonko made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2362

## 2.24.0 (Nov 27, 2023)

ENHANCEMENTS:

`kubernetes/schema_affinity_spec.go`: Add `match_fields` to nodeAffinity [[GH-2296](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2296)]
`kubernetes/schema_pod_spec.go`: Add `os` to podSpecFields [[GH-2290](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2290)]
`resource/kubernetes_config_map_v1_data`: improve error handling while validating the existence of the target ConfigMap. [[GH-2230](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2230)]

BUG FIXES:

* `resource/kubernetes_labels`: Add ["f:metadata"] check in kubernetes_labels to prevent crash with kubernetes_node_taints [[GH-2246](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2246)]

DOCS:

* Add example module for configuring OIDC authentication on EKS [[GH-2287](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2287)]
* Add example module for configuring OIDC authentication on GKE [[GH-2319](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2319)]

NOTES:

* Bump Go version from 1.20 to 1.21. [[GH-2337](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2337)]
* Bump Kubernetes dependencies from x.25.11 to x.27.8.

## 2.23.0 (August 16, 2023)

FEATURES:

* `resource/kubernetes_cron_job_v1`: add a new volume type `ephemeral` to `spec.job_template.spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_cron_job`: add a new volume type `ephemeral` to `spec.job_template.spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_daemon_set_v1`: add a new volume type `ephemeral` to `spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_daemonset`: add a new volume type `ephemeral` to `spec.template.spec..volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_deployment_v1`: add a new volume type `ephemeral` to `spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_deployment`: add a new volume type `ephemeral` to `spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_job_v1`: add a new volume type `ephemeral` to `spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_job`: add a new volume type `ephemeral` to `spec.template.spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_pod_v1`: add a new volume type `ephemeral` to `spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]
* `resource/kubernetes_pod`: add a new volume type `ephemeral` to `spec.volume` to support generic ephemeral volumes. [[GH-2199](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2199)]

ENHANCEMENTS:

* `resource/kubernetes_endpoint_slice_v1`: make attribute  `endpoint.condition` optional. If you had previously included an empty block `condition {}` in your configuration, we request you to remove it. Doing so will prevent receiving continuous _"update in-place"_ messages while performing the plan and apply operations. [[GH-2208](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2208)]
* `resource/kubernetes_pod_v1`: add a new attribute `target_state` to specify the Pod phase(s) that indicate whether it was successfully created. [[GH-2200](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2200)]
* `resource/kubernetes_pod`: add a new attribute `target_state` to specify the Pod phase(s) that indicate whether it was successfully created. [[GH-2200](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2200)]

BUG FIXES:

* `resource/kubernetes_manifest`: update flow in `wait` block to fix timeout bug within tf apply where the resource is created and appears in Kubernetes but does not appear in TF state file after deadline. The fix would ensure that the resource has been created in the state file while also tainting the resource requiring the user to make the necessary changes in order for their to not be another timeout error. [[GH-2163](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2163)]

DOCS:

* Fix external broken links in the documentation. [[GH-2221](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2221)]

## Community Contributors :raised_hands:

- @JHeilCoveo made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2183
- @baumandm made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1026
- @vastep made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2193
- @rafed made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2214, https://github.com/hashicorp/terraform-provider-kubernetes/pull/2225

## 2.22.0 (July 12, 2023)

FEATURES:

* `kubernetes/data_source_kubernetes_persistent_volume.go`: Add data source for Kubernetes Persistent Volume Resource [[GH-2118](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2118)]
* `kubernetes/resource_kubernetes_namespace.go`: Add attribute `wait_for_default_service_account` to namespaces which will force Terraform to wait until the default service account has been created by Kubernetes on namespace creation. [[GH-2119](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2119)]
* `kubernetes/resource_kubernetes_endpointslice.go`: Add kubernetes_endpoint_slice resource [[GH-2086](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2086)]

ENHANCEMENTS:

* `kubernetes/provider.go`: Add `tls_server_name` kubernetes provider options. [[GH-1638](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1638)]

BUG FIXES:

* `resource/kubernetes_manifest`: fix an issue in the `kubernetes_manifest` resource when it panics if tuple attributes within an object have a different number of elements. This leads to the situation when all types of end tuples are getting the same type. [[GH-2164](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2164)]
* `resource/kubernetes_manifest`: fix an issue with the `kubernetes_manifest` resource, where an object fails to update correctly when employing wait conditions and thus some attributes are not available for the reference after creation. [[GH-2173](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2173)]

## Community Contributors :raised_hands:
- @SRodi made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2096
- @kschoche made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2119
- @sbocinec made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2138
- @bartoszj made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1638
- @mpriscella made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2169
- @axcosta made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2137
- @thevilledev made their outstanding contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/2158, https://github.com/hashicorp/terraform-provider-kubernetes/pull/2154, https://github.com/hashicorp/terraform-provider-kubernetes/pull/2159, https://github.com/hashicorp/terraform-provider-kubernetes/pull/2161 :rocket:

## 2.21.1 (June 5, 2023)

HOTFIX:

* Revert add "conflictsWith" to provider block schema. [[GH-2131](https://github.com/hashicorp/terraform-provider-kubernetes/pull/2131)]

## 2.21.0 (June 1, 2023)

FEATURES:

* `resource/kubernetes_runtime_class_v1`: Add a new resource `kubernetes_runtime_class_v1`. [[GH-2080](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2080)]

ENHANCEMENTS:

* `kubernetes/provider.go`: add `conflictsWith` rules to provider configuration schema [[GH-2084](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2084)]
* `kubernetes/resource_kubernetes_service_account.go`: Remove `default_secret_name` warning [[GH-2085](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2085)]
* `resource/kubernetes_node_taint` Update import documentation [GH-2094](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2094)

BUG FIXES:

* `resource/kubernetes_node_taint`: Don't fail when there is a taint in the state file for a node that no longer exists. [[GH-2099](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2099)]
* `resource/kubernetes_job`: Fixed a bug where setting `backoff_limit` to 6 would reset it to 0

## 2.20.0 (April 20, 2023)

ENHANCEMENTS:

`kubernetes/resource_kubernetes_env.go`: add support for initContainers [[GH-2067](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2067)]
`kubernetes/resource_kubernetes_node_taint.go`: Remove MaxItems from taint attribute [[GH-2046](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2046)]

BUG FIXES:

* Fix diff after import when importing resources containing volume_mount [[GH-2061](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2061)]
* `resource/kubernetes_node_taint`: Fix an issue when updating taint does not update the ID in the state file. [[GH-2077](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2077)]

## 2.19.0 (March 23, 2023)

FEATURES:

New Resource: `kubernetes_token_request_v1`. [[GH-2024](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2024)]

BUG FIXES:

* `data_source/kubernetes_secret_v1`: Fix an issue where data_source cannot read secret created with generate_name. [[GH-2028](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2028)]
* `data_source/kubernetes_secret`: Fix an issue where data_source cannot read secret created with generate_name. [[GH-2028](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2028)]
* `kubernetes/schema_pod_spec.go`: Fix unexpected volumes appearing on plan [[GH-2006](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2006)]
* `resource/kubernetes_cron_job_v1`: Fix annotation logic to prevent internalkeys from being removed in templates [[GH-1983](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1983)]
* `resource/kubernetes_manifest`: Fix a panic when constructing the diagnostic message about incompatible attribute types [[GH-2054](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2054)]
* `resource/kubernetes_manifest`: Fix crash when manifest config contains unknown values of unknown type (DynamicPseudoType) [[GH-2055](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2055)]

## 2.18.1 (February 21, 2023)

HOTFIX:

* kubernetes_manifest: fix crash when waiting on conditions that are not yet present [[GH-2008](https://github.com/hashicorp/terraform-provider-kubernetes/issues/2008)]

## 2.18.0 (February 15, 2023)

FEATURES:

* New data source: `data_source/kubernetes_nodes`. [[GH-1921](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1921)]
* New data source: `data_source/kubernetes_resources`. [[GH-1967](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1967)]
* New resource: `resource/kubernetes_node_taint`. [[GH-1921](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1921)]

ENHANCEMENT:

* `resource/kubernetes_annotations`: Add a new attribute `template_annotations` that allows adding annotations to resources with pod templates. [[GH-1972](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1972)]
* `resource/kubernetes_cron_job_v1`: Add a new attribute `spec.timezone`. [[GH-1971](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1971)]

BUG FIXES:

* `resource/kubernetes_mutating_webhook_configuration`: Fix an issue when the delete operation may not be idempotent. [[GH-1999](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1999)]
* `resource/kubernetes_network_policy_v1`: Fix an issue when the delete operation may not be idempotent. [[GH-1999](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1999)]
* `resource/kubernetes_network_policy`: Fix an issue when the delete operation may not be idempotent. [[GH-1999](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1999)]
* `resource/kubernetes_persistent_volume_claim_v1`: Fix an issue when the delete operation may not be idempotent. [[GH-1999](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1999)]
* `resource/kubernetes_persistent_volume_claim`: Fix an issue when the delete operation may not be idempotent. [[GH-1999](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1999)]
* `resource/kubernetes_storage_class_v1`: Fix an issue when changing the value of the attribute `allow_volume_expansion` does not alter Kubernetes resource. [[GH-1519](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1519)]
* `resource/kubernetes_storage_class`: Fix an issue when changing the value of the attribute `allow_volume_expansion` does not alter Kubernetes resource. [[GH-1519](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1519)]

DOCS:

* New data source: `data_source/kubernetes_nodes`. [[GH-1921](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1921)]
* New data source: `data_source/kubernetes_resources`. [[GH-1967](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1967)]
* New resource: `resource/kubernetes_node_taint`. [[GH-1921](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1921)]
* `provider`: Add a note regarding the `KUBECONFIG` environment variable. [[GH-1989](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1989)]
* `resource/kubernetes_annotations`: Add a new attribute `template_annotations`. [[GH-1972](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1972)]
* `resource/kubernetes_job_v1`: Add documentation for the attribute `spec.completion_mode`. [[GH-1997](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1997)]
* `resource/kubernetes_job`: Add documentation for the attribute `spec.completion_mode`. [[GH-1997](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1997)]
* `resource/resource_kubernetes_cron_job_v1`: Add a new attribute `spec.timezone`. [[GH-1971](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1971)]

## Community Contributors :raised_hands:
- @AnisimoffNikita made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1519
- @partcyborg made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1921

## 2.17.0 (January 23, 2023)

ENHANCEMENT:

* Add a new optional attribute `grpc` to `pod.spec.container.liveness_probe`, `pod.spec.container.readiness_probe`, and `pod.spec.container.startup_probe`. That affects all resources and data sources that use mentioned `pod.spec.container` probes directly or as a template. [[GH-1915](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1915)]
* `resource/kubernetes_cluster_role_binding_v1`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]
* `resource/kubernetes_cluster_role_binding`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]
* `resource/kubernetes_cluster_role_v1`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]
* `resource/kubernetes_cluster_role`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]
* `resource/kubernetes_ingress_v1`: add create and delete timeouts [[GH-1936](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1936)]
* `resource/kubernetes_ingress_v1`: make the attribute `spec.ingress_class_name` computed [[GH-1947](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1947)]
* `resource/kubernetes_persistent_volume_v1`: add additional validation on the delete operation to make it idempotent [[GH-1935](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1935)]
* `resource/kubernetes_persistent_volume`: add additional validation on the delete operation to make it idempotent [[GH-1935](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1935)]
* `resource/kubernetes_role_binding_v1`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]
* `resource/kubernetes_role_binding`: add attribute `generate_name` to produce a unique random name [[GH-1899](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1899)]

## Community Contributors :raised_hands:
- @AmandaHassoun made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1944
- @shihai1991 made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1922
- @Tensho made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1936
- @multani made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1899
- @sherifabdlnaby made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1935
- @dgnemo made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1915

## 2.16.1 (December 5, 2022)

ENHANCEMENTS:

* Add additional validation on the delete operation to make it idempotent. [[GH-1914](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1914)], [[GH-1919](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1919)], [[GH-1898](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1898)]

This affects the following resources:
  - `kubernetes_api_service`
  - `kubernetes_api_service_v1`
  - `kubernetes_cluster_role`
  - `kubernetes_cluster_role_v1`
  - `kubernetes_cluster_role_binding`
  - `kubernetes_cluster_role_binding_v1`
  - `kubernetes_config_map`
  - `kubernetes_config_map_v1`
  - `kubernetes_daemonset`
  - `kubernetes_daemon_set_v1`
  - `kubernetes_deployment`
  - `kubernetes_deployment_v1`
  - `kubernetes_endpoints`
  - `kubernetes_endpoints_v1`
  - `kubernetes_horizontal_pod_autoscaler`
  - `kubernetes_horizontal_pod_autoscaler_v1`
  - `kubernetes_horizontal_pod_autoscaler_v2beta2`
  - `kubernetes_horizontal_pod_autoscaler_v2`
  - `kubernetes_mutating_webhook_configuration`
  - `kubernetes_mutating_webhook_configuration_v1`
  - `kubernetes_network_policy`
  - `kubernetes_network_policy_v1`
  - `kubernetes_persistent_volume_claim`
  - `kubernetes_persistent_volume_claim_v1`
  - `kubernetes_pod`
  - `kubernetes_pod_v1`
  - `kubernetes_pod_disruption_budget`
  - `kubernetes_pod_disruption_budget_v1`
  - `kubernetes_pod_security_policy`
  - `kubernetes_pod_security_policy_v1beta1` 
  - `kubernetes_priority_class`
  - `kubernetes_replication_controller`
  - `kubernetes_resource_quota`
  - `kubernetes_role`
  - `kubernetes_role_binding`
  - `kubernetes_secret`
  - `kubernetes_namespace`
  - `kubernetes_service`
  - `kubernetes_service_account`
  - `kubernetes_stateful_set`
  - `kubernetes_storage_class`
  - `kubernetes_validating_webhook_configuration`
  - `kubernetes_validating_webhook_configuration_v1 `

Special thanks to @sheneska for making these changes as part of her internship @hashicorp! 🚀

## 2.16.0 (November 18, 2022)

FEATURES:

* New data source: `kubernetes_endpoints_v1` [[GH-1805](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1805)]

ENHANCEMENT:

* Add a new optional attribute `runtime_class_name` to `pod.spec`. That affects all resources and data sources that use `pod.spec` directly or as a template. [[GH-1895](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1895)]
* Add a new optional attribute `fs_group_change_policy` to `pod.spec.security_context`. That affects all resources and data sources that use `pod.spec` directly or as a template. [[GH-1892](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1892)]
* The kubernetes status field is now available in the `kubernetes_resource` datasource [[GH-1802](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1802)]
* `r/kubernetes_pod_v1`: changing values of `spec.container.resources.limits` or `spec.container.resources.requests` will force resource recreation. [[GH-1889](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1889)]
* `r/kubernetes_pod`: changing values of `spec.container.resources.limits` or `spec.container.resources.requests` will force resource recreation. [[GH-1889](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1889)]

BUG FIXES:

* Fix an issue when changing values of `spec.container.resources.limits` or `spec.container.resources.requests` does not update appropriate Kubernetes resources. Affected resources: `kubernetes_pod`, `kubernetes_pod_v1`. [[GH-1889](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1889)]
* Fix an issue when empty values of `spec.container.resources.limits` or `spec.container.resources.requests` produce continuous diff output during `plan` although no real changes were made. Affected resources: `kubernetes_pod`, `kubernetes_pod_v1`, `kubernetes_daemonset`, `kubernetes_daemon_set_v1`, `kubernetes_deployment`, `kubernetes_deployment_v1`. [[GH-1889](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1889)]
* Fix an issue with timeouts for `StatefulSet`, `Deployment`, and `DaemonSet` resources when in some cases changes of `Update` or `Create` timeout doesn't affect related actions. [[GH-1902](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1902)]

DOCS:

* `resource/kubernetes_service_account_v1`: mark attribute `default_secret_name` as deprecated [[GH-1883](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1883)]
* `resource/kubernetes_service_account`: mark attribute `default_secret_name` as deprecated [[GH-1883](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1883)]

Thanks to all our contributors! :tada:

## Community Contributors :raised_hands:
- @Dudesons made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1805
- @St0rmingBr4in made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1802
- @kylecarbs made their contribution in https://github.com/hashicorp/terraform-provider-kubernetes/pull/1895

## 2.15.0 (October 31, 2022)

ENHANCEMENT:

* Add new resource resource_kubernetes_env [[GH-1838](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1838)]
* Add "field_manager" attribute to kubernetes_labels, kubernetes_annotations, kubernetes_config_map_v1_data [[GH-1831](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1831)]
* r/kubernetes_horizontal_pod_autoscaler_v2: make attribute `spec.behavior.scale_down` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]
* r/kubernetes_horizontal_pod_autoscaler_v2: make attribute `spec.behavior.scale_up` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]
* r/kubernetes_horizontal_pod_autoscaler_v2: make attribute `spec.behavior` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]
* r/kubernetes_horizontal_pod_autoscaler_v2beta2: make attribute `spec.behavior.scale_down` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]
* r/kubernetes_horizontal_pod_autoscaler_v2beta2: make attribute `spec.behavior.scale_up` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]
* r/kubernetes_horizontal_pod_autoscaler_v2beta2: make attribute `spec.behavior` computed [[GH-1853](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1853)]

## 2.14.0 (October 6, 2022)

ENHANCEMENT:

* Added "preemption_policy" attribute to the priority_class resource. [[GH-1846](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1846)]
* new attribute: Add immutable attribute to resource_config_map [[GH-1849](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1849)]
* resource/kubernetes_secret: Add a new attribute `wait_for_service_account_token` and corresponding `create` timeout
resource/kubernetes_secret_v1: Add a new attribute `wait_for_service_account_token` and corresponding `create` timeout [[GH-1833](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1833)]

DOCS:

* r/kubernetes_service: make `spec.port` block optional [[GH-1856](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1856)]
* r/kubernetes_service_v1: make `spec.port` block optional [[GH-1856](https://github.com/hashicorp/terraform-provider-kubernetes/issues/1856)]

## 2.13.1 (August 29, 2022)

BUG FIXES:

* [TK-78009] Fix propagation of non-fatal Diagnostics in the type morphing logic

## 2.13.0 (August 23, 2022)

BUG FIXES:

* Starting from Kubernetes 1.24.0 service account token is not automatically generated, thus it has to create separately. The following resources were updated to handle this change: `d/kubernetes_service_account`, `r/kubernetes_default_service_account`, `r/kubernetes_service_account`. For Kubernetes clusters running v1.24+ `default_secret_name` will be empty. A warning message will be printed once any of the above resources are in use. (#1792)

IMPROVEMENTS:

* `r/kubernetes_manifest`: Better error messages from OpenAPI schema transformations (#1780)
* Update documentation and correct some errors (#1768, #1786)
* Update acceptance tests infrastructure code for GKE and AKE and related GitHub Actions

## 2.12.1 (July 6, 2022)

IMPROVEMENTS:

* Update documentation and correct some errors (#1759)

BUG FIXES:

* Fix type morphing of nested tuples that causes `Failed to morph` errors (#1756)
* Fix an issue when provider crashes intermittently in version `v2.12.0` (#1762)

## 2.12.0 (June 30, 2022)

NEW:

* Attribute `ignore_annotations` of `provider` (#746)
* Attribute `ignore_labels` of `provider` (#746)
* Attribute `condition` to `wait` block of `kubernetes_manifest` (#1595)
* Attribute `allocate_load_balancer_node_ports` of `kubernetes_service(_v1)` (#1683)
* Attribute `cluster_ips` of `kubernetes_service(_v1)` (#1683)
* Attribute `internal_traffic_policy` of `kubernetes_service(_v1)` (#1683)
* Attribute `load_balancer_class` of `kubernetes_service(_v1)` (#1683)
* Attribute `session_affinity_config` of `kubernetes_service(_v1)` (#1683)

IMPROVEMENTS:

* Update documentation and correct some errors (#1706, #1708)
* Fix security scan alerts (#1727, #1730, #1731)
* Attribute `topology_key` of `kubernetes_deployment(_v1)` marked as `Required` (#1736)

BUG FIXES:

* Fix `kubernetes_default_service_account` doesn't set the `automount_service_account_token` to `false` (#1247)
* Fix an issue when the imported `kubernetes_manifest` resource is replaced instead of getting updated (#1712)
* Fix provider crash when `image_pull_secret` of `kubernetes_service_account(_v1)` is `null`

## 2.11.0 (April 27, 2022)

NEW:

* Add a new resource `kubernetes_horizontal_pod_autoscaler_v2` (#1674)

IMPROVEMENTS:

* Add `ip_families` and `ip_family_policy` attributes to `kubernetes_service` (#1662)
* Handle `x-kubernetes-preserve-unknown-fields` type annotation from OpenAPI: changes to attributes of this type trigger whole resource recreation. (#1646)
* Upgrade terraform-plugin-mux to v0.6.0 (#1686)
* Add GitHub action for EKS acceptance tests (#1656)
* Add github action for acceptance tests using kind (#1691)

BUG FIXES:

* Fix conversion of big.Float to float64 in `kubernetes_manifest` (#1661)
* Fix identification of `int-or-string` type attributes to include 3rd party types defined by aggregated APIs (#1640)
* Fix not handling multiple `cluster_role_selectors` of `kubernetes_cluster_role(_v1)` (#1360)

## 2.10.0 (April 7, 2022)

NEW:

* Resource `kubernetes_labels` (#692)
* Resource `kubernetes_annotations` (#692)
* Resource `kubernetes_config_map_v1_data` (#723)
* Block `wait` with attribute `rollout` of `kubernetes_manifest` (#1549)
* Data source and resource attributes `app_protocol` of `kubernetes_service` (#1554)
* Attribute `container_resource` of resource `kubernetes_horizontal_pod_autoscaler_v2beta2` (#1637)

IMPROVEMENTS:

* Deprecate `wait_for` attribute in favor of `wait` block in `kubernetes_manifest` (#1549)
* Make attribute `rule` optional of `kubernetes_validating_webhook_configuration(_v1)` and `kubernetes_mutating_webhook_configuration(_v1)` (#1618, #1643)
* Update documentation and correct some errors (#1622, #1628, #1657, #1681)

BUG FIXES:

* Fix crash when multiple `match_expression` are used in `kubernetes_resource_quota` (#1561)
* Fix issue when in some circumstances changes of `seLinuxOptions.Type` doesn't reflect in the state file (#1650)
* Ignore service account volumes with `kube-api-access` prefix (#1663)

## 2.9.0 (March 17, 2022)

IMPROVEMENTS:

* Add attribute `csi` to pod spec (#1092)
* Add `kubernetes_resource` data source (#1548)
* `kubernetes_manifest` resource force the re-creation of the resource when either `apiVersion` or `kind` attributes change (#1593)
* Make attribute `http` of resource `kubernetes_ingress_v1` optional (#1613)
* Add a new attribute `seccomp_profile` to pod and container spec (#1617)
* Add additional check to resource `kubernetes_job_v1` when attributes `wait_for_completion` and `ttl_seconds_after_finished` are used together (#1619)
* Update documentation examples and correct some errors (#1597, #1611, #1612, #1626)

BUG FIXES:

* Fix logic of `wait_for_rollout` attribute of `kubernetes_deployment` (#1405)
* Fix fail when the provider cannot determine `default_secret_name` (#1634)

## 2.8.0 (February 09, 2022)

IMPROVEMENTS:

* Add mutating_webhook_configuration_v1 data source (#1423)
* Remove enabling experiment section (#1564)
* Update kubernetes dependencies (#1574)
* Update terraform-plugin-go and terraform-plugin-sdk (#1551)

BUG FIXES:

* Fix `panic: lists must only contain one type of element` errors on `kubernetes_manifest`
* Attribute `backend.service.port.name` in `kubernetes_ingress_v1` should be type String  (#1541)

## 2.7.1 (December 06, 2021)

BUG FIXES:
* Fix type-morphing of Map into Map (#1521)

## 2.7.0 (November 30, 2021)

IMPROVEMENTS:
* Add support for storage/v1
* Add support for certificates/v1
* Add support for networking/v1
* Add support for policy/v1
* Add `completion_mode` to job spec 
* Improve performance of `kubernetes_manifest` by reducing amount of API calls

BUG FIXES:
* Fix crash when container env block is empty 
* Fix invalid allowedHostPaths PodSecurityPolicy patch 
* Fix handling of "null" values on fields of `kubernetes_manifest` (#1478)

This release introduces version suffixes to the names of resources and datasources. See our [documentation page](https://registry.terraform.io/providers/hashicorp/kubernetes/latest/docs/guides/versioned-resources) for more details on this convention and the motivation behind it.   

## 2.6.1 (October 22, 2021)

BUG FIXES:
  * Fix import ID syntax in manifest import docs
  * Tolerate unknown values in "env" and "exec" provider attributes
  * Remove "beta" designation of the kubernetes_manifest from documentation

## 2.6.0 (October 19, 2021)

IMPROVEMENTS:
* kubernetes_manifest is now GA and enabled by default

BUG FIXES:
* kubernetes_manifest now correctly handles empty blocks as attribute values (#1352)
* kubernetes_manifest now correctly handles multiple CRDs with different number of schema versions (#1460)

## 2.5.1 (October 14, 2021)

IMPROVEMENTS:
* Allow setting kubernetes_job parallelism to zero (#1334)
* Add kubernetes_ingress_class resource (#1236)
* Add immutable field to kubernetes_secret (#1280)
* Add behavior field to horizontal_pod_autoscaler (#1030)
* Add proxy_url attribute to provider configuration block (#1441)

BUG FIXES:
* Always generate standard ObjectMeta for CRD types (#1418)
* Fix importing kubernetes_manifest resources (#1440)
* Fix documentation example for field_manager block (#1410)
* Fix kubernetes_job "No waiting" documentation example (#1383)
* Fix docs formatting for kubernetes_secret (#1434)

## 2.5.0 (September 14, 2021)

IMPROVEMENTS:
* Timeouts block on `kubernetes_manifest`
* `kubernetes_manifest` supports setting field_manager name and "force" mode
* `kubernetes_manifest` checks that resource exists before trying to create
* `kubernetes_manifest` supports "computed" attributtes
* `kubernetes_manifest` supports import operations

BUG FIXES:
* Fix typo in kubernetes_manifest documentation
* Document that kubernetes_manifest must be enabled in the provider block.
* Docs for ingress_class_name in kubernetes_ingress

## 2.4.1 (August 03, 2021)

HOTFIX:
* Fix kubernetes_manifest Terraform version constraint causing error on 0.12/0.13  ([#1345](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1345))

## 2.4.0 (August 02, 2021)

IMPROVEMENTS:
* Add `kubernetes_manifest` resource as experimental feature 
* Upgrade Terraform SDK to v2.7.0

## 2.3.2 (June 10, 2021)

BUG FIXES:
* Revert "Filter well known labels and annotations" ([#1298](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1298))

IMPROVEMENTS:
* docs/stateful_set: add import section ([#1287](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1287))


## 2.3.1 (June 03, 2021)

BUG FIXES:
* `cluster_ip` for `kubernetes_service` should support value `None` ([#1291](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1291))
* Remove `self_link` from metadata ([#1294](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1294))
* Add missing labels to fix "`kubernetes.io/metadata.name` always in plan" ([#1293](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1293))


## 2.3.0 (June 02, 2021)

BUG FIXES:
* Add missing annotations ([#1289](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1289))


IMPROVEMENTS:
* Datasource: `kubernetes_secret`: add `binary_data` attribute ([#1285](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1285))
* Add validations to `validating_webhook_configuration` ([#1279](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1279))
* Add validations to `mutating_webhook_configuration` ([#1278](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1278))
* Add validations to `storage_class` ([#1276](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1276))
* Add validations to container PodSpec ([#1275](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1275))
* Add validations to `service` ([#1273](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1273))
* Update EKS example to use two applies ([#1260](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1260))
* Resource `kubernetes_deployment`: allow changing strategy from `rolling` to `recreate` ([#1255](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1255))
* Filter well known labels and annotations ([#1253](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1253))
* Resource `kubernetes_resource_quota`: suppress diff for no-op changes ([#1251](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1251))
* Resource `kubernetes_deployment`: allow removing volume mount ([#1246](https://github.com/hashicorp/terraform-provider-kubernetes/pull/1246))

## 2.2.0 (May 12, 2021)

IMPROVEMENTS:
* Match specific tolerations to prevent diffs (#978)
* Update all go modules (#1240)
* Docs: fix broken links (#1041)
* Docs: fix typo in getting started guide (#1262)


## 2.1.0 (April 15, 2021)

BUG FIXES:
* Fix `kubernetes_cron_job` ForceNew when modifying `job_template` (#1212)
* Fix error returned by Create CSR (#1206)
* Fix `kubernetes_pod_disruption_budget`: `100%` now is a valid value (#1107)
* Fix perpetual diff in persistent volume claimRef (#1227)

IMPROVEMENTS:
* Add `binary_data` field to `kubernetes_secret` (#1228)
* Add support for setting the persistent volume claimRef (#1020)
* Add `secret_namespace` to `volume_source` `azure_file` (#1204)
* Docs: fix grammar in Network Policy (#1210)
* Docs: `kubernetes_cron_job` add link to Kubernetes reference (#1200)

## 2.0.3 (March 17, 2021)

BUG FIXES:

* Fix resource_field_ref schema for projected_volume (#1189)
* Add diff suppression to persistent_volume and persistent_volume_claim (#1145)
* Remove error for missing kubeconfig, to allow generating it at apply time (#1142)

IMPROVEMENTS:

* Support topologySpreadConstraint in pod spec schema (#1022)
* Wait for kubernetes_ingress to be deleted (#1143)
* Improve docs for configuring the provider (#1132)
* Update docs to reflect Kubernetes service status attribute (#1148)

## 2.0.2 (February 02, 2021)

BUG FIXES:
* Read operation should set resource id to null if not found (#1136)

IMPROVEMENTS:
* Add service timeouts docs (#963)

## 2.0.1 (January 22, 2021)

BUG FIXES:
* Resources state migration should migrate empty array (#1124)

IMPROVEMENTS:
* Update docs to reflect new schema for `load_balancer_ingress` (#1123)

## 2.0.0 (January 21, 2021)

BREAKING CHANGES:
* Replace support for `KUBECONFIG` environment variable with `KUBE_CONFIG_PATH` (#1052)
* Remove `load_config_file` attribute from provider block (#1052)
* Remove default of `~/.kube/config` for `config_path` (#1052)
* Update Terraform SDK to v2 (#1027) 
* Restructure service and ingress to match K8s API (#1071)
* Normalize `automount_service_account_token` to be in line with the K8s API (#1054)
* Normalize `enable_service_links` to be in line with the K8s API (#1074)
* Normalize wait defaults across Deployment, DaemonSet, StatefulSet, Service, Ingress, and Job (#1053)
* Change resources requests and limits to TypeMap (#1065)

FEATURES:
* Add timeout argument to kubernetes_stateful_set (#1047)
* Add divisor to resource_field_ref (#1063)
* Add ingressClassName as field in Ingress manifest (#1057)

BUG FIXES:
* Fix typo in Job error message (#1048)
* Fix assertion in TestAccKubernetesPersistentVolume_hostPath_nodeAffinty (#1067)
* Fix service load balancer crash (#1070)
* Fix `cronJob.ttl_seconds_after_finished` causing requests to fail even without value specified (#929)
* Fix perpetual diff when using Pod resource with `automount_service_account_token=true` (#1085)
* Fix perpetual diff in StatefulSet when `update_strategy` is not specified (#1088)
* Fix delete/recreate when updating `init_containers` (#951)
* Fix delete/recreate of Jobs when updating mutable fields (#1074)

IMPROVEMENTS:
* Add upgrade test for daemonset (#1064)
* Add `kube_config_paths` to provider block (#1052)

## 1.13.3 (October 27, 2020)

FEATURES:

* Add support for readiness_gate on Pod spec (#811)
* Add Azure Managed disk to PV resource (#202)
* Add support for enable_service_links to the pod specification (#975)

BUG FIXES:

* Fix annotation diffs on affinity tests (#993)
* Fix api_group requirement in cluster_role_binding and role_binding (#1024)
* Fix service test leaking ELBs (#947)
* Fix annotation diffs on affinity tests (#993)
* Fix job documentation
* Fix build on macOS (#1045) and windows/386

IMPROVEMENTS:

* Update Go dependencies (#968)
* Update acceptance tests for tfproviderlint (#887)
* Refactor Typhoon test configuration to allow selection of Kubernetes version (#992)
* Update Pull Request Lifecycle docs (#1032)
* CI checks for docs website (registry migration) (#953)

## 1.13.2 (September 10, 2020)

BUG FIXES:

* Fix spurious forced replacement in empty_dir volume (#985)
* Fix reported replica count when waiting for Deployment rollout (#998)
* health_check_port_node should force replacement (#986)
* Don't force replacement StatefulSet / Deployment when affinity rule selectors change (#755)

IMPROVEMENTS:

* Wait for `kubernetes_service` to be deleted
* Updates to CONTRIBUTING.md and PULL_REQUESTS.md

## 1.13.1 (September 03, 2020)

BUG FIXES:
* Fix crash when size_limit is not present on empty_dir volume (#983)

## 1.13.0 (September 02, 2020)

FEATURES:

* Add resource `CertificateSigningRequest` (#922)
* Add resource `default_service_account` (#876)


IMPROVEMENTS:

* Allow in-place update of PVC's storage request (#957)
* Add sysctl support to pod spec (#938)
* Add ability to wait for deployment to delete (#937)
* Add support for `aggregation_rule` to `cluster_role` resource (#911)
* Add `health_check_node_port` to Service resource (#908)
* Add support for `size_limit` for `empty_dir` block (#912)
* Add support for volume mode (#939)
* Add projected volumes in pod_spec (#907)
* Add termination_message_policy to container schema (#847)

BUG FIXES:

* Recreate Storage Class on VolumeBindingMode update (#757)
* Fix url attribute in admissionregistration client_config.service block (#959)
* Fix crash when deferencing nil pointer in v1beta1.IngressRule (#967)

## 1.12.0 (July 30, 2020)

BUG FIXES:

* Fix crash in `resource_kubernetes_pod_security_policy` attribute `host_ports` (#931)

IMPROVEMENTS:

* Add `wait_for_rollout` to `kubernetes_deployment` resource (#863)
* Add `wait_for_rollout` to `kubernetes_stateful_set` resource (#605)

## 1.11.4 (July 21, 2020)

IMPROVEMENTS:

* Add resource for CSIDriver (#825)
* Add resource for Pod Security Policies (#861)
* Add data source for Pod and PVC (#786)
* Add support for CSI volume type in persistent_volume resource (#817)
* Add Kubernetes Job `wait_for_completion` functionality (#625)
* Support `optional` flag for ConfigMap mounted as volume (#823)
* Add specific error message when failing to load provider config (#780)
* Support `optional` on env valueFrom for secret key/configmap key (#824)
* Skip tests for CSIDriver if cluster version is less than 1.16
* Allow `ttl_seconds_after_finished = 0` in `kubernetes_job` resource (#849)
* Set service block to `optional` for webhook configurations (#902)

## 1.11.3 (May 20, 2020)

IMPROVEMENTS:

* Add data source for ingress (#514)
* Add data sources for namespaces (#613)

## 1.11.2 (May 06, 2020)

IMPROVEMENTS:

* Add data source for config map (#76)
* Add data source for service account (#523)
* Add resource for ValidatingWebHookConfiguration and MutatingWebhookConfiguration (#791)

BUG FIXES:
* Update Go module versions to work with Go 1.13

## 1.11.1 (February 28, 2020)

IMPROVEMENTS:

* Bump provider SDK to v1.7.0

BUG FIXES:

* Defer client initialization to improve resilience (#759)

## 1.11.0 (February 10, 2020)

IMPROVEMENTS:

 * Add `mount_options` attribute to `kubernetes_persistent_volume` and `kubernetes_storage_class`
 * Refactor client config initialization and fix in-cluster config (#679) (#497)

BUG FIXES:

 * Do not force base64 encoding for the `ca_bundle` on `kubernetes_api_service` (#679)
 * Allow 3s age gap between `service account` and `secret` [(issue)](https://github.com/hashicorp/terraform-provider-kubernetes/pull/377#issuecomment-540126765)
 * Add `load_config_file = false` to documented provider configurations
 * Add support for `startup_probe` on container spec
 * Fix (cluster-)role bindings and rules updates (#713)
 * Fix namespacing issues on kubernetes_priority_class (#680) **See [comment](https://github.com/hashicorp/terraform-provider-kubernetes/pull/682#issuecomment-576475875) on backward compatibility**
  * Documentation fixes

## 1.10.0 (November 08, 2019)

FEATURES:

* New resource: `kubernetes_pod_disruption_budget` (#644 / PR #338)
* New resource: `kubernetes_priority_class` (PR #495)

IMPROVEMENTS:

* Add `mount_propagation` attribute to container volume mount
* Add support for `.spec.service.port` to `kubernetes_api_service` (#665)
* Update `k8s.io/client-go` to v12
* Set option to cascade delete job resources (#534 / PR #635)
* Support in-cluster configuration with service accounts (PR #497)
* Parametrize all existing timeout values (PR #607)
* Enable HTTP requests/responses tracing in debug mode (PR #630)

BUG FIXES:

* Do not set default namespace for replication controller and deployment pod templates (#275)
* Updated host_alias property name to host_aliases (PR #670)
* Docs - updated all broken and commit-specific Kubernetes links to point to master branch (PR #626)
* Allow 0 for `backoff_limit` on `kubernetes_job` (PR #632)

## 1.9.0 (August 22, 2019)

FEATURES:

* New resource: `kubernetes_api_service` (PR #487)

IMPROVEMENTS:

* Add `type` attribute to volume hostPath (#358)
* Configurable delete timeout for `kubernetes_namespace` resource

BUG FIXES:

* Allow all values for deployment rolling update config (PR #587)
* Align validation of `role_binding` and `cluster_role_binding` names to Kubernetes rules (PR #583)

## 1.8.1 (July 19, 2019)

FEATURES:

* Add support for tolerations to Pod and Pod template (PR #448).

IMPROVEMENTS:

* Update getting started guide to Terraform 0.12 syntax (PR #544).

BUG FIXES:

* Align validation rules for names of Role and ClusterRole to Kubernetes (PR #551).
* Allow non-negative replicas in kubernetes_stateful_set (PR #527).
* Fix 'working_dir' attribute on Pod containers (PR #539).

## 1.8.0 (July 02, 2019)

FEATURES:

* New resources: `kubernetes_job` and `kubernetes_cron_job`

IMPROVEMENTS:

* Add `automount_service_account_token` attribute to the Pod spec (PR #261)
* Add `share_process_namespace` attribute to the Pod spec (PR #516)
* Update Terraform SDK to v0.12.3
* Enable Renovate to keep package dependencies up to date.

BUG FIXES:

* Fix waiting for Deployments to finish (PR #502)
* Adapt examples to Terraform 0.12 syntax
* Documentation updates and fixes

## 1.7.0 (May 22, 2019)

FEATURES:

* Add support of client-go credential plugins in auth (#396)
* Add kubernetes_ingress resource (closes #14) (#417)

IMPROVEMENTS:

* Add `affinity` (Pod affinity rules) attribute to Pod and PodTemplate spec
* Add support for `binary_data` to kubernetes_config_map (#400)
* Add `run_as_group` to container security context attribute (#414)
* Add `local` attribute `persistent_volume_source` docs
* Add `external_traffic_policy` to `kubernetes_service`
* Allow `max_unavailable` and `max_surge` to be 0 on `kubernetes_deployment`

BUG FIXES:

* Fix docs typo: `kubernetes_service` takes `target_port` not `targetPort` (#409)
* Fix links to timeouts documentation for terraform 0.12+ (#406)
* Link Endpoints resource into sidebar (#431)
* Add doc examples for container health probes.
* Don’t prevent use of kubernetes.io annotation keys

## 1.6.2 (April 18, 2019)

BUG FIXES:

* Fix to release metadata to register the provider as compatible with Terraform 0.12.

## 1.6.1 (April 18, 2019)

IMPROVEMENTS:

* Updated the Terraform SDK to support the upcoming Terraform version 0.12.

UPGRADE NOTES:

* On volume source blocks, the `mode` and `default_mode` attributes are now of type string
  and will produce a diff on the first run with state coming from Terraform 0.11.x and lower.
  Also, `default_mode` now defaults to 0644 when not set, in accordance with Kubernetes API docs.
  This will also produce a diff when applied against state from Terraform 0.11.x and lower
  (where it was implicitly 0). Subsequent applies should behave as expected.

## 1.6.0 (April 17, 2019)

FEATURES:

* New resource: `kubernetes_endpoints` (#167)

IMPROVEMENTS:

* Add support for importing `kubernetes_service_account` resources.
* Add validation for `strategy` attribute on `kubernetes_daemonset` and `kubernetes_deployment`
* Add `allow_volume_expansion` attribute to `kubernetes_storage_class` resource.
* Add `host_aliases` attribute to Pod spec and Pod templates.
* Add support for `dns_config` attribute on Pods and Pod templates.
* Mark `node_affinity` attribute on PV as Computed to support server populated values.
* Wait for PVs to finish deleting.
* Documentation now mentions acceptance of beta Kubernetes resources.

BUG FIXES:

* Fix detection of default token secret (#349)
* Fix unexpected diffs on `kubernetes_network_policy` when `namespace_selector` is empty (#310)
* Fix crashes on empty node_affinity / node_selector_term / match_expressions (#394)
* Make entire Pod template updatable (#384)

## 1.5.2 (February 28, 2019)

BUG FIXES:
* Fix `api_group` attribute attribute of RBAC subjects. (#331)

## 1.5.1 (February 18, 2019)

FEATURES:
* New resources: DaemonSet and ClusterRole (#229)

IMPROVEMENTS:
* Add test infrastructure for AKS and EKS (#291)
* Add `publish_not_ready_addresses` to `kubernetes_service` (#306)
* Populate `default_secret` for Service Account when multiple secrets are present (#281)

BUG FIXES:
* Declare `env` argument type correctly in Pod config (#304)
* Fix service datasource after #306 broke it (#313)
* Fix docs correcting `automount_service_account_token` location for Service Acount (#278)
* Fix docs typo (#279)

## 1.5.0 (January 14, 2019)

FEATURES:

* **New Resource:** `kubernetes_network_policy` ([#118](https://github.com/hashicorp/terraform-provider-kubernetes/issues/118))
* **New Resource:** `kubernetes_role`
* **New Resource:** `kubernetes_role_binding`
* **New Datasource:** `kubernetes_secret datasource` ([#241](https://github.com/hashicorp/terraform-provider-kubernetes/issues/241))


IMPROVEMENTS:

* `resource/kubernetes_deployment`, `resource/kubernetes_pod`, `resource/kubernetes_replication_controller`, `resource/kubernetes_stateful_set`: Add `allow_privilege_escalation` to container security contexts attributes ([#249](https://github.com/hashicorp/terraform-provider-kubernetes/issues/249))
* Add pod metadata to replication controller spec template ([#193](https://github.com/hashicorp/terraform-provider-kubernetes/issues/193))
* Add support for `volume_binding_mode` attribute in `kubernetes_storage_class`
* Add `node_affinity` attribute to persistent volumes.
* Add support for `local` type persistent volumes.
* Upgrade to Go 1.11 + Go modules

BUG FIXES:

* `resource/kubernetes_stateful_set`: Fix updates of stateful set images ([#252](https://github.com/hashicorp/terraform-provider-kubernetes/issues/252))

## 1.4.0 (November 29, 2018)

FEATURES:

* **New Resource:** `kubernetes_stateful_set` ([#100](https://github.com/hashicorp/terraform-provider-kubernetes/issues/100))

IMPROVEMENTS:

* `resource/kubernetes_storage_class`: Add ReclaimPolicy attribute
* `resource/kubernetes_service_account`: Allow automount service account token

BUG FIXES:

* Fix waiting for Deployment rollout status ([#210](https://github.com/hashicorp/terraform-provider-kubernetes/issues/210))

## 1.3.0 (October 23, 2018)

FEATURES:

* **New Resource:** `kubernetes_cluster_role_binding` ([#73](https://github.com/hashicorp/terraform-provider-kubernetes/issues/73))
* **New Resource:** `kubernetes_deployment` ([#101](https://github.com/hashicorp/terraform-provider-kubernetes/issues/101))

IMPROVEMENTS:

* Update Kubernetes client library to 1.10 ([#162](https://github.com/hashicorp/terraform-provider-kubernetes/issues/162))
* Add support for `env_from` on container definitions ([#82](https://github.com/hashicorp/terraform-provider-kubernetes/issues/82))

## 1.2.0 (August 15, 2018)

IMPROVEMENTS:

* resource/kubernetes_pod: Add timeout to pod resource create and delete ([#151](https://github.com/hashicorp/terraform-provider-kubernetes/issues/151))
* resource/kubernetes_pod: Add support for init containers ([#156](https://github.com/hashicorp/terraform-provider-kubernetes/issues/156))

BUG FIXES:

* name label: All name labels will now allow DNS1123 subdomain format ex: `my.label123` ([#152](https://github.com/hashicorp/terraform-provider-kubernetes/issues/152))
* resource/kubernetes_service: Switch targetPort to string ([#154](https://github.com/hashicorp/terraform-provider-kubernetes/issues/154))
* data/kubernetes_service: Switch targetPort to string ([#159](https://github.com/hashicorp/terraform-provider-kubernetes/issues/159))
* resource/kubernetes_pod: env var value change forces new pod ([#155](https://github.com/hashicorp/terraform-provider-kubernetes/issues/155))
* Fix example in docs for an image pull secret ([#165](https://github.com/hashicorp/terraform-provider-kubernetes/issues/165))

## 1.1.0 (March 23, 2018)

NOTES:

* provider: Client library updated to support Kubernetes `1.7`

IMPROVEMENTS:

* resource/kubernetes_persistent_volume_claim: Improve event log polling for warnings ([#125](https://github.com/hashicorp/terraform-provider-kubernetes/issues/125))
* resource/kubernetes_persistent_volume: Add support for `storage_class_name` ([#111](https://github.com/hashicorp/terraform-provider-kubernetes/issues/111))

BUG FIXES:

* resource/kubernetes_secret: Prevent binary data corruption ([#103](https://github.com/hashicorp/terraform-provider-kubernetes/issues/103))
* resource/kubernetes_persistent_volume: Update `persistent_volume_reclaim_policy` correctly ([#111](https://github.com/hashicorp/terraform-provider-kubernetes/issues/111))
* resource/kubernetes_service: Update external_ips correctly on K8S 1.8+ ([#127](https://github.com/hashicorp/terraform-provider-kubernetes/issues/127))
* resource/kubernetes_*: Fix adding labels/annotations to resources when those were empty ([#116](https://github.com/hashicorp/terraform-provider-kubernetes/issues/116))
* resource/kubernetes_*: Treat non-string label values as invalid ([#135](https://github.com/hashicorp/terraform-provider-kubernetes/issues/135))
* resource/kubernetes_config_map: Fix adding `data` when it was empty ([#116](https://github.com/hashicorp/terraform-provider-kubernetes/issues/116))
* resource/kubernetes_secret: Fix adding `data` when it was empty ([#116](https://github.com/hashicorp/terraform-provider-kubernetes/issues/116))
* resource/kubernetes_limit_range: Avoid spurious diff when spec is empty ([#132](https://github.com/hashicorp/terraform-provider-kubernetes/issues/132))
* resource/kubernetes_persistent_volume: Use correct operation when updating `persistent_volume_source` (`1.8`) ([#133](https://github.com/hashicorp/terraform-provider-kubernetes/issues/133))
* resource/kubernetes_persistent_volume: Mark persistent_volume_source as ForceNew on `1.9+` ([#139](https://github.com/hashicorp/terraform-provider-kubernetes/issues/139))
* resource/kubernetes_pod: Bump deletion timeout to 5 mins ([#136](https://github.com/hashicorp/terraform-provider-kubernetes/issues/136))

## 1.0.1 (November 13, 2017)

BUG FIXES:

* resource/pod: Avoid crash in reading `spec.container.security_context` `capability` ([#53](https://github.com/hashicorp/terraform-provider-kubernetes/issues/53))
* resource/replication_controller: Avoid crash in reading `template.container.security_context` `capability` ([#53](https://github.com/hashicorp/terraform-provider-kubernetes/issues/53))
* resource/service: Make spec.port.target_port optional ([#69](https://github.com/hashicorp/terraform-provider-kubernetes/issues/69))
* resource/pod: Fix `mode` conversion in `config_map` volume items ([#83](https://github.com/hashicorp/terraform-provider-kubernetes/issues/83))
* resource/replication_controller: Fix `mode` conversion in `config_map` volume items ([#83](https://github.com/hashicorp/terraform-provider-kubernetes/issues/83))

## 1.0.0 (August 18, 2017)

IMPROVEMENTS:

* resource/kubernetes_pod: Add support for `default_mode`, `items` and `optional` in Secret Volume ([#44](https://github.com/hashicorp/terraform-provider-kubernetes/issues/44))
* resource/kubernetes_replication_controller: Add support for `default_mode`, `items` and `optional` in Secret Volume ([#44](https://github.com/hashicorp/terraform-provider-kubernetes/issues/44))

BUG FIXES:

* resource/kubernetes_pod: Respect previously ignored `node_selectors` field ([#42](https://github.com/hashicorp/terraform-provider-kubernetes/issues/42))
* resource/kubernetes_pod: Represent update-ability of spec correctly ([#49](https://github.com/hashicorp/terraform-provider-kubernetes/issues/49))
* resource/kubernetes_replication_controller: Respect previously ignored `node_selectors` field ([#42](https://github.com/hashicorp/terraform-provider-kubernetes/issues/42))
* all namespaced resources: Avoid crash when importing invalid ID ([#46](https://github.com/hashicorp/terraform-provider-kubernetes/issues/46))
* meta: Treat internal k8s annotations as invalid #50

## 0.1.2 (August 04, 2017)

FEATURES:

* **New Resource:** `kubernetes_storage_class` ([#22](https://github.com/hashicorp/terraform-provider-kubernetes/issues/22))
* **New Data Source:** `kubernetes_service` ([#23](https://github.com/hashicorp/terraform-provider-kubernetes/issues/23))
* **New Data Source:** `kubernetes_storage_class` ([#33](https://github.com/hashicorp/terraform-provider-kubernetes/issues/33))

IMPROVEMENTS: 

* provider: Add support of token in auth ([#35](https://github.com/hashicorp/terraform-provider-kubernetes/issues/35))
* provider: Add switch to disable loading file config (`load_config_file`) ([#36](https://github.com/hashicorp/terraform-provider-kubernetes/issues/36))

BUG FIXES:

* resource/kubernetes_service: Make port field optional ([#27](https://github.com/hashicorp/terraform-provider-kubernetes/issues/27))
* all resources: Escape '/' in JSON Patch path correctly ([#40](https://github.com/hashicorp/terraform-provider-kubernetes/issues/40))

## 0.1.1 (July 05, 2017)

FEATURES:

* **New Resource:** `kubernetes_replication_controller` ([#9](https://github.com/hashicorp/terraform-provider-kubernetes/issues/9))
* **New Resource:** `kubernetes_service_account` ([#17](https://github.com/hashicorp/terraform-provider-kubernetes/issues/17))

IMPROVEMENTS:

* resource/kubernetes_service: Wait for LoadBalancer ingress ([#12](https://github.com/hashicorp/terraform-provider-kubernetes/issues/12))
* resource/persistent_volume_claim: Expose last warnings from the eventlog ([#16](https://github.com/hashicorp/terraform-provider-kubernetes/issues/16))
* resource/pod: Expose last warnings from the eventlog ([#16](https://github.com/hashicorp/terraform-provider-kubernetes/issues/16))
* resource/service: Expose last warnings from the eventlog ([#16](https://github.com/hashicorp/terraform-provider-kubernetes/issues/16))

BUG FIXES:

* Register auth plugins (gcp, oidc) automatically ([#6](https://github.com/hashicorp/terraform-provider-kubernetes/issues/6))
* resource/pod: Fix a crash caused by wrong field name (config map volume source) ([#19](https://github.com/hashicorp/terraform-provider-kubernetes/issues/19))
* resource/pod: Add validation for `default_mode` (mode bits) ([#19](https://github.com/hashicorp/terraform-provider-kubernetes/issues/19))

## 0.1.0 (June 20, 2017)

FEATURES:

* **New Resource:** `kubernetes_pod` [[#13571](https://github.com/hashicorp/terraform-provider-kubernetes/issues/13571)](https://github.com/hashicorp/terraform/pull/13571)
