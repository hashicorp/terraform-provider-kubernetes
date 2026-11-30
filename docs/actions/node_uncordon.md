---
subcategory: "core/v1"
page_title: "Kubernetes: kubernetes_node_uncordon"
description: |-
  Makes one node, or the nodes a label selector matches, schedulable again, as kubectl uncordon does.
---

# Action: kubernetes_node_uncordon

Makes one node, or the nodes a label selector matches, schedulable again, as `kubectl uncordon` does, for example after [`kubernetes_node_cordon`](node_cordon.md) or [`kubernetes_node_drain`](node_drain.md) and maintenance of the nodes. On a node that is already schedulable it changes nothing.

Pods that left a node are not moved back: the scheduler places new pods on it as they are created.

~> **Note:** Actions need Terraform 1.14 or later.

## Example Usage

```terraform
action "kubernetes_node_uncordon" "batch" {
  config {
    label_selector = "node-group=batch"
  }
}
```

```shell
terraform apply -invoke=action.kubernetes_node_uncordon.batch
```

See [`kubernetes_node_drain`](node_drain.md) for a drain and an uncordon around a change.

## Argument Reference

The following arguments are supported in the `config` block. Set exactly one of `name` and `label_selector`.

* `name` - (Optional) Name of one node.
* `label_selector` - (Optional) Label selector of the nodes, such as `node-group=blue` or `node-group in (blue, green)`, in the form `kubectl` takes with `--selector`. It must name at least one label. A selector that matches no node is a warning, and the action does nothing.

The credentials of the provider need `get` and `patch` on nodes, and `list` on nodes with `label_selector`.
