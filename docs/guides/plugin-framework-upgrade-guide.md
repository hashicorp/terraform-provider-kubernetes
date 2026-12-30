---
subcategory: ""
page_title: "Kubernetes: Upgrade Guide for Kubernetes Provider v3.3.0+ Plugin Framework"
description: |-
  Upgrade checks and behavior changes for resources and data sources migrating to the Terraform Plugin Framework in Kubernetes provider v3.3.0 and later.
---

# Plugin Framework migration

Starting with Kubernetes provider v3.3.0, existing resources and data sources are being migrated incrementally from the Terraform Plugin SDKv2 to the [Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework). This guide collects the upgrade steps and behavior changes and will grow as more resources are migrated.

Goal is to avoid breaking changes and preserve existing configurations, state, and Kubernetes objects. However, fixing incorrect behavior and handling empty values more precisely can change validation or plans for some configurations. The Kubernetes API versions used by these resources do not change.

The workload resources `kubernetes_deployment_v1`, `kubernetes_daemon_set_v1`, `kubernetes_stateful_set_v1`, `kubernetes_pod_v1`, `kubernetes_job_v1` and `kubernetes_cron_job_v1` were migrated in v4.0.0 and change the syntax of some arguments. Their upgrade steps and behavior changes are described in the [v4 upgrade guide](v4-upgrade-guide.md).

Existing resource state is supported without re-importing objects or manually editing state.

## Upgrade checklist

1. **Before upgrading:** Run `terraform plan` with your current provider version and confirm it is empty. Resolve existing drift or pending changes first.
2. **Review behavior changes:** Read the applicable notes below and release changelogs, including effects on expressions and downstream resources. When upgrading from v2, also follow the [v3 upgrade guide](v3-upgrade-guide.md).
3. **Upgrade:** Update the provider version constraint and run `terraform init -upgrade`. Preferably, test in a non-production workspace first.
4. **Check the plan:** Run `terraform validate` and `terraform plan`. The plan should normally be empty. Compare differences or validation errors with the notes below; previously accepted inputs may now be rejected. Do not apply unexplained deletions, replacements, or other changes.
5. **After upgrading:** Apply only reviewed changes, then confirm the next plan is empty. Repeat these checks for each workspace.

Report unexplained or repeated differences in the [issue tracker](https://github.com/hashicorp/terraform-provider-kubernetes/issues), with provider and Terraform versions, a minimal configuration, and a redacted plan. Do not share unredacted state or remove and re-import resources to suppress a difference.

## Background: null, empty, and unknown values

Terraform distinguishes absent values (`null`), known empty values (`""`, `{}`, or `[]`), and unknown values (`(known after apply)`). SDKv2 could collapse some of these distinctions when reading configuration or storing state. Framework types represent them explicitly; the exact result depends on the attribute and its configuration, not a change to your state backend.

Existing paths such as `metadata[0].name` remain valid.

## Migration coverage

The version below is the first release containing each migration.

| Kind | Terraform type | Migrated in | Behavior notes |
| --- | --- | --- | --- |
| Resource | `kubernetes_namespace_v1` | v3.3.0 | [Namespace resource](#resource-kubernetes_namespace_v1) |
| Resource | `kubernetes_role_v1` | v3.4.0 | [Role resource](#resource-kubernetes_role_v1) |
| Resource | `kubernetes_role_binding_v1` | v3.5.0 | [RoleBinding resource](#resource-kubernetes_role_binding_v1) |
| Resource | `kubernetes_cluster_role_binding_v1` | v3.5.0 | [ClusterRoleBinding resource](#resource-kubernetes_cluster_role_binding_v1) |
| Resource | `kubernetes_priority_class_v1` | v3.6.0 | [PriorityClass resource](#resource-kubernetes_priority_class_v1) |
| Resource | `kubernetes_service_account_v1` | v3.7.0 | [ServiceAccount resources](#resource-kubernetes_service_account_v1-and-kubernetes_default_service_account_v1) |
| Resource | `kubernetes_default_service_account_v1` | v3.7.0 | [ServiceAccount resources](#resource-kubernetes_service_account_v1-and-kubernetes_default_service_account_v1) |
| Resource | `kubernetes_limit_range_v1` | v3.7.0 | [LimitRange resource](#resource-kubernetes_limit_range_v1) |
| Resource | `kubernetes_config_map_v1` | v3.7.0 | [ConfigMap resource](#resource-kubernetes_config_map_v1) |
| Resource | `kubernetes_resource_quota_v1` | v3.7.0 | [ResourceQuota resource](#resource-kubernetes_resource_quota_v1) |
| Resource | `kubernetes_secret_v1_data` | v3.7.0 | [Secret data resource](#resource-kubernetes_secret_v1_data) |
| Resource | `kubernetes_config_map_v1_data` | v3.7.0 | [ConfigMap data resource](#resource-kubernetes_config_map_v1_data) |
| Data source | `kubernetes_namespace_v1` | v3.3.0 | [Namespace data source](#data-source-kubernetes_namespace_v1) |
| Data source | `kubernetes_all_namespaces` | v3.3.0 | [All namespaces data source](#data-source-kubernetes_all_namespaces) |
| Resource | `kubernetes_cluster_role_v1` | v4.0.0 | [ClusterRole resource](#resource-kubernetes_cluster_role_v1) |
| Resource | `kubernetes_deployment_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_daemon_set_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_stateful_set_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_pod_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_job_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_cron_job_v1` | v4.0.0 | [v4 upgrade guide](v4-upgrade-guide.md) |
| Resource | `kubernetes_persistent_volume_v1` | v4.0.0 | [Persistent volumes and claims](#version-4-persistent-volumes-and-claims) |
| Resource | `kubernetes_persistent_volume_claim_v1` | v4.0.0 | [Persistent volumes and claims](#version-4-persistent-volumes-and-claims) |
| Resource | `kubernetes_mutating_webhook_configuration_v1` | v4.0.0 | [Resource page](../resources/mutating_webhook_configuration_v1.md#upgrading-from-provider-3x) |
| Resource | `kubernetes_validating_webhook_configuration_v1` | v4.0.0 | [Resource page](../resources/validating_webhook_configuration_v1.md#upgrading-from-provider-3x) |
| Resource | `kubernetes_horizontal_pod_autoscaler_v1` | v4.0.0 | [HorizontalPodAutoscaler v1 resource](#resource-kubernetes_horizontal_pod_autoscaler_v1) |

## Resource: kubernetes_namespace_v1

- **Empty metadata maps:** SDKv2 could store explicitly configured `annotations = {}` or `labels = {}` as `null`. Upgrading can produce a one-time in-place update to `{}`. Conversely, maps stored as `{}` by an earlier import can change to `null` when omitted from configuration. These changes do not require replacement and should settle after applying.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement; review downstream changes that depend on these values.
- **Null map entries:** Annotation and label values must be non-null strings. Previously accepted entries such as `annotations = { owner = null }` are now rejected during validation. Remove these entries or provide string values before planning, applying, or destroying. Omitting the whole map or setting it to `null` remains supported.
- **Unset generated-name prefix:** Omitted `metadata.generate_name` is now stored as `null` instead of SDKv2's `""`. Refresh may report this state-only difference even when no resource changes are planned. Leave the attribute omitted; no namespace update or replacement is needed.

### Moving from kubernetes_namespace

This step is only for users upgrading from the deprecated `kubernetes_namespace` resource type to `kubernetes_namespace_v1`. It requires Terraform 1.8 or later; users already managing `kubernetes_namespace_v1` do not need it.

Replace the old resource block with the versioned type, keep its configuration unchanged, and add a `moved` block. For an existing namespace named `terraform-example-namespace`:

```terraform
moved {
  from = kubernetes_namespace.example
  to   = kubernetes_namespace_v1.example
}

resource "kubernetes_namespace_v1" "example" {
  metadata {
    name = "terraform-example-namespace"
  }
}
```

Update references to the new address, for example, `kubernetes_namespace.example.metadata[0].name` to `kubernetes_namespace_v1.example.metadata[0].name`.

Run `terraform plan` to verify the move and review any in-place changes described above. Investigate any proposed replacement before applying. After applying, run `terraform plan` again and confirm it is empty. No state removal or re-import is needed.

## Resource: kubernetes_role_v1

- **Empty metadata maps:** Explicit `labels = {}` or `annotations = {}` can require a one-time in-place update from SDKv2's `null`. Conversely, an earlier import may have stored empty maps that now change to `null` when omitted from configuration. These normalization changes do not themselves replace the Role or change its Kubernetes metadata.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` may show an in-place update adding `resource_names = []` when the argument is omitted. Review a normal, refresh-enabled plan before applying; refresh records the empty set from Kubernetes. This normalization does not itself replace the Role.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Unset generated-name prefix:** Omitted `metadata.generate_name` changes from SDKv2's `""` to `null`. This state-only change needs no Role update or replacement, even with `-refresh=false`. Leave it omitted.
- **Import:** String import IDs must contain a non-empty namespace and name (`namespace/name`). Identity imports require Terraform 1.12 or later and use `default` when namespace is omitted. For a Role created with `generateName`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Configurations with both name and generate_name

Setting both `metadata.name` and `metadata.generate_name` is now rejected during planning, including `generate_name = ""`. For an existing Role previously managed with both arguments:

- If `generate_name = ""`, remove `generate_name` and keep `name`.
- If `generate_name` is non-empty, remove `name` and keep the original `generate_name`. The current Role keeps its name; a future replacement can receive a new name generated from that prefix.

Removing or changing a stored non-empty `generate_name` replaces the Role. Review the plan before applying either correction.

### Moving from kubernetes_role

Terraform 1.8 or later supports moving from the deprecated `kubernetes_role` resource to `kubernetes_role_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_role.example
  to   = kubernetes_role_v1.example
}
```

Resolve the configuration changes above and verify that the plan does not replace the Role. See the [Role resource reference](../resources/role_v1.md#migrating-from-kubernetes_role) for further migration details.

## Resource: kubernetes_role_binding_v1

- **Existing state:** Upgrading `kubernetes_role_binding_v1` does not require re-importing objects or manually editing state. Review the normalizations below before applying.
- **Empty subject API group:** A `User` or `Group` subject with `api_group = ""` gets a one-time in-place update. SDKv2 ignored the configured `""` and stored the API server's default, `rbac.authorization.k8s.io`; the configured `""` is now stored. Terraform displays the planned empty string as `null`, so the update looks like a removal:

  ```text
  ~ subject {
      - api_group = "rbac.authorization.k8s.io" -> null
    }
  ```

  Only Terraform state changes. Kubernetes stores `""` for these subjects as `rbac.authorization.k8s.io`, so the binding is neither modified nor replaced, and the next plan is empty. To avoid the update, omit `api_group` or set it to `rbac.authorization.k8s.io` before upgrading.
- **Planned subject API group:** SDKv2 showed `api_group = (known after apply)` for both an omitted `api_group` and `api_group = ""`. Now only an omitted `api_group` is unknown, when the binding is created or a subject's `kind` or `name` changes; `api_group = ""` is planned as configured.
- **Plans without refresh:** Immediately after upgrading from SDKv2, `terraform plan -refresh=false` may show a one-time in-place update normalizing an omitted `metadata.generate_name` from `""` to `null`. This does not replace the RoleBinding. Review a refresh-enabled plan before applying and confirm convergence afterward.
- **Empty metadata maps:** Explicit empty maps and maps omitted after an earlier import may normalize between `{}` and `null` in a one-time in-place update.
- **Null map entries:** Annotation and label entries must be non-null strings. Remove entries such as `owner = null` or supply string values. Omitting the whole map or setting it to `null` remains supported.
- **Computed metadata:** `generation` and `resource_version` may be unknown until apply during updates. This does not itself indicate replacement.
- **Import:** IDs must contain a non-empty namespace and name (`namespace/name`). Identity imports require Terraform 1.12 or later and default an omitted namespace to `default`. For generated bindings, configure the original `generate_name` prefix and omit `name`.

### Configurations with both name and generate_name

Setting both arguments is now rejected during planning, including `generate_name = ""`.

- If `generate_name` is empty, remove it and keep `name`.
- Otherwise, remove `name` and retain the original `generate_name`. The existing binding keeps its name.

Removing or changing a stored non-empty prefix replaces the binding. Review the plan before applying.

### Moving from kubernetes_role_binding

Terraform 1.8 or later supports moving from the deprecated type. Rename the resource block to `kubernetes_role_binding_v1`, retain its configuration, update references, and add:

```terraform
moved {
  from = kubernetes_role_binding.example
  to   = kubernetes_role_binding_v1.example
}
```

Review the move and any in-place normalization changes, then apply and confirm that the next plan is empty. Investigate unexpected replacement rather than removing state or re-importing.

## Resource: kubernetes_cluster_role_binding_v1

- **Empty metadata maps:** Explicit `labels = {}` or `annotations = {}` can require a one-time in-place update from SDKv2's `null`. Conversely, a binding imported with an earlier provider version may have stored empty maps that now change to `null` when omitted from configuration. Neither replaces the binding.
- **Empty subject API group:** A `User` or `Group` subject with `api_group = ""` gets a one-time in-place update. SDKv2 ignored the configured `""` and stored the API server's default, `rbac.authorization.k8s.io`; the configured `""` is now stored. Terraform displays the planned empty string as `null`, so the update looks like a removal:

  ```text
  ~ subject {
      - api_group = "rbac.authorization.k8s.io" -> null
    }
  ```

  Only Terraform state changes. Kubernetes stores `""` for these subjects as `rbac.authorization.k8s.io`, so the binding is neither modified nor replaced, and the next plan is empty. To avoid the update, omit `api_group` or set it to `rbac.authorization.k8s.io` before upgrading.
- **Planned subject API group:** SDKv2 showed `api_group = (known after apply)` for both an omitted `api_group` and `api_group = ""`. Now only an omitted `api_group` is unknown, when the binding is created or a subject's `kind` or `name` changes; `api_group = ""` is planned as configured.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a binding configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the binding.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Import IDs are the binding name. Identity imports require Terraform 1.12 or later. For a binding created with `generateName`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Moving from kubernetes_cluster_role_binding

Terraform 1.8 or later supports moving from the deprecated `kubernetes_cluster_role_binding` resource to `kubernetes_cluster_role_binding_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_cluster_role_binding.example
  to   = kubernetes_cluster_role_binding_v1.example
}
```

Moved state shows the same one-time updates for empty metadata maps and `api_group = ""`. Verify that the plan does not replace the binding. See the [ClusterRoleBinding resource reference](../resources/cluster_role_binding_v1.md#metadata-and-upgrades) for further details.

## Resource: kubernetes_cluster_role_v1

- **Aggregated roles:** For a ClusterRole with an `aggregation_rule`, the Kubernetes controller manager owns `.rules`. SDKv2 read them into `rule` and planned their removal if they were also configured. The Framework resource keeps `rule` empty for an aggregated role with no `rule` blocks and describes it by `aggregation_rule`. Upgrading does not plan a change for it. `rule` blocks configured next to an `aggregation_rule` are sent to the API and read back, as in SDKv2, so they plan an in-place update on every run only while the controller overwrites them, that is when the selectors match a ClusterRole. If you configure them, the first plan after upgrading, or after moving the role from `kubernetes_cluster_role`, shows a one-time in-place update that starts tracking them. Prefer to remove them and grant permissions through a ClusterRole that the `aggregation_rule` selects.
- **Rule blocks are authoritative:** SDKv2 made `rule` `Optional` and `Computed`, so a configuration with no `rule` block left a ClusterRole's existing rules alone. A Framework block cannot be `Computed`, so omitting every `rule` block now plans removing all rules from a ClusterRole that has some, for example one imported or edited outside Terraform. Add the `rule` blocks you want to keep before you apply. A ClusterRole with an `aggregation_rule` is not affected, because its rules are owned by the Kubernetes controller manager.
- **Rule attributes:** `api_groups`, `non_resource_urls`, `resource_names`, `resources` and `verbs` remain lists, so element order and index references such as `rule[0].verbs[0]` keep working. Terraform rejects `null` elements in these lists and in `aggregation_rule` `match_labels` and `values`; earlier versions accepted them without an error. `api_groups` must contain at least one element when it is set; omit it for a `non_resource_urls` rule. Omitted rule attributes are empty lists. A first plan with `-refresh=false` after upgrading shows an in-place update, because SDKv2 state holds `null` for an omitted `non_resource_urls` or `resource_names`. For a ClusterRole with an `aggregation_rule` and no `rule` blocks, it also drops the rules SDKv2 recorded from state, while they stay on the ClusterRole. The update changes nothing in the cluster, and a normal refresh settles it.
- **Empty metadata maps:** Explicit `labels = {}` or `annotations = {}` can require a one-time in-place update from SDKv2's `null`. Conversely, a ClusterRole imported with an earlier provider version may have stored empty maps that now change to `null` when omitted from configuration. Neither replaces the ClusterRole.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Unset generated-name prefix:** Omitted `metadata.generate_name` changes from SDKv2's `""` to `null`. This state-only change needs no ClusterRole update or replacement.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Import IDs are the ClusterRole name. Identity imports require Terraform 1.12 or later. For a ClusterRole created with `generateName`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Moving from kubernetes_cluster_role

Terraform 1.8 or later supports moving from the deprecated `kubernetes_cluster_role` resource to `kubernetes_cluster_role_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_cluster_role.example
  to   = kubernetes_cluster_role_v1.example
}
```

Moved state shows the same one-time update for explicitly empty metadata maps, and for `rule` blocks configured next to an `aggregation_rule`. Verify that the plan does not replace the ClusterRole. See the [ClusterRole resource reference](../resources/cluster_role_v1.md#migrating-from-kubernetes_cluster_role) for further details.

## Resource: kubernetes_priority_class_v1

- **Value validation:** Plans now reject values outside the signed 32-bit range instead of silently wrapping them. User-defined classes are limited to `1000000000`.
- **Imported built-in classes:** If `value` is above `1000000000` and you previously used `metadata {}`, set `metadata.name` to the existing class name (for example, `name = "system-node-critical"` inside `metadata`). The validator checks configuration, so the name in state is not enough. Keep the existing priority; you do not need to re-import or replace the class.
- **Empty metadata maps:** For either `labels` or `annotations`, the first plan may show `null` to `{}` when you explicitly configure `{}`, or `{}` to `null` when you omit the map and SDKv2 stored it as `{}` after a refresh. Both are one-time, in-place changes to Terraform state, not replacements.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a priority class configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the priority class, and applying it does not modify the Kubernetes object.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Import IDs are the priority class name. Identity imports are new and require Terraform 1.12 or later. For a priority class created with `generate_name`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Moving from kubernetes_priority_class

Terraform 1.8 or later supports moving from the deprecated `kubernetes_priority_class` resource to `kubernetes_priority_class_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_priority_class.example
  to   = kubernetes_priority_class_v1.example
}
```

Moved state shows the same one-time update for empty metadata maps. Verify that the plan does not replace the priority class. See the [PriorityClass resource reference](../resources/priority_class_v1.md#metadata-and-upgrades) for further details.

## Resource: kubernetes_horizontal_pod_autoscaler_v1

- **Existing state:** Upgrading `kubernetes_horizontal_pod_autoscaler_v1` does not require re-importing objects or manually editing state. The resource still uses the `autoscaling/v1` API.
- **Empty metadata maps:** Explicit `labels = {}` or `annotations = {}` can require a one-time in-place update from SDKv2's `null`. Conversely, an autoscaler imported with an earlier provider version may have stored empty maps that now change to `null` when omitted from configuration. Neither replaces the autoscaler.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` may show a one-time in-place update, because SDKv2 stored an omitted `metadata.generate_name` and `spec.scale_target_ref.api_version` as `""` and they are now `null`. Terraform hides the `""` to `null` change, so the plan may only show `generation` and `resource_version` as `(known after apply)`. A normal, refresh-enabled plan shows no change. Applying it does not modify or replace the autoscaler.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Import IDs must contain a non-empty namespace and name (`namespace/name`). For an autoscaler created with `generateName`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Configurations with both name and generate_name

Setting both `metadata.name` and `metadata.generate_name` is now rejected during planning, including `generate_name = ""`.

- If `generate_name` is empty, remove it and keep `name`.
- Otherwise, remove `name` and retain the original `generate_name`. The existing autoscaler keeps its name.

Removing or changing a stored non-empty prefix replaces the autoscaler. Review the plan before applying.

### Moving from kubernetes_horizontal_pod_autoscaler

Terraform 1.8 or later supports moving from the deprecated `kubernetes_horizontal_pod_autoscaler` resource to `kubernetes_horizontal_pod_autoscaler_v1`, when its configuration uses only `target_cpu_utilization_percentage` for scaling. Change the resource type, keep its configuration, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_horizontal_pod_autoscaler.example
  to   = kubernetes_horizontal_pod_autoscaler_v1.example
}
```

The move is rejected when the existing state contains `spec.metric` or `spec.behavior` blocks, because `autoscaling/v1` cannot represent them. Move those autoscalers to `kubernetes_horizontal_pod_autoscaler_v2` instead; see [Moving from other resource types](../resources/horizontal_pod_autoscaler_v2.md#moving-from-other-resource-types).

Verify that the plan does not replace the autoscaler, apply it, and confirm that the next plan is empty. See the [HorizontalPodAutoscaler v1 resource reference](../resources/horizontal_pod_autoscaler_v1.md#migrating-from-kubernetes_horizontal_pod_autoscaler) for further details.

## Resource: kubernetes_storage_class_v1

- **Replacement:** Changing `reclaim_policy` now replaces the storage class, because Kubernetes does not allow it to change on an existing object. Earlier versions planned an in-place update, never sent the new value to Kubernetes, and showed the same change again on the next plan. `storage_provisioner`, `volume_binding_mode`, `parameters` and `mount_options` still replace the class. Changes to `allowed_topologies` are now applied in place instead of replacing the class.
- **Empty collections:** If you explicitly configure `parameters = {}` or `mount_options = []`, the first plan shows a one-time in-place update from `null`, because SDKv2 stored them as `null`. The same applies to `labels = {}` and `annotations = {}`. None of these replaces the class.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a storage class configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the class, and applying it does not modify the Kubernetes object.
- **Null map entries:** `metadata.labels`, `metadata.annotations` and `parameters` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Import IDs are the storage class name. Identity imports are new and require Terraform 1.12 or later. For a storage class created with `generate_name`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Moving from kubernetes_storage_class

Terraform 1.8 or later supports moving from the deprecated `kubernetes_storage_class` resource to `kubernetes_storage_class_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_storage_class.example
  to   = kubernetes_storage_class_v1.example
}
```

Moved state shows the same one-time updates for empty collections. Verify that the plan does not replace the storage class. See the [StorageClass resource reference](../resources/storage_class_v1.md#metadata-and-upgrades) for further details.

## Resource: kubernetes_service_account_v1 and kubernetes_default_service_account_v1

If you already use either `_v1` resource, keep its existing address and block syntax. You do not need a `moved` block or to re-import the account.

- **Empty metadata maps:** The first plan after upgrading may change explicitly empty `labels` or `annotations` from `null` to `{}`, or omitted maps from `{}` to `null`. After importing, maps configured as `{}` can also show a one-time update from `null` to `{}`. These updates change Terraform state only.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement; review downstream changes that depend on these values.
- **Null map entries:** Annotation and label values must be non-null strings. Previously accepted entries such as `annotations = { owner = null }` are now rejected during validation. Remove these entries or provide string values before planning, applying, or destroying. Omitting the whole map or setting it to `null` remains supported.
- **Ignored metadata:** As with SDKv2, adding the first managed label or annotation can replace the entire live map, removing existing keys, including those matched by `ignore_labels` or `ignore_annotations`. This can also happen when adopting a default ServiceAccount with labels or annotations configured. Check existing metadata before applying.
- **Metadata after apply:** Right after create or update, `labels` and `annotations` that are not set in configuration are stored as `null` rather than the live values, for example when `kubernetes_default_service_account_v1` adopts an account that already has annotations. The next refresh records the live values, and plans are the same as before.
- **Import:** Use `namespace/name` for a string import ID. For an identity import, use `kind = "ServiceAccount"` and `api_version = "v1"`. An omitted `namespace` now uses `default`.
- **Default ServiceAccount import and moves:** When importing `kubernetes_default_service_account_v1` or moving state from `kubernetes_default_service_account`, the ID must name the `default` account, for example `my-namespace/default`. SDKv2 let you import another account, then planned to replace it. Existing state that refers to another account still refreshes and plans as before.
- **Plans without refresh:** After an in-place upgrade, `terraform plan -refresh=false` may show a one-time change from `""` to `null` for an omitted `generate_name`. This updates Terraform state only. A normal plan refreshes the value first, and a cross-type move converts it as part of the move.
- **Legacy token Secrets:** Import does not require access to legacy token Secrets. If a referenced Secret cannot be read, import succeeds with a warning and an empty `default_secret_name`. Accounts without token Secrets import without a token-discovery warning.
- **Unset automountServiceAccountToken:** A ServiceAccount without `automountServiceAccountToken`, such as one created with `kubectl create serviceaccount`, is now read as `automount_service_account_token = true`, as Kubernetes treats it. If you imported such an account with `automount_service_account_token = false`, the first plan after upgrading shows an in-place update that writes `false`; earlier versions never wrote it, and the token was still mounted.

To move from the deprecated `kubernetes_service_account` or `kubernetes_default_service_account` resource types, follow the [ServiceAccount](../resources/service_account_v1.md) and [default ServiceAccount](../resources/default_service_account_v1.md) migration notes. Cross-type moves require Terraform 1.8 or later.

### Configurations with both name and generate_name

For `kubernetes_service_account_v1`, setting both `metadata.name` and `metadata.generate_name` is now rejected during planning, even if `generate_name` is `""`. SDKv2 accepted both, but Kubernetes uses `name` when it is set. If you already manage an account with both arguments:

- If `generate_name = ""`, remove `generate_name` and keep `name`.
- If `generate_name` is non-empty, remove `name` and keep the original `generate_name`. The current ServiceAccount keeps its name; a future replacement can receive a new name generated from that prefix.

Removing or changing a stored non-empty `generate_name` replaces the ServiceAccount. Review the plan before applying either correction.

## Resource: kubernetes_limit_range_v1

- **Empty maps:** For `labels`, `annotations` or a limit map such as `min` or `max_limit_request_ratio`, the first plan may show `null` to `{}` when you explicitly configure `{}`, or `{}` to `null` when you omit the map and SDKv2 stored it as `{}` after a refresh. Both are one-time, in-place changes to Terraform state; the LimitRange is not modified. An import followed by a plan can show the same update for `{}` maps.
- **Empty spec block:** A configured `spec {}`, or a `spec` whose last `limit` was removed, is now kept in state as an empty block, so `length(spec)` is `1` instead of `0`. SDKv2 stored `spec = []` and planned `+ spec {}` after every apply. The first plan after upgrading shows that update once; applying it changes Terraform state only, and the next plan is empty.
- **Quantities:** Values in the limit maps keep the spelling you configure (for example `1000m`, `0.5` or `1024Mi`) even though the Kubernetes API returns the canonical form (`1`, `500m`, `1Gi`). SDKv2 showed an update on every plan for such values. After upgrading, the first plan shows a one-time, state-only update for them.
- **Validation:** Limit map values must be valid quantities. A value that does not parse, or a `null` entry such as `default = { cpu = null }`, is rejected during planning. SDKv2 failed at apply for an invalid quantity and silently dropped a `null` entry. Remove `null` entries or provide quantity strings.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a limit range configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the limit range.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Name and generated name:** Setting both `metadata.name` and `metadata.generate_name` is now rejected during planning. Keep `name`, or keep the original `generate_name` and remove `name`.
- **Import:** String import IDs must contain a non-empty namespace and name (`namespace/name`). Identity imports are new and require Terraform 1.12 or later; an omitted namespace defaults to `default`. For a limit range created with `generate_name`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Moving from kubernetes_limit_range

Terraform 1.8 or later supports moving from the deprecated `kubernetes_limit_range` resource to `kubernetes_limit_range_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_limit_range.example
  to   = kubernetes_limit_range_v1.example
}
```

Moved state shows the same one-time updates for empty maps and `spec {}`. Verify that the plan does not replace the limit range. See the [LimitRange resource reference](../resources/limit_range_v1.md#metadata-and-upgrades) for further details.

## Resource: kubernetes_config_map_v1

- **Existing state:** Upgrading does not require re-importing objects or manually editing state, including state written by provider 2.36.0 or earlier, before resource identity was introduced.
- **Empty maps:** For `metadata.labels`, `metadata.annotations`, `data` and `binary_data`, the first plan after upgrading may show a one-time in-place update between `null` and `{}`. SDKv2 stored these maps inconsistently: a newly created Config Map held `null` for a map, while any later refresh saved `{}` for every map that was empty. So an explicitly configured `{}` can show `null` to `{}`, and an omitted map can show `{}` to `null`. Either change only affects Terraform state. It is not a replacement, even when `immutable = true`, and applying it does not modify the Kubernetes object. Expressions that read an omitted map now see `null` rather than `{}`, so make them null-safe, for example `keys(coalesce(kubernetes_config_map_v1.example.binary_data, {}))`.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a Config Map configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the Config Map, even when it is immutable, and applying it does not modify the Kubernetes object.
- **Immutable Config Maps:** Replacement rules are unchanged. Once `immutable = true` is in state, changing `data`, `binary_data` or `immutable` replaces the Config Map; turning `immutable` on is an in-place update; metadata changes stay in place.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values, for example with `{ for k, v in { team = "a", owner = var.owner } : k => v if v != null }`. Omitting the whole map or setting it to `null` remains supported. A `null` entry in `data` or `binary_data`, such as `key = var.optional` with an unset variable, is still accepted and left out of the Config Map, as in earlier versions. After upgrading, the first plan shows it as a one-time in-place update (`+ "key" = null`) that only records it in Terraform state. Removing such a `key = null` entry from the configuration later also shows a one-time in-place update that does not change the Config Map.
- **Import:** Import IDs are `namespace/name`, and both parts must be non-empty. With Terraform 1.12 or later, an identity import that omits `namespace` now uses `default`, and the identity must set `kind = "ConfigMap"` and `api_version = "v1"`; earlier versions ignored both. After an import, `labels`, `annotations`, `data` or `binary_data` configured as `{}` show a one-time in-place update from `null` to `{}` that does not change the Config Map. For a Config Map created with `generate_name`, configure `generate_name` with the original prefix and omit `name` to avoid a replacement plan after import.

### Configurations with both name and generate_name

Setting both `metadata.name` and a non-empty `metadata.generate_name` is now rejected during planning. Earlier versions accepted it, and the Kubernetes API used `name` and ignored `generate_name`. For an existing Config Map previously managed with both arguments, remove `name` and keep the original `generate_name`. The current Config Map keeps its name, and a future replacement can receive a new name generated from that prefix.

Removing or changing a stored non-empty `generate_name` replaces the Config Map, so do not remove `generate_name` instead. Review the plan before applying the correction.

### Moving from kubernetes_config_map

Terraform 1.8 or later supports moving from the deprecated `kubernetes_config_map` resource to `kubernetes_config_map_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_config_map.example
  to   = kubernetes_config_map_v1.example
}
```

Moved state shows the same one-time update for empty maps. Verify that the plan does not replace the Config Map. See the [ConfigMap resource reference](../resources/config_map_v1.md#metadata-and-upgrades) for further details.

## Resource: kubernetes_resource_quota_v1

- **Empty maps and collections:** `labels = {}`, `annotations = {}`, `hard = {}`, `scopes = []` and `values = []` are kept as configured, where SDKv2 stored `null`. The first plan after upgrading can show a one-time in-place update for them that changes Terraform state only.
- **Quantities:** Values in `spec.hard` keep the spelling you configure (for example `2048Mi`) even though the Kubernetes API returns the canonical form (`2Gi`). After upgrading, the first plan shows a one-time, state-only update for them.
- **Scopes:** `scopes` and `scope_selector.match_expression.scope_name` now also accept `CrossNamespacePodAffinity` and `VolumeAttributesClass`, in addition to `BestEffort`, `NotBestEffort`, `Terminating`, `NotTerminating` and `PriorityClass`. `VolumeAttributesClass` needs Kubernetes 1.33 or later.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` shows a one-time in-place update for a resource quota configured with `name`, because SDKv2 stored the unset `generate_name` as `""` and it is now `null`. A normal, refresh-enabled plan shows no change for it. Neither replaces the resource quota.
- **Null map entries:** `metadata.labels`, `metadata.annotations` and `spec.hard` entries must not be `null`. SDKv2 silently dropped such entries; they are now rejected during planning. Remove them or provide values. Omitting the whole map or setting it to `null` remains supported.
- **Name and generated name:** Setting both `metadata.name` and `metadata.generate_name` is now rejected during planning. Removing `generate_name` replaces the resource quota; to keep it, remove `generate_name` and add `lifecycle { ignore_changes = [metadata[0].generate_name] }`.
- **Resource quota without a spec:** SDKv2 stored an omitted `spec` block as a `spec` with empty collections, and planned an update for it on every run. The first plan after upgrading shows that update once; applying it changes Terraform state only, and the next plan is empty. `spec {}` and `spec { hard = {} }`, which crashed SDKv2, now work.
- **Import:** String import IDs must contain a non-empty namespace and name (`namespace/name`). Identity imports are new and require Terraform 1.12 or later; an omitted namespace defaults to `default`.

### Moving from kubernetes_resource_quota

Terraform 1.8 or later supports moving from the deprecated `kubernetes_resource_quota` resource to `kubernetes_resource_quota_v1`. Change the resource type, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_resource_quota.example
  to   = kubernetes_resource_quota_v1.example
}
```

Moved state shows the same one-time updates as an upgrade. Verify that the plan does not replace the resource quota. See the [ResourceQuota resource reference](../resources/resource_quota_v1.md#behavior-notes) for its current behavior.

## Resource: kubernetes_secret_v1_data

The one-time updates below change Terraform state only. They do not update or replace the Secret.

- **Empty data map:** `data = {}` is now stored as `{}` instead of `null`. A normal plan shows no change. Running `terraform plan -refresh=false` immediately after upgrading shows a one-time update from `null` to `{}`. Expressions such as `coalesce(kubernetes_secret_v1_data.example.data, ...)` now return `{}` instead of the fallback.
- **Null data entries:** Entries such as `key = null` are still left out of the Secret, but are now kept in state. The first plan after upgrading shows a one-time update (`+ "key" = null`). Expressions that read `data` now see the key: `lookup` returns `null` instead of the fallback, and `keys()`, `length()` and `for` expressions include it.
- **Failed updates:** If an update fails, for example because another field manager owns a key, Terraform keeps the previous state instead of saving the planned values. The next plan shows the change again.
- **Omitted `force`:** An omitted `force` is now always `null` in state. Earlier versions could store `false` after `force` was set and later removed. In that case, the first plan after upgrading shows a one-time update from `false` to `null`. Removing `force = false` from the configuration now shows the same update.
- **Destroy errors:** If Terraform cannot read the Secret during destroy, for example because of a permission error or timeout, destroy now fails and the resource stays in state for a retry. Earlier versions dropped the resource from state without releasing its keys.

## Resource: kubernetes_config_map_v1_data

Any one-time updates shown after upgrading apply to Terraform state only; they do not update or replace the ConfigMap.

- **Empty data map:** Terraform now stores `data = {}` as `{}` instead of `null`. A normal plan refreshes state without planning an update. Running `terraform plan -refresh=false` immediately after upgrading shows a one-time state-only update from `null` to `{}`. Expressions using `coalesce` now return `{}` instead of the fallback.
- **Null data entries:** Entries such as `key = null` are still left out of the ConfigMap, but Terraform now keeps them in state. The first plan after upgrading shows a one-time state-only update (`+ "key" = null`). Expressions that read `data` now see the key: `lookup` returns `null` instead of the fallback, and `keys()`, `length()` and `for` expressions include it.
- **Failed updates:** If an update fails, for example because another field manager owns a key, Terraform keeps the previous state instead of saving the planned values. The next plan shows the change again.
- **Destroy errors:** If Terraform cannot read the ConfigMap during destroy, for example because of a permission error or timeout, destroy now fails and the resource stays in state for retry. Earlier versions could drop the resource from state without releasing its keys. An already deleted ConfigMap is not an error.

## Data source: kubernetes_namespace_v1

- **Required name:** Omitting `metadata.name` now fails validation instead of failing during the read.

## Data source: kubernetes_all_namespaces

Behavior is unchanged; no configuration updates are required.

## Version 4: Persistent volumes and claims

`kubernetes_persistent_volume_claim_v1` keeps its configuration syntax. In
`kubernetes_persistent_volume_v1`, `spec.claim_ref` changes from a block to an object
argument (`claim_ref = { ... }`), because Kubernetes sets it when a claim binds the
volume. Remove the `[0]` after `claim_ref` in references and `ignore_changes` paths.
Every other block, including `node_affinity` and `persistent_volume_source`, keeps
its syntax. Follow the [persistent volume instructions](../resources/persistent_volume_v1.md#upgrading-from-provider-3x)
and the [claim instructions](../resources/persistent_volume_claim_v1.md#upgrading-from-provider-3x).

Existing versioned resources upgrade at the same address without a moved block or
re-import, and an unchanged configuration normally plans no change. Moving from
`kubernetes_persistent_volume` and `kubernetes_persistent_volume_claim` requires
Terraform 1.8 or later and the documented `moved` block.

A persistent volume records `node_affinity` only when the configuration has it. A
volume whose node affinity something else set in Kubernetes, and whose configuration
leaves it out, can plan a one-time update that only changes state.

As for the other migrated resources, entries of `labels` and `annotations` must be
non-null strings: remove entries such as `owner = null`.

State schema versions increase from 0 to 1. Provider 3.x cannot read the upgraded
state. Back up state and recreate saved plans when upgrading. Until an apply or
`terraform apply -refresh-only` has rewritten the state, `terraform show` and
`terraform state show` fail with a schema version error; plans are not affected.
Run the first plan without `-target`: until a resource's state has been upgraded, a
targeted plan warns `Failed to decode resource from state` for the resources it skips.

During an in-place update, `metadata[0].generation` and `metadata[0].resource_version`
show `(known after apply)`. This does not itself indicate a change in Kubernetes.

## Version 4: PodDisruptionBudget

`kubernetes_pod_disruption_budget_v1.spec.selector` changes from a block to a
required object, and `match_expressions` becomes a list of objects. This is an
intentional version 4 configuration change. Plugin Framework also supports blocks;
workload selectors such as Deployment selectors retain their existing syntax.

Follow the [PDB migration instructions](../resources/pod_disruption_budget_v1.md#upgrading-the-provider)
for object syntax, references, `ignore_changes`, module variables, conditional
values, and Terraform JSON. `selector = {}` selects every pod in the namespace;
do not substitute it for an absent selector.

Existing versioned resources upgrade at the same address without a moved block
or re-import. Moving from the deprecated `kubernetes_pod_disruption_budget` is
unsupported because it uses `policy/v1beta1`, whose empty-selector semantics differ.

An omitted `match_expressions` can produce a one-time `[]` to `null` update.
Explicit empty label maps or expression values can normalize legacy `null` to
empty collections. These updates only change state, make no Kubernetes writes,
and do not replace the PDB. Changes to the actual specification still replace it.

State schema version increases from 0 to 1. Provider 3.x cannot read the upgraded
state. Back up state and recreate saved plans when upgrading.

## Version 4: Service

`kubernetes_service_v1` changes `spec.session_affinity_config` and its `client_ip`
child from blocks to object arguments. Both support values computed by Kubernetes.
The `metadata`, `spec`, and `port` blocks retain their syntax.

Follow the [Service migration instructions](../resources/service_v1.md#framework-migration-session-affinity-syntax)
for configuration, references, `ignore_changes`, module types, and automatic port allocation.
Existing versioned resources upgrade at the same address. Moving from
`kubernetes_service` requires Terraform 1.8 or later and the documented `moved` block.
State schema version increases to 2; provider 3.x cannot read the upgraded state.
Back up state and recreate saved plans when upgrading.

## Version 4: Networking

These resources intentionally adopt object arguments for singular nested objects.
This is a version 4 configuration change; Plugin Framework does not require every
singleton block to become an object. Apply the syntax changes only to the paths
listed in the resource guides. Workload selectors, such as Deployment selectors,
retain their existing block syntax.

| Resource | Blocks that become objects | Repeated blocks that become object lists |
| --- | --- | --- |
| [Ingress](../resources/ingress_v1.md) | `spec.default_backend`, `spec.rule[*].http`, path `backend`, and each backend's `resource`, `service`, and `service.port` | `spec.rule[*].http.path` |
| [IngressClass](../resources/ingress_class_v1.md) | `spec.parameters` | None |
| [NetworkPolicy](../resources/network_policy_v1.md) | `spec.pod_selector`, each ingress/egress peer's `pod_selector`, `namespace_selector`, and `ip_block` | Each selector's `match_expressions` |

Use `field = { ... }` for objects and `field = [{ ... }]` for repeated objects.
Replace affected `dynamic` blocks with object expressions or list comprehensions.
Remove `[0]` only for converted objects in references and `ignore_changes` paths;
keep indexes for `metadata`, `spec`, rules, paths, and other retained lists.
Update module variables from `list(object(...))` to `object(...)` for the singular
values. The linked resource guides include conditional and Terraform JSON examples.
Preserve the difference between an omitted selector and an empty selector: an empty
selector can select every pod or namespace.

Existing versioned resources upgrade at the same address. IngressClass and
NetworkPolicy support moves from their same-API deprecated aliases with Terraform
1.8 or later. The beta `kubernetes_ingress` resource is not a supported move source.

Explicit empty label maps or expression values can normalize legacy `null` to an
empty collection in a one-time update after upgrading. That update changes state
without writing to Kubernetes or replacing the resource; the next plan should be empty.

State schema versions increase from 0 to 1. Provider 3.x cannot read the upgraded
state. Back up state and recreate saved plans when upgrading.
