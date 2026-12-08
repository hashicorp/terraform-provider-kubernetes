---
subcategory: "apps/v1"
page_title: "Kubernetes: kubernetes_rollout_restart"
description: |-
  Restarts the pods of a Deployment, StatefulSet or DaemonSet, as kubectl rollout restart does, and waits for the rollout.
---

# Action: kubernetes_rollout_restart

Restarts the pods of a Deployment, StatefulSet or DaemonSet, as `kubectl rollout restart` does. The action sets the `kubectl.kubernetes.io/restartedAt` annotation on the pod template, and the workload replaces its pods by its own update strategy. By default the action then waits for the rollout to complete, and fails with the reason the pods give when it does not.

Use it to restart a workload when something it reads at startup changes, such as a ConfigMap or a Secret, or to restart a workload on demand.

~> **Note:** Actions need Terraform 1.14 or later.

- **Every invocation starts a new rollout.** Invoking the action twice restarts the pods twice. The restart is recorded to the second, as `kubectl` records it, so two invocations within the same second are one restart.
- **The action runs only when Terraform invokes it:** from the `action_trigger` of a resource, or with `terraform apply -invoke`. A change made outside Terraform restarts nothing.
- **The workload can be managed by anything:** a resource of this provider, another tool, or the cluster itself.

## Example Usage

### Restart a Deployment when its ConfigMap changes

```terraform
resource "kubernetes_config_map_v1" "app" {
  metadata {
    name      = "app-config"
    namespace = "prod"
  }
  data = {
    "settings.yaml" = file("${path.module}/settings.yaml")
  }
  lifecycle {
    action_trigger {
      events  = [after_update]
      actions = [action.kubernetes_rollout_restart.app]
    }
  }
}

action "kubernetes_rollout_restart" "app" {
  config {
    kind      = "Deployment"
    name      = "app"
    namespace = "prod"
  }
}
```

- **Name the workload with a literal or a local value, not a reference to its resource.** A workload that reads the ConfigMap depends on it, so a reference from the action back to the workload is a dependency cycle, which Terraform rejects.
- **Trigger on `after_update` only.** When the ConfigMap is created, the workload that reads it does not exist yet.
- **A workload that changes in the same apply rolls out twice:** once for the restart and once for its own change.

### Restart on demand

```shell
terraform apply -invoke=action.kubernetes_rollout_restart.app
```

### Restart several workloads

A trigger names each instance of an action that uses `for_each`.

```terraform
action "kubernetes_rollout_restart" "workers" {
  for_each = toset(["ingest", "export"])
  config {
    kind      = "StatefulSet"
    name      = each.key
    namespace = "prod"
    timeout   = "20m"
  }
}

resource "kubernetes_secret_v1" "credentials" {
  # ...
  lifecycle {
    action_trigger {
      events = [after_update]
      actions = [
        action.kubernetes_rollout_restart.workers["ingest"],
        action.kubernetes_rollout_restart.workers["export"],
      ]
    }
  }
}
```

## Argument Reference

The following arguments are supported in the `config` block:

* `kind` - (Required) Kind of the workload: `Deployment`, `StatefulSet` or `DaemonSet`.
* `name` - (Required) Name of the workload.
* `namespace` - (Optional) Namespace of the workload. Defaults to `default` when it is not set; an empty value is an error.
* `wait` - (Optional) Wait for the rollout to complete, and fail when it does not. Defaults to `true`.
* `timeout` - (Optional) How long to wait for the rollout, as a duration such as `90s` or `10m`. Defaults to `10m`.

## Behavior

- **Nothing changes when the action cannot start.** It fails before the restart when the workload does not exist, or when a Deployment is paused, which would hold the restart back until it is resumed.
- **A rollout that does not complete fails the action, but stays requested.** The cluster keeps working on it. The error names the last rollout status and, where the pods give one, the reason they are not running, such as an image that cannot be pulled.
- **The `OnDelete` update strategy restarts no pod by itself.** For a StatefulSet or DaemonSet that uses it, the action sets the annotation, warns and does not wait: each pod restarts when it is deleted.

## Workloads managed by this provider

The restart leaves an annotation on the pod template. The resource that manages the workload treats it as follows:

- **`kubernetes_deployment_v1`, `kubernetes_stateful_set_v1`, `kubernetes_daemon_set_v1` and `kubernetes_manifest_v2`** do not report it as a change, unless the configuration sets it.
- **The deprecated `kubernetes_deployment`, `kubernetes_stateful_set` and `kubernetes_daemonset`** plan to remove it, and removing it restarts the pods a second time. Move the resource to its versioned type, or add this rule to it:

```terraform
lifecycle {
  ignore_changes = [spec[0].template[0].metadata[0].annotations["kubectl.kubernetes.io/restartedAt"]]
}
```

- **`kubernetes_manifest`** plans to remove it when its manifest sets annotations on the pod template, and that apply fails. Manage such a workload with `kubernetes_manifest_v2`.

## Permissions

The credentials of the provider need `get` and `patch` on the workload. `watch` on the workload and `list` on pods are optional: without them the action polls the workload, and reports a rollout that did not complete without the reason its pods give.
