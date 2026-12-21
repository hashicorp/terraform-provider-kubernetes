---
subcategory: ""
page_title: "Kubernetes: Upgrade Guide for Kubernetes Provider v3.3.0+ Plugin Framework"
description: |-
  Upgrade checks and behavior changes for resources and data sources migrating to the Terraform Plugin Framework in Kubernetes provider v3.3.0 and later.
---

# Plugin Framework migration

Starting with Kubernetes provider v3.3.0, existing resources and data sources are being migrated incrementally from the Terraform Plugin SDKv2 to the [Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework). This guide collects the upgrade steps and behavior changes and will grow as more resources are migrated.

Goal is to avoid breaking changes and preserve existing configurations, state, and Kubernetes objects. However, fixing incorrect behavior and handling empty values more precisely can change validation or plans for some configurations. The Kubernetes API versions used by these resources do not change.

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
| Resource | `kubernetes_certificate_signing_request_v1` | v3.7.0 | [CertificateSigningRequest resource](#resource-kubernetes_certificate_signing_request_v1) |
| Data source | `kubernetes_namespace_v1` | v3.3.0 | [Namespace data source](#data-source-kubernetes_namespace_v1) |
| Data source | `kubernetes_all_namespaces` | v3.3.0 | [All namespaces data source](#data-source-kubernetes_all_namespaces) |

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

## Resource: kubernetes_certificate_signing_request_v1

This is a logical resource: the CertificateSigningRequest is deleted from Kubernetes once the certificate is issued, and only Terraform state holds the result. The one-time updates below change only Terraform state. They do not replace the resource or issue a new certificate, and the next plan is empty.

- **Existing state:** Upgrading does not require re-importing, re-issuing certificates, or editing state. The stored `certificate` and `id` are kept.
- **Timeouts:** Adding, changing or removing `timeouts.create` now plans an in-place update that stores the configured value. SDKv2 planned no change and kept the previous value. State written by an earlier version whose stored `timeouts.create` no longer matches the configuration shows this as a one-time in-place update after upgrading.
- **Empty metadata maps:** An explicit `labels = {}` or `annotations = {}` can require a one-time in-place update that stores the configured `{}`. Omitted maps can similarly normalize from `{}` to `null`. These updates change only state.
- **Legacy zero values:** The first plan after upgrading can show a one-time in-place update from SDKv2's `""` for an omitted `metadata.generate_name` to `null`, or from its `0` for an omitted `spec.expiration_seconds` to `null`. State from before v2.32.0 lacks `expiration_seconds`, so that older shape can plan without this normalization. These transitions never replace the resource or issue a new certificate.
- **Computed metadata:** During these updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)`. They keep their stored values.
- **Labels and annotations changes:** Changing the keys or values of `metadata.labels` or `metadata.annotations` now replaces the resource and issues a new certificate. Earlier versions planned an in-place update that always failed with `doesn't support update`. Other metadata and spec changes replace the resource, as before.
- **Expiration seconds:** `spec.expiration_seconds` must be between 600 (the Kubernetes minimum) and 2147483647. Earlier versions accepted smaller or larger values, kept them in state and never sent them, so the certificate got the signer's default lifetime. Remove the attribute or set at least 600; the change replaces the resource and issues a certificate with the requested lifetime.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `app = null` or provide string values. Omitting the whole map or setting it to `null` remains supported.
- **Import:** Unchanged from SDKv2. Import IDs are the CertificateSigningRequest name, and import recovers only `id` because the CertificateSigningRequest no longer exists, so the next plan replaces the resource.
- **Deprecated alias:** `kubernetes_certificate_signing_request` remains on SDKv2 because it uses the removed `certificates/v1beta1` API and has an incompatible schema. It cannot be moved to `_v1` with a `moved` block. To switch, remove the `kubernetes_certificate_signing_request` block and add a `kubernetes_certificate_signing_request_v1` block with `spec.signer_name` set; the next apply issues a new certificate.

## Data source: kubernetes_namespace_v1

- **Required name:** Omitting `metadata.name` now fails validation instead of failing during the read.

## Data source: kubernetes_all_namespaces

Behavior is unchanged; no configuration updates are required.
