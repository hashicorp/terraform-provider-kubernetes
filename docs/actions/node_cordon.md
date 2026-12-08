---
subcategory: "core/v1"
page_title: "Kubernetes: kubernetes_node_cordon"
description: |-
  Makes one node, or the nodes a label selector matches, unschedulable, as kubectl cordon does.
---

# Action: kubernetes_node_cordon

Makes one node, or the nodes a label selector matches, unschedulable, as `kubectl cordon` does. No new pod is scheduled on the nodes, and the pods that run there stay. On a node that is already unschedulable it changes nothing.

Use it to keep new pods off nodes while the running ones finish, or to hold a node for inspection. [`kubernetes_node_drain`](node_drain.md) also evicts the pods, and [`kubernetes_node_uncordon`](node_uncordon.md) makes the nodes schedulable again.

~> **Note:** Actions need Terraform 1.14 or later.

- **The nodes stay unschedulable until something uncordons them.** Terraform does not track that state or undo it.
- **Pods of DaemonSets are still scheduled on an unschedulable node.**

## Example Usage

### Stop scheduling on a node group that is being replaced

```terraform
# Stands for the resource that manages the node group that takes over.
resource "terraform_data" "green_nodes" {
  input = "green"
  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.kubernetes_node_cordon.blue]
    }
  }
}

action "kubernetes_node_cordon" "blue" {
  config {
    label_selector = "node-group=blue"
  }
}
```

### Cordon one node on demand

```terraform
action "kubernetes_node_cordon" "worker" {
  config {
    name = "worker-1"
  }
}
```

```shell
terraform apply -invoke=action.kubernetes_node_cordon.worker
```

## Argument Reference

The following arguments are supported in the `config` block. Set exactly one of `name` and `label_selector`.

* `name` - (Optional) Name of one node.
* `label_selector` - (Optional) Label selector of the nodes, such as `node-group=blue` or `node-group in (blue, green)`, in the form `kubectl` takes with `--selector`. It must name at least one label and match at least one node: a selector without a match fails the action and changes no node.

An empty `name` or `label_selector` is an error, also when the value is only known during the apply. The action never falls back to all nodes.

The credentials of the provider need `get` and `patch` on nodes, and `list` on nodes with `label_selector`.
