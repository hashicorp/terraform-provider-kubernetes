---
subcategory: ""
page_title: "Kubernetes: Upgrade Guide for Kubernetes Provider v4.0.0"
description: |-
  This guide covers the changes introduced in v4.0.0 of the Kubernetes provider and what you may need to do to upgrade your configuration.
---

# Upgrading to v4.0.0 of the Kubernetes provider

Version 4.0.0 migrates 17 managed resources to the [Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework) and removes `kubernetes_horizontal_pod_autoscaler_v2beta2`.

## Who is affected

**Back up every workspace whose state contains any resource in the table below**, even if its configuration needs no edits. All 17 keep their resource addresses and upgrade existing state in place: no `moved` block or re-import is needed if you already use the listed type.

| Migrated resources | What to check in your configuration |
| --- | --- |
| `kubernetes_deployment_v1`, `kubernetes_daemon_set_v1`, `kubernetes_stateful_set_v1`, `kubernetes_pod_v1`, `kubernetes_job_v1`, `kubernetes_cron_job_v1` | These six workloads share a Pod spec. See [Configuration syntax changes](#configuration-syntax-changes) for the affected blocks, references, and `ignore_changes` paths. |
| [`kubernetes_service_v1`](../resources/service_v1.md#framework-migration-session-affinity-syntax) | `session_affinity_config` and `client_ip` become objects. Omit arguments that use empty or zero values to request API allocation. |
| [`kubernetes_horizontal_pod_autoscaler_v2`](../resources/horizontal_pod_autoscaler_v2.md#upgrading-from-version-3x) | `metric` becomes a list of objects and `behavior` becomes an object. |
| [`kubernetes_ingress_v1`](../resources/ingress_v1.md#migration-to-plugin-framework), [`kubernetes_ingress_class_v1`](../resources/ingress_class_v1.md#migration-to-plugin-framework), [`kubernetes_network_policy_v1`](../resources/network_policy_v1.md#migration-to-plugin-framework) | Review the resource-specific changes to backends, paths, parameters, and selectors. |
| [`kubernetes_pod_disruption_budget_v1`](../resources/pod_disruption_budget_v1.md#upgrading-the-provider) | Use `selector = { ... }` and a list of objects for `match_expressions`. |
| [`kubernetes_persistent_volume_v1`](../resources/persistent_volume_v1.md#upgrading-from-provider-3x), [`kubernetes_persistent_volume_claim_v1`](../resources/persistent_volume_claim_v1.md#upgrading-from-provider-3x) | On a PV, `claim_ref` becomes an object. PVC block syntax stays the same, but the newer state format also applies to PVCs. A new PVC with `storage_class_name = ""` gets no storage class instead of the cluster default. |
| [`kubernetes_mutating_webhook_configuration_v1`](../resources/mutating_webhook_configuration_v1.md#upgrading-from-provider-3x), [`kubernetes_validating_webhook_configuration_v1`](../resources/validating_webhook_configuration_v1.md#upgrading-from-provider-3x) | Configuration syntax stays the same. Null entries in `labels`, `annotations` and a selector's `match_labels` are rejected. An empty `namespace_selector {}` or `object_selector {}` block is kept in state instead of being planned again after every apply. The deprecated `kubernetes_mutating_webhook_configuration` and `kubernetes_validating_webhook_configuration` types can be moved with a `moved` block. |
| [`kubernetes_token_request_v1`](../resources/token_request_v1.md#upgrading-the-provider) | **Breaking:** block syntax is rejected. Use `spec = [{ ... }]` and `bound_object_ref = [{ ... }]`, and `null` rather than `[]` in place of a `dynamic` block. References such as `spec[0].audiences` do not change. |

If your configuration or state uses the removed `kubernetes_horizontal_pod_autoscaler_v2beta2` type, also back up that workspace and follow [Moving from HPA v2beta2](#moving-from-hpa-v2beta2).

When upgrading from 2.x, also follow the [v3 upgrade guide](v3-upgrade-guide.md).

## Upgrade checklist

1. **Start from an empty plan.** With your current 3.x provider, run `terraform plan` and confirm that it shows no changes. Resolve any drift or pending changes first.
2. **Back up state before upgrading.** Once 4.0 writes an instance of any of the 17 migrated types to state, provider 3.x cannot read that instance's state. To roll back, restore the pre-upgrade backup as well as the previous configuration and provider version. Pinning 3.x alone is not enough.
3. **Update the configuration.** Follow the guidance for your resource types [above](#who-is-affected), keeping the intended values unchanged, and update the provider version constraint:

    ```terraform
    terraform {
      required_providers {
        kubernetes = {
          source  = "hashicorp/kubernetes"
          version = "~> 4.0"
        }
      }
    }
    ```

4. **Install the provider.** Run `terraform init -upgrade`. Recreate saved plans after upgrading the provider and configuration.
5. **Review the plan.** Run `terraform validate` and `terraform plan`. A syntax-only change should not modify a Kubernetes object. Some resources can show a one-time in-place update that changes only Terraform state. Investigate any replacement before applying, especially for bound volumes and claims. Run this first plan without `-target`: until a resource's state has been upgraded, a targeted plan warns `Failed to decode resource from state` for the resources it skips.
6. **Apply and confirm.** Apply the reviewed plan, then run `terraform plan` again and confirm that it is empty.

Test the upgrade in a non-production workspace first, and repeat these steps for each workspace.

## Moving from HPA v2beta2

If you already use `kubernetes_horizontal_pod_autoscaler_v2`, skip this move. If you use `kubernetes_horizontal_pod_autoscaler_v2beta2`, change the resource type to `kubernetes_horizontal_pod_autoscaler_v2`, update its [configuration syntax](../resources/horizontal_pod_autoscaler_v2.md#upgrading-from-version-3x) and any references to the old address. With Terraform 1.8 or later, include a `moved` block in the same change so Terraform keeps the existing autoscaler:

```terraform
moved {
  from = kubernetes_horizontal_pod_autoscaler_v2beta2.example
  to   = kubernetes_horizontal_pod_autoscaler_v2.example
}
```

Use your resource's actual addresses. Confirm the plan reports a move, not a destroy and create.

## Configuration syntax changes

The following changes apply to the **six workload resources** in the first row of the table above. For the other migrated types, use the linked resource guides.

These workload arguments change from 3.x nested blocks to attributes assigned with `=`:

| Argument | Resources | v4 value |
| --- | --- | --- |
| `resources` in `container` and `init_container` | All six | One object |
| `strategy` and its nested `rolling_update` | Deployment, DaemonSet | One object each |
| `persistent_volume_claim_retention_policy` | StatefulSet | One object |
| JobSpec `selector` | Job, CronJob | One object |
| `image_pull_secrets` and `readiness_gate` in the pod spec | All six | List of objects |
| `selector.match_expressions` | Job, CronJob | List of objects |

For each object argument, change `name { ... }` to `name = { ... }`. Omit the argument or set it to `null` to leave it unset. An empty object `{}` is valid; an empty list `[]` is the wrong type. Maps such as `limits`, `requests` and `match_labels` stay maps, and expression `values` stays a set of strings.

In `.tf.json` configuration, use the object form `"resources": { ... }`; the array form `"resources": [{ ... }]` is rejected.

The repeated `image_pull_secrets` and `readiness_gate` arguments require a nonempty list when configured. Omit them or use `null` instead of `[]`. `match_expressions = []` is allowed.

The object fields also change shape in state. Update references, `ignore_changes` child paths and module types as described in [References and module interfaces](#references-and-module-interfaces).

All other blocks keep their block syntax, including `metadata`, `spec`, `template`, `container`, `volume`, `affinity`, the StatefulSet `update_strategy` and `volume_claim_template` (and the `resources` and `selector` blocks inside a claim template), the Job `pod_failure_policy`, and selectors inside affinity and topology spread terms.

### Pod spec arguments

These changes apply to the pod spec of every resource: `spec` for a Pod, `spec.template.spec` for a Deployment, DaemonSet, StatefulSet or Job, and `spec.job_template.spec.template.spec` for a CronJob.

Container and init container resources, before:

```terraform
container {
  name  = "app"
  image = "nginx:1.27"

  resources {
    limits = {
      cpu    = "500m"
      memory = "512Mi"
    }
    requests = {
      cpu    = "250m"
      memory = "128Mi"
    }
  }
}
```

After:

```terraform
container {
  name  = "app"
  image = "nginx:1.27"

  resources = {
    limits = {
      cpu    = "500m"
      memory = "512Mi"
    }
    requests = {
      cpu    = "250m"
      memory = "128Mi"
    }
  }
}
```

Make the same change in every `init_container`. Replace an empty `resources {}` block with `resources = {}`. Omitted `limits` and `requests` can keep their prior or API-computed values; use an explicit empty map, such as `limits = {}`, when you intend to clear that map.

Image pull secrets and readiness gates, before:

```terraform
image_pull_secrets {
  name = "registry-credentials"
}

readiness_gate {
  condition_type = "example.com/ready"
}
```

After:

```terraform
image_pull_secrets = [{
  name = "registry-credentials"
}]

readiness_gate = [{
  condition_type = "example.com/ready"
}]
```

### Dynamic blocks and conditional values

A `dynamic` block cannot generate one of the changed arguments. For an object argument, assign a nullable object directly:

```terraform
resources = var.container_resources
```

To conditionally set the object:

```terraform
resources = var.configure_resources ? var.container_resources : null
```

For a repeated argument, use a list expression and preserve the original order:

```terraform
image_pull_secrets = length(var.image_pull_secret_names) == 0 ? null : [
  for name in var.image_pull_secret_names : {
    name = name
  }
]
```

`dynamic` blocks for unchanged blocks, such as `container` or `volume`, remain valid.

### References and module interfaces

Remove only the indexes belonging to the converted objects. Keep indexes on enclosing blocks and real collections.

Before:

```terraform
output "cpu_limit" {
  value = kubernetes_deployment_v1.example.spec[0].template[0].spec[0].container[0].resources[0].limits["cpu"]
}
```

After:

```terraform
output "cpu_limit" {
  value = kubernetes_deployment_v1.example.spec[0].template[0].spec[0].container[0].resources.limits["cpu"]
}
```

Apply the same change to selected `strategy`, `rolling_update`, retention-policy and JobSpec `selector` references. For example, `spec[0].strategy[0].rolling_update[0].max_surge` becomes `spec[0].strategy.rolling_update.max_surge`. Deployment, DaemonSet and StatefulSet selectors retain their `[0]` because they remain blocks.

Terraform reports stale references a few at a time, so fixing them one error at a time can take several rounds. Instead, search the configuration and its modules for each converted name followed by `[0]` or `.0.`, such as `resources[0]` and `strategy.0.`.

Child paths in `lifecycle.ignore_changes` need the same edit. For a Deployment, this 3.x path:

```terraform
lifecycle {
  ignore_changes = [spec[0].template[0].spec[0].container[0].resources[0].limits]
}
```

becomes:

```terraform
lifecycle {
  ignore_changes = [spec[0].template[0].spec[0].container[0].resources.limits]
}
```

A path that ignores the entire `resources` argument keeps its existing spelling.

Module variables that expose the complete singleton value change from `list(object(...))` to `object(...)`. For example, replace this interface:

```terraform
variable "container_resources" {
  type = list(object({
    limits   = map(string)
    requests = map(string)
  }))
  default = null
}
```

with:

```terraform
variable "container_resources" {
  type = object({
    limits   = optional(map(string))
    requests = optional(map(string))
  })
  default = null
}
```

Optional object attributes require Terraform 1.3 or later. On earlier versions, keep both fields as `map(string)` and pass `null` for an omitted map.

Update callers to pass an object or `null`, and update outputs and downstream consumers that expect a singleton list. Terraform's state upgrade does not rewrite configuration, module interfaces or remote-state consumers.

### kubernetes_deployment_v1

Changed arguments: `spec.strategy`, `spec.strategy.rolling_update`, and the pod spec arguments under `spec.template.spec`.

Before:

```terraform
strategy {
  type = "RollingUpdate"

  rolling_update {
    max_surge       = "25%"
    max_unavailable = "25%"
  }
}
```

After:

```terraform
strategy = {
  type = "RollingUpdate"
  rolling_update = {
    max_surge       = "25%"
    max_unavailable = "25%"
  }
}
```

`rolling_update` cannot be set with the `Recreate` strategy: Kubernetes rejects the combination, and the provider reports it during planning. Omitting `strategy` keeps the prior or API-computed strategy. Setting `strategy = {}` selects the default `RollingUpdate`, so it changes an existing `Recreate` strategy.

### kubernetes_daemon_set_v1

Changed arguments: `spec.strategy`, `spec.strategy.rolling_update`, and the pod spec arguments under `spec.template.spec`.

Before:

```terraform
strategy {
  type = "RollingUpdate"

  rolling_update {
    max_surge       = "0"
    max_unavailable = "1"
  }
}
```

After:

```terraform
strategy = {
  type = "RollingUpdate"
  rolling_update = {
    max_surge       = "0"
    max_unavailable = "1"
  }
}
```

Keep the DaemonSet's own values; its defaults (`max_surge = "0"`, `max_unavailable = "1"`) differ from a Deployment's. `rolling_update` can be set with the `OnDelete` strategy; Kubernetes stores it and uses it once the strategy is `RollingUpdate`. When it is omitted with `OnDelete`, its value is `null`. Setting `strategy = {}` selects `RollingUpdate`, including when the existing strategy is `OnDelete`; omitting it keeps the prior or API-computed strategy.

### kubernetes_stateful_set_v1

Changed arguments: `spec.persistent_volume_claim_retention_policy`, and the pod spec arguments under `spec.template.spec`.

Before:

```terraform
persistent_volume_claim_retention_policy {
  when_deleted = "Delete"
  when_scaled  = "Retain"
}
```

After:

```terraform
persistent_volume_claim_retention_policy = {
  when_deleted = "Delete"
  when_scaled  = "Retain"
}
```

`persistent_volume_claim_retention_policy = {}` selects `Retain` for both children, including when an existing policy uses `Delete`. Preserve the previous values during a syntax-only upgrade. Omitting the object keeps the prior or API-computed policy.

`update_strategy` and `volume_claim_template` keep their block syntax, including the claim template's `resources` block. Removing the `update_strategy` block returns the StatefulSet to the default `RollingUpdate` strategy. If old state contains more than one retention policy, migration reports an error instead of choosing one; reduce it to one policy with the previous provider before upgrading.

### kubernetes_pod_v1

Changed arguments: the pod spec arguments `spec.container.resources`, `spec.init_container.resources`, `spec.image_pull_secrets` and `spec.readiness_gate`, as shown in [Pod spec arguments](#pod-spec-arguments).

### kubernetes_job_v1

Changed arguments: `spec.selector`, `spec.selector.match_expressions`, and the pod spec arguments under `spec.template.spec`.

Before:

```terraform
selector {
  match_labels = {
    app = "report"
  }

  match_expressions {
    key      = "tier"
    operator = "In"
    values   = ["batch"]
  }
}
```

After:

```terraform
selector = {
  match_labels = {
    app = "report"
  }
  match_expressions = [{
    key      = "tier"
    operator = "In"
    values   = ["batch"]
  }]
}
```

Leave the selector omitted when Kubernetes should generate it; keep the existing `manual_selector` setting. State records a generated selector as an object whose fields are `null`, where 3.x recorded an empty list, so a reference to `spec[0].selector` is not `null` even when the selector is not configured.

### kubernetes_cron_job_v1

Changed arguments: `spec.job_template.spec.selector`, `spec.job_template.spec.selector.match_expressions`, and the pod spec arguments under `spec.job_template.spec.template.spec`. The selector changes as shown for [kubernetes_job_v1](#kubernetes_job_v1).

## Additional Pod spec features

The six Framework workload resources share the following optional Kubernetes features. Their availability depends on the Kubernetes version, enabled feature gates, and node support:

- `host_users = false` runs a Pod in an isolated Linux user namespace. The cluster and nodes must support [user namespaces](https://kubernetes.io/docs/concepts/workloads/pods/user-namespaces/), including the required kernel and container runtime capabilities. Omitting the argument keeps the existing behavior.
- Container and init container `security_context.proc_mount` accepts `Default` or `Unmasked`. `Unmasked` requires `host_users = false` and cluster support for the [ProcMountType feature](https://kubernetes.io/docs/tasks/configure-pod-container/security-context/#managing-access-to-the-proc-filesystem).
- `volume.image` mounts an OCI image or artifact as a read-only volume. It requires [image volume support](https://kubernetes.io/docs/concepts/storage/volumes/#image) in Kubernetes and the container runtime. Before Kubernetes 1.35 the `ImageVolume` feature gate must be enabled explicitly.

The resources also accept these arguments for features of Kubernetes 1.33 to 1.37. An older cluster does not support them; leave them unset there.

| Argument | Purpose | Enabled by default from |
| --- | --- | --- |
| `hostname_override` | Hostname the Pod sees, without changing its DNS records. Not with `host_network = true` or `set_hostname_as_fqdn = true`. | 1.35 |
| `resources` in the Pod spec | [Pod-level](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/#pod-level-resource-specification) `limits` and `requests`, for `cpu`, `memory` and `hugepages-<size>`. Not for Windows Pods. | 1.34 |
| `resource_claims`, and `claims` in container `resources` | Devices through [Dynamic Resource Allocation](https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/). Create the ResourceClaim or ResourceClaimTemplate with `kubernetes_manifest`. | 1.34 |
| Container `resize_policy` | Whether an [in-place resize](https://kubernetes.io/docs/tasks/configure-pod-container/resize-container-resources/#container-resize-policies) of `cpu` or `memory` restarts the container. The provider does not resize in place: a standalone Pod is still replaced when its container `resources` change. | 1.33 |
| Container `restart_policy` values `OnFailure` and `Never`, and `restart_policy_rules` | [Restart a container](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#container-restart-rules) on chosen exit codes. A container with rules must set `restart_policy`. An init container with `Always`, a sidecar, works as before. | 1.35 |
| `env.value_from.file_key_ref` | Environment variable from a key of an [env file](https://kubernetes.io/docs/tasks/inject-data-application/define-environment-variable-via-file/) in an `empty_dir` volume. An older cluster rejects the variable as having no source. | 1.35 |
| `cluster_trust_bundle` in `volume.projected.sources` | Projects [ClusterTrustBundle](https://kubernetes.io/docs/concepts/storage/projected-volumes/#clustertrustbundle) trust anchors into a file. | 1.37 |
| `pod_certificate` in `volume.projected.sources` | Projects a private key and certificate chain that the kubelet [requests and rotates](https://kubernetes.io/docs/concepts/storage/projected-volumes/#podcertificate). | 1.37 |
| `volume_attributes_class_name` in `volume.ephemeral.volume_claim_template.spec` | [VolumeAttributesClass](https://kubernetes.io/docs/concepts/storage/volume-attributes-classes/) of the claim. Changing it replaces the resource. | 1.34 |

They use object and list-of-object syntax:

```terraform
spec {
  hostname_override = "worker"
  resources         = { limits = { cpu = "1", memory = "1Gi" } }
  resource_claims   = [{ name = "gpu", resource_claim_template_name = "single-gpu" }]

  container {
    name                 = "app"
    image                = "registry.example.com/app:1.0"
    resources            = { claims = [{ name = "gpu" }] }
    resize_policy        = [{ resource_name = "memory", restart_policy = "RestartContainer" }]
    restart_policy       = "Never"
    restart_policy_rules = [{ action = "Restart", exit_codes = { operator = "In", values = [42] } }]

    env {
      name = "DB_ADDRESS"
      value_from {
        file_key_ref = { volume_name = "config", path = "config.env", key = "DB_ADDRESS" }
      }
    }
  }

  volume {
    name = "config"
    empty_dir {}
  }

  volume {
    name = "identity"
    projected {
      sources {
        cluster_trust_bundle = { name = "example", path = "ca.crt" }
      }
      sources {
        pod_certificate = { signer_name = "example.com/signer", key_type = "ECDSAP256", credential_bundle_path = "credentials.pem" }
      }
    }
  }
}
```

For example, on a cluster that supports these features:

```terraform
resource "kubernetes_pod_v1" "artifact" {
  metadata {
    name = "artifact"
  }
  spec {
    host_users = false
    container {
      name  = "app"
      image = "registry.k8s.io/pause:3.10"
      security_context {
        proc_mount = "Unmasked"
      }
      volume_mount {
        name       = "artifact"
        mount_path = "/artifact"
      }
    }
    volume {
      name = "artifact"
      image = {
        reference   = "registry.k8s.io/conformance:v1.33.0"
        pull_policy = "IfNotPresent"
      }
    }
  }
}
```

`image` is an object argument inside the existing `volume` block. Its `reference` is required for a standalone Pod; workload templates may leave it unset for admission to supply. Omitting `pull_policy` lets Kubernetes select its default. Image volumes are Pod volumes and are not supported by PersistentVolume resources.

Additional settings are available at the Pod or container level:

| Setting | Kubernetes requirements and behavior |
| --- | --- |
| Pod `set_hostname_as_fqdn` | Stable since 1.22. Sets the Linux hostname to the Pod's FQDN, which must fit the kernel's 64-byte limit. |
| Pod and container `security_context.app_armor_profile` | Stable since 1.31. Use `RuntimeDefault`, `Unconfined`, or `Localhost`; a local profile must already be loaded on the node. A container setting overrides the Pod setting. |
| Pod `security_context.supplemental_groups_policy` | Beta and enabled by default in 1.33; stable in 1.35. `Strict` requires node support and prevents supplementary groups from the image being merged into the process's groups. |
| Pod `security_context.se_linux_change_policy` | Beta and enabled by default in 1.33; stable in 1.36. Accepts `Recursive` or `MountOption`; mount-based labeling also depends on the volume driver and SELinux mount feature support. |
| Container `security_context.windows_options` | Windows-specific security settings, including `host_process` (stable since 1.26). Omitted options inherit the Pod settings. The existing Pod-level `windows_options` remains a block. |
| Pod affinity and anti-affinity `match_label_keys`, `mismatch_label_keys` | Beta and enabled by default in 1.31; stable in 1.33. Kubernetes derives selector requirements from the Pod's labels at creation; later label edits do not update those requirements. |
| Liveness and startup probe `termination_grace_period_seconds` | Stable since 1.28. Overrides the Pod grace period for that probe. Omit it to inherit the Pod setting; readiness probes do not support it. TCP probes also accept `tcp_socket.host`. |
| Lifecycle `post_start.sleep`, `pre_stop.sleep` | Beta and enabled by default in 1.30; stable in 1.34. A duration of zero additionally requires 1.34 or the `PodLifecycleSleepActionAllowZero` gate. |
| Volume mount `recursive_read_only` | Beta and enabled by default in 1.31; stable in 1.33. `Enabled` and `IfPossible` require `read_only = true`, no mount propagation, and compatible Linux kernel and runtime support. |

See the Kubernetes documentation for [security contexts](https://kubernetes.io/docs/tasks/configure-pod-container/security-context/), [Pod affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#matchlabelkeys), [probe grace periods](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/#probe-level-terminationgraceperiodseconds), and [lifecycle hooks](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/).

New singular settings use object arguments. For example, inside a Linux container block:

```terraform
security_context {
  app_armor_profile = {
    type = "RuntimeDefault"
  }
}
lifecycle {
  pre_stop {
    sleep = { seconds = 5 }
  }
}
```

For a Windows container, use `security_context { windows_options = { run_as_username = "ContainerUser" } }` instead. Existing parent blocks keep their syntax.

For isolated user namespaces, `Unmasked` proc mounts, image volumes, AppArmor profiles, supplemental group and SELinux policies, affinity label keys, lifecycle sleep, recursive read-only mounts, a nonzero StatefulSet `ordinals.start`, and the arguments in the table above, the provider checks API admission with a server-side dry run before writing. Admission webhooks must support dry-run requests. The provider also checks the write response; neither check verifies node or container runtime support.

Changes to these immutable settings replace standalone Pods and Jobs. Controller template changes may roll out Pods; CronJob changes apply to new Jobs. Existing state without these attributes is upgraded automatically, and leaving them unconfigured does not enable the features.

## Additional controller settings

StatefulSets accept `spec.ordinals = { start = 10 }`, available by default from Kubernetes 1.27 and stable in 1.31. Changing `start` updates the StatefulSet in place but changes its Pod ordinal range, so the controller can remove and create Pods. The `revision_history_limit` can also be updated in place and accepts zero.

StatefulSets also accept two settings that depend on the cluster version:

- `update_strategy.rolling_update.max_unavailable` is an absolute number or a percentage. The `MaxUnavailableStatefulSet` feature is enabled by default from Kubernetes 1.37. When the argument is omitted the provider leaves the value to the cluster.
- `volume_claim_template.spec.volume_attributes_class_name` names a [VolumeAttributesClass](https://kubernetes.io/docs/concepts/storage/volume-attributes-classes/), enabled by default from Kubernetes 1.34. Changing it replaces the StatefulSet and does not change existing PersistentVolumeClaims.

When either is set, the provider checks with a server-side dry run that the API server keeps the value before writing.

Jobs and CronJob job templates support these optional settings:

| Setting | Kubernetes requirements and behavior |
| --- | --- |
| `suspend` | Stable since 1.24. Suspends Job execution. A suspended standalone Job skips the provider's completion wait; resuming it enables the normal wait again. CronJob `spec.suspend` still controls scheduling future Jobs separately. |
| `success_policy` | Stable since 1.33; requires `completion_mode = "Indexed"`. Ordered rules specify which successful indexes or how many successes allow the Job to finish early. |
| `pod_replacement_policy` | Stable since 1.34. Choose `Failed` or `TerminatingOrFailed`; a Job with `pod_failure_policy` requires `Failed`. |
| `managed_by` | Stable since 1.35. A custom value delegates the Job to an external controller, which must be installed separately. Omission uses the Kubernetes Job controller. |

Earlier releases may support these settings with the corresponding feature gates; releases that predate a field cannot use it. See [Kubernetes Jobs](https://kubernetes.io/docs/concepts/workloads/controllers/job/) for controller behavior and requirements. For example, in a Job's `spec` block or a CronJob's `job_template.spec` block:

```terraform
completion_mode = "Indexed"
completions     = 3
success_policy = {
  rules = [{
    succeeded_indexes = "0-2"
    succeeded_count   = 2
  }]
}
```

Changing a standalone Job's `success_policy` or `managed_by` replaces the Job. Changing these fields in a CronJob updates its template for future Jobs.

## Moving from the deprecated resource types

The six deprecated unversioned workload types below still use the Plugin SDKv2 and the earlier block syntax. To adopt the versioned type, rename the resource, convert its syntax as described above, update references to the new address, and add a `moved` block. Moving between resource types requires Terraform 1.8 or later.

| Deprecated type | Versioned type |
| --- | --- |
| `kubernetes_deployment` | `kubernetes_deployment_v1` |
| `kubernetes_daemonset` | `kubernetes_daemon_set_v1` |
| `kubernetes_stateful_set` | `kubernetes_stateful_set_v1` |
| `kubernetes_pod` | `kubernetes_pod_v1` |
| `kubernetes_job` | `kubernetes_job_v1` |
| `kubernetes_cron_job` | `kubernetes_cron_job_v1` |

```terraform
moved {
  from = kubernetes_deployment.example
  to   = kubernetes_deployment_v1.example
}
```

Keep all other values unchanged, and do not keep both resource blocks for the same object. A move converts the Terraform address and stored value shapes without recreating the Kubernetes object; review the plan and investigate any replacement before applying.

- `kubernetes_cron_job` manages `batch/v1beta1` CronJobs, which Kubernetes 1.25 and later no longer serve. Make sure the CronJob is available through `batch/v1` before moving it. On those Kubernetes versions, a 3.x plan cannot read such a CronJob and plans to create it, so the empty-plan check in the [upgrade checklist](#upgrade-checklist) cannot pass for it; moving it to `kubernetes_cron_job_v1` resolves that plan.
- Provider 1.x stored `false` for an omitted `automount_service_account_token`, whose default has been `true` since 2.0. Kubernetes cannot change it on an existing Pod or Job, so a Pod or Job whose state was last written by 1.x plans a replacement. Set `automount_service_account_token = false` to keep the object. Likewise, provider versions before 2.21.0 sent and stored `0` for an omitted Job `backoff_limit`, whose default is now `6`; set `backoff_limit = 0` to keep such a Job unchanged.

## Behavior changes

- **One-time state updates.** Earlier versions stored some empty values differently, such as explicitly configured `labels = {}`. The first plan can show an in-place update for them that changes only Terraform state, not the object in Kubernetes. In an update plan, computed metadata such as `metadata[0].resource_version` can show as `(known after apply)`.
- **State after apply.** After a create or update, state records the planned values; only values the plan leaves unknown, such as `uid`, come from Kubernetes. Fields that admission webhooks or other clients add, such as an injected sidecar container, are not recorded by the apply; the next refreshed plan shows them as drift, as in 3.x, and `lifecycle { ignore_changes = [...] }` keeps them out of the plan.
- **Numbers and quantities keep their spelling.** A number or quantity Kubernetes stores, such as `run_as_user = "01000"`, `replicas = "01"`, `cpu = "0.5"` or a file mode, keeps the configured spelling in state instead of planning a change on every plan. This can change string outputs without changing resource allocations.
- **Empty strings on API-defaulted fields.** `""` on a pod spec field that Kubernetes defaults, such as `image_pull_policy`, `service_account_name` or `scheduler_name`, keeps the Kubernetes default and never forces replacement. A new object records `""` until the next refresh, which records the value Kubernetes chose. On other fields, such as the CronJob `timezone` or a volume mount `sub_path`, `""` clears the value.
- **Pod replacement.** The provider updates only the labels, annotations and `active_deadline_seconds` of an existing Pod. Changing any other spec field, such as a volume, volume mount, probe or affinity, replaces the Pod; earlier versions reported success without changing it. Setting or lowering `active_deadline_seconds` is an in-place update, but raising or removing it replaces the Pod, since Kubernetes rejects that change.
- **Pod priority class.** A Pod that leaves out `priority_class_name` records the class Kubernetes assigns, such as a `globalDefault` PriorityClass, instead of planning a replacement on every plan. Removing a configured `priority_class_name` keeps the Pod and its class.
- **Pod tolerations of built-in taints.** A configured toleration of a taint Kubernetes manages, such as `node.kubernetes.io/not-ready` with its own `toleration_seconds`, is recorded in state instead of planning a replacement on every plan. A Pod whose state 3.x last wrote is replaced once more. Tolerations Kubernetes adds for these taints on its own are still not recorded.
- **Planning Pod and Job changes reads the object.** A plan that changes a Pod spec or a Job pod template reads the object from Kubernetes to decide whether it must be replaced, even with `-refresh=false`; 3.x made no API call there. If that read fails or takes longer than 30 seconds, planning fails; plans that change neither still work without the API.
- **Job replacement.** Any change to a Job's pod template or `pod_failure_policy` replaces the Job, since Kubernetes does not allow updating them. Labels the Job controller adds to the pod template, such as `job-name`, are ignored.
- **Admission-added Job template metadata.** Pod template labels and annotations that an admission webhook adds to a Job are not recorded in state. In state from 3.x or an import, the first apply removes such keys from state with an in-place update that leaves the Job unchanged. Until that apply has run, removing a configured pod template label or annotation from such a Job is not applied, as in 3.x; use `terraform apply -replace=<address>` to apply it.
- **Spec updates.** Deployment, DaemonSet, StatefulSet and CronJob updates use patches rather than rebuilding the whole spec or Pod template from the Terraform configuration. A patch does not guarantee that a change made by another controller between plan and apply is preserved.
- **StatefulSet volume claim templates.** Kubernetes does not allow changing the claim templates of an existing StatefulSet. As in 3.x, a change to the `requests`, labels or annotations of a `volume_claim_template` is planned in place but not applied, and the next plan shows it again; the plan now warns about it. To apply such a change, replace the StatefulSet, for example with `terraform apply -replace=<address>`. Adding or removing a claim template, or changing its `access_modes` or `limits`, replaces the StatefulSet.
- **Zero-valued pod security context.** A pod-level `security_context` block that sets only empty values, such as `supplemental_groups = []`, no longer plans a change on every run, and is sent as an empty security context as in 3.x. An explicit `run_as_non_root = false` is sent as `runAsNonRoot: false`, as in 3.x, which Pod Security admission rejects in a `restricted` namespace; adding or removing it in a block that sets nothing else plans no change, while removing the whole block from a Pod or Job that holds `runAsNonRoot: false` replaces it.
- **`name` with `generate_name`.** Setting both is accepted as in 3.x but now gives a warning, since Kubernetes ignores `generate_name` when `name` is set.
