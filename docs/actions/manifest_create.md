---
subcategory: "manifest"
page_title: "Kubernetes: kubernetes_manifest_create"
description: |-
  Creates one Kubernetes object of any kind from its manifest, such as the request object an operator acts on, and can wait for the outcome the object reports.
---

# Action: kubernetes_manifest_create

Creates one Kubernetes object of any kind, built-in or custom, from its manifest, and can wait for the outcome the object reports.

Use it for objects that ask for something to be done once: the request an operator acts on, such as a backup, a restore, a snapshot or a pipeline run. Creating the object starts the work, and its status says how the work ended. To keep an object in place and track it, use the [`kubernetes_manifest_v2`](../resources/manifest_v2.md) resource: replacing that resource deletes the earlier object, which for a request object can delete what it produced.

~> **Note:** Actions need Terraform 1.14 or later.

- **Every invocation creates an object.** Invoking the action twice asks for the work twice.
- **The action never changes or deletes an object.** Terraform does not track what it creates. Removing finished requests is left to the operator or to you.
- **The action returns no values.** The generated name appears in the progress output, and nothing else in the configuration can refer to it.

## Example Usage

### Ask an operator for a backup and wait for it

`Backup` stands for a custom kind whose controller reports progress in `status.phase`.

```terraform
action "kubernetes_manifest_create" "backup" {
  config {
    manifest = {
      apiVersion = "example.com/v1"
      kind       = "Backup"
      metadata = {
        namespace    = "database"
        generateName = "orders-pre-upgrade-"
      }
      spec = {
        cluster = "orders"
      }
    }

    wait {
      fields = {
        "status.phase" = "^completed$"
      }
    }

    failure {
      fields = {
        "status.phase" = "^failed$"
      }
    }

    timeout = "30m"
  }
}
```

```shell
terraform apply -invoke=action.kubernetes_manifest_create.backup
```

### Take the backup before a resource is updated

```terraform
resource "terraform_data" "database_version" {
  input = var.database_version
  lifecycle {
    action_trigger {
      events  = [before_update]
      actions = [action.kubernetes_manifest_create.backup]
    }
  }
}
```

The trigger fires on any update of that resource. With the default `on_failure`, a backup that fails or times out stops the apply before the update.

### Wait for a status condition, from YAML

```terraform
action "kubernetes_manifest_create" "run" {
  config {
    yaml_body = file("${path.module}/run.yaml")

    wait {
      condition {
        type = "Succeeded"
      }
    }

    failure {
      condition {
        type   = "Succeeded"
        status = "False"
      }
    }
  }
}
```

## Argument Reference

The following arguments are supported in the `config` block. Set exactly one of `manifest` and `yaml_body`.

* `manifest` - (Optional) The object to create, as an object value with `apiVersion`, `kind` and `metadata`.
* `yaml_body` - (Optional) The object to create, as YAML or JSON text holding one object.
* `timeout` - (Optional) How long to wait for the conditions of `wait`, as a duration such as `90s` or `30m`. Defaults to `10m`.
* `wait` - (Optional) What the created object must show before the action succeeds. All of it must hold. Without this block the action ends when the object is created. See [wait](#wait).
* `failure` - (Optional) What shows that the object failed. As soon as any of it holds, the action fails without waiting for the timeout. Needs `wait`. See [failure](#failure).

The manifest sets `metadata.generateName` or `metadata.name`. With `generateName` every invocation creates a new object. A fixed `name` cannot be used again while that object exists: a second invocation fails, and the action does not take the object over. Once the object is deleted, the name is free and the next invocation creates it again. An object of a namespaced kind without `metadata.namespace` is created in `default`.

### wait

At least one of `fields`, `condition` and `ready` must be set. A block that waits for nothing is an error, and so is a pattern that is `null`.

* `fields` - (Optional) Fields to wait for, as a map of field path to a regular expression the value must match, for example `{ "status.phase" = "^completed$" }`. Use `*` to wait for any value.
* `condition` - (Optional) An entry of `status.conditions` to wait for. May be repeated.
    * `type` - (Required) The type of the condition.
    * `status` - (Optional) The status of the condition. Defaults to `True`.
* `ready` - (Optional) Wait until the object is ready by the rules of its kind, such as a Job that completed. A kind without such rules and without status conditions counts as ready after 10 seconds, so give `fields` or `condition` for it.

### failure

At least one of `fields` and `condition` must be set.

* `fields` - (Optional) Fields that show a failure, as a map of field path to a regular expression, for example `{ "status.phase" = "^failed$" }`. Use `*` for any value, such as an error message that is only set on failure.
* `condition` - (Optional) An entry of `status.conditions` that shows a failure. May be repeated.
    * `type` - (Required) The type of the condition.
    * `status` - (Optional) The status of the condition. Defaults to `True`.

## Behavior

- **Without `wait`, success means the cluster accepted the object.** With `wait`, it means the object this invocation created reached the state. The wait follows that object: if it is deleted and another one is created under its name, the action fails.
- **The request to create the object is sent once.** When its outcome is not known, for example because the connection broke or the server failed while handling it, the action fails with `Creation outcome unknown` and does not send it again. Check whether the object exists before invoking the action again.
- **A failure or a timeout fails the action and leaves the object as it is.** The error names the object and its last status. A timeout does not stop the work the object asked for.
- **A pattern matches anywhere in the value** unless it is anchored, so `^failed$` is safer than `failed`.
- **The cluster validates the manifest.** A field the kind does not have is an error, and so is a kind the cluster does not serve, such as a custom resource whose definition is not installed.

The credentials of the provider need `create` and `get` on the kind. `watch` on it is optional: without it the action polls the object. An object that is deleted within a few seconds of reaching the state `wait` asks for, such as a Job with `ttlSecondsAfterFinished = 0`, needs `watch`: polling may not see that state, and the action then fails.
