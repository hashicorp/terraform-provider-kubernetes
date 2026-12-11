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
| Resource | `kubernetes_secret_v1` | v3.7.0 | [Secret resource](#resource-kubernetes_secret_v1) |
| Resource | `kubernetes_limit_range_v1` | v3.7.0 | [LimitRange resource](#resource-kubernetes_limit_range_v1) |
| Resource | `kubernetes_config_map_v1` | v3.7.0 | [ConfigMap resource](#resource-kubernetes_config_map_v1) |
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

## Resource: kubernetes_secret_v1

- **Existing state:** Upgrading does not require re-importing Secrets or editing state, including Secrets created before resource identity was added in v2.38.0. The in-place updates described below change only Terraform state: applying them does not write to the Secret or replace it, also when `immutable = true`, except where noted.
- **Empty metadata maps:** Explicit `labels = {}` or `annotations = {}` can require a one-time in-place update from SDKv2's `null`. Conversely, a Secret updated or imported with an earlier provider version may have stored empty maps that now change to `null` when omitted from configuration.
- **Empty data maps:** SDKv2 treated `null` and `{}` as the same value for `data` and `binary_data`. Now `data = {}` or `binary_data = {}` plans an in-place update when state holds `null`, and an omitted `binary_data` plans an update when state holds `{}`. This can appear once after upgrading or importing, and again whenever the configuration switches between the two.
- **Write-only attributes (`data_wo` and `binary_data_wo`):**
  - Configuring `data_wo` now requires `data_wo_revision`, and configuring `binary_data_wo` now requires `binary_data_wo_revision`. Earlier versions accepted write-only maps without a revision and created the Secret without those values.
  - A write-only map can no longer be combined with a normal one: `data` with `binary_data_wo`, or `binary_data` with `data_wo`, fails during planning. Earlier versions never wrote `data` configured next to `binary_data_wo`, and a change to `binary_data` deleted the `data_wo` values from the Secret. Use both write-only maps (`data_wo` and `binary_data_wo`), both normal maps, or two Secrets. When moving from the deprecated `kubernetes_secret` with a `moved` block, change such a configuration in the same step.
  - The same key can no longer be set in both `data` and `binary_data`, or in both `data_wo` and `binary_data_wo`. The Secret holds one value per key, so earlier versions kept one of the two values and planned a change on every run.
  - Values in `binary_data` and `binary_data_wo` must be valid base64, checked during planning. Earlier versions skipped a `binary_data_wo` value that was not base64 without an error, leaving its key out of the Secret, and reported an invalid `binary_data` value only during apply.
  - Switching from `data` to `data_wo` (or importing a Secret into a write-only configuration) now clears `data` to `null` in Terraform state instead of keeping stale plain-text values. Existing Secrets upgraded from an earlier version that still hold stale `data` alongside an active write-only revision show a one-time state-only update clearing `data` to `null` without modifying the Secret.
  - Changing `data_wo_revision` or `binary_data_wo_revision` when `immutable = true` now plans a replacement, matching `data` and `binary_data`, instead of failing the Kubernetes API update.
  - Switching from `data_wo` back to `data` (or `binary_data_wo` back to `binary_data`) now converges in a single apply.
  - With both `data_wo` and `binary_data_wo`, changing one revision writes that map's new values and keeps the other map's keys in the Secret; earlier versions deleted them. The other map is written as configured, so a change to it made without a new revision is written along with it.
  - Clearing `data` from state does not remove the old values from earlier state snapshots, such as versions kept by a remote backend. If you switched to write-only attributes to keep a value out of state, rotate that value.
- **Timeouts:** Changing or removing only `timeouts` now plans an in-place update; earlier versions planned no change. After upgrading, a stored `timeouts.create` that no longer matches the configuration shows a one-time in-place update.
- **Computed metadata:** During updates, `metadata[0].generation` and `metadata[0].resource_version` can be `(known after apply)` until read from the API. This does not itself indicate replacement.
- **Omitted `data`:** When `data` is not configured, it is `(known after apply)` in an update that removes `data_wo_revision` or `binary_data_wo_revision`, or that moves a key from `data` into `binary_data`. The apply then stores the Secret's current keys, as earlier versions did after the apply.
- **Plans without refresh:** Immediately after upgrading, `terraform plan -refresh=false` may show a one-time in-place update for an omitted `metadata.generate_name` (`""` to `null`), and for a removed `data_wo_revision` or `binary_data_wo_revision` that earlier versions stored as `0` (`0` to `null`). A normal, refresh-enabled plan shows no change for them.
- **Null map entries:** `metadata.labels` and `metadata.annotations` entries must contain non-null strings. Remove entries such as `owner = null` or provide string values. Omitting the whole map or setting it to `null` remains supported. A `null` entry in `data` or `binary_data` is still accepted and left out of the Secret, but its key still counts for the duplicate-key check: `data = { k = null }` with `binary_data = { k = "AQID" }` fails during planning.
- **Import:** IDs must contain a non-empty namespace and name (`namespace/name`). Identity imports require Terraform 1.12 or later and now default an omitted namespace to `default`; earlier versions did not apply this default. Identity imports must use `kind = "Secret"`, `api_version = "v1"` and a non-empty `name`. For a Secret created with `generate_name`, configure the original prefix and omit `name` to avoid a replacement plan after import. The Secret does not store `wait_for_service_account_token`, so an import now records its default `true`: with the argument omitted the import plans no change (earlier versions planned an update to `true`), and with `wait_for_service_account_token = false` it plans a state-only update. A Secret imported with an earlier provider version and configured with `false` shows that state-only update once after upgrading.
- **Secret type:** `type = ""` is rejected during planning. The API stores an empty type as `Opaque`, so earlier versions replaced such a Secret on every apply. Omit `type`, or set it to `Opaque`.
- **Service account token wait:** When waiting for the token times out, the error now shows the wait error and the Secret's last warning events, and state keeps the Secret's `uid` and `resource_version`. A change of only `wait_for_service_account_token` no longer sends an empty update request to the API.
- **Deleted `binary_data` keys:** A key that was removed from the Secret outside Terraform is now absent from `binary_data` in state, so the next plan shows it being added back, instead of an empty value changing.

### Configurations with both name and generate_name

Setting both `metadata.name` and `metadata.generate_name` is now rejected during planning, including `generate_name = ""`. For an existing Secret previously managed with both arguments:

- If `generate_name = ""`, remove `generate_name` and keep `name`.
- If `generate_name` is non-empty, remove `name` and keep the original `generate_name`. The current Secret keeps its name; a future replacement can receive a new name generated from that prefix.

Removing or changing a stored non-empty `generate_name` replaces the Secret. Review the plan before applying either correction.

### Moving from kubernetes_secret

Terraform 1.8 or later supports moving from the deprecated `kubernetes_secret` resource to `kubernetes_secret_v1`. Change the resource type, keep its configuration, update references, and add a `moved` block:

```terraform
moved {
  from = kubernetes_secret.example
  to   = kubernetes_secret_v1.example
}
```

Moved state can show the one-time updates described above for explicit empty `labels` or `annotations`, `data` and `binary_data`, and `timeouts`. With `-refresh=false`, the first plan after the move can also show an in-place update with no changed attributes, because Terraform marks `data` and `binary_data` as sensitive again; a normal plan does not show it, and it does not modify the Secret. Verify that the plan does not replace the Secret. See the [Secret resource reference](../resources/secret_v1.md#metadata-and-upgrades) for further details.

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

## Data source: kubernetes_namespace_v1

- **Required name:** Omitting `metadata.name` now fails validation instead of failing during the read.

## Data source: kubernetes_all_namespaces

Behavior is unchanged; no configuration updates are required.