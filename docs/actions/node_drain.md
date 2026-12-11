---
subcategory: "core/v1"
page_title: "Kubernetes: kubernetes_node_drain"
description: |-
  Makes one node, or the nodes a label selector matches, unschedulable and evicts their pods, as kubectl drain does.
---

# Action: kubernetes_node_drain

Makes one node, or the nodes a label selector matches, unschedulable and evicts their pods, as `kubectl drain` does, so that the machines behind the nodes can be maintained or removed. Evictions honor pod disruption budgets, and the action waits until the pods have left the nodes.

The nodes stay unschedulable afterwards. [`kubernetes_node_uncordon`](node_uncordon.md) makes them schedulable again. To stop scheduling without evicting pods, use [`kubernetes_node_cordon`](node_cordon.md).

Use it for nodes that nothing else drains, or to move workloads off a node group at a point you choose. Many services that manage node groups drain the nodes themselves when a group is removed or updated.

~> **Note:** Actions need Terraform 1.14 or later. Triggers on `before_destroy` and the `caller` symbol need Terraform 1.16 or later.

!> **Warning:** Draining a node stops the pods that run on it. With `force`, pods that no controller manages are deleted and nothing creates them again. With `delete_emptydir_data`, the data in `emptyDir` volumes of the evicted pods is lost.

## Example Usage

### Drain a node group before it is removed

A node group is one resource but many nodes, whose names Terraform does not know. The label that the group puts on its nodes selects them. `caller` is the resource that triggers the action, so one action serves every group.

```terraform
# Stands for the resource that manages a node group.
resource "terraform_data" "node_group" {
  for_each = toset(["blue", "green"])
  input    = each.key
  lifecycle {
    action_trigger {
      events  = [before_destroy]
      actions = [action.kubernetes_node_drain.group]
    }
  }
}

action "kubernetes_node_drain" "group" {
  config {
    label_selector = "node-group=${caller.output}"
    timeout        = "30m"
  }
}
```

When the drain fails, a `terraform apply` that removes or replaces the resource stops and keeps it. A destroy run does not: `terraform destroy` and `terraform apply -destroy` report the failed action as a warning and destroy the resource anyway.

### Drain one node before its machine is destroyed

```terraform
# Stands for the resource that manages the machine behind the node.
resource "terraform_data" "worker" {
  input = "worker-1"
  lifecycle {
    action_trigger {
      events  = [before_destroy]
      actions = [action.kubernetes_node_drain.worker]
    }
  }
}

action "kubernetes_node_drain" "worker" {
  config {
    name                 = caller.output
    delete_emptydir_data = true
    timeout              = "15m"
  }
}
```

### Drain a node for maintenance, then return it to service

```terraform
resource "terraform_data" "kernel" {
  input = var.kernel_version
  lifecycle {
    action_trigger {
      events  = [before_update]
      actions = [action.kubernetes_node_drain.worker_1]
    }
    action_trigger {
      events  = [after_update]
      actions = [action.kubernetes_node_uncordon.worker_1]
    }
  }
}

action "kubernetes_node_drain" "worker_1" {
  config {
    name = "worker-1"
  }
}

action "kubernetes_node_uncordon" "worker_1" {
  config {
    name = "worker-1"
  }
}
```

### Drain on demand

```shell
terraform apply -invoke=action.kubernetes_node_drain.worker_1
```

## Argument Reference

The following arguments are supported in the `config` block. Set exactly one of `name` and `label_selector`.

* `name` - (Optional) Name of one node.
* `label_selector` - (Optional) Label selector of the nodes, such as `node-group=blue` or `node-group in (blue, green)`, in the form `kubectl` takes with `--selector`. It must name at least one label.

An empty `name` or `label_selector` is an error, also when the value is only known during the apply. The action never falls back to all nodes.

* `ignore_daemonsets` - (Optional) Leave the pods of DaemonSets on the node, since their controller would create them again at once. When `false`, such a pod makes the action fail. Defaults to `true`.
* `delete_emptydir_data` - (Optional) Evict pods that use `emptyDir` volumes, whose data is deleted with the pod. When `false`, such a pod makes the action fail. Defaults to `false`.
* `force` - (Optional) Delete pods that no controller manages, which nothing creates again. When `false`, such a pod makes the action fail. Defaults to `false`.
* `grace_period_seconds` - (Optional) Seconds each pod is given to stop. `0` stops pods at once. Defaults to the period each pod sets.
* `timeout` - (Optional) How long to wait for the pods to leave the nodes, in total, as a duration such as `90s` or `10m`. Defaults to `10m`.

## Behavior

- **Several nodes are made unschedulable first, then emptied one at a time,** in the order of their names. An evicted pod therefore cannot move to a node whose turn comes later.
- **A selector takes all its nodes out of scheduling together.** That suits a group that is being removed or replaced. Pods that can run only on those nodes stay pending until the nodes are uncordoned, so for maintenance that keeps a group in service, drain its nodes one at a time by `name`.
- **An eviction that a disruption budget refuses is tried again every 5 seconds** until it is allowed or the timeout passes.
- **A node that cannot be emptied stays unschedulable, and the action fails.** A pod that blocks the drain, such as a pod without a controller, fails its node at once, and the action moves on to the next node. An eviction that a disruption budget keeps refusing uses up the remaining `timeout` instead, so the nodes whose turn has not come stay unschedulable with their pods. The error names each node that was not drained. Pods that already left a node are not brought back.
- **Pods that block a drain are named before any pod of that node is evicted:** pods without a controller, pods with `emptyDir` volumes and, with `ignore_daemonsets = false`, pods of DaemonSets.
- **A selector that matches no node fails the action,** as a `name` that no node has does. It is most often a misspelled label, and no node is changed. Where no match is acceptable, such as for a group that may be empty, `on_failure = continue` on the trigger turns a failed action into a warning. That applies to every failure of the action, not only to this one.
- **The action ends when the pods have left the nodes.** It does not wait for their replacements to become ready on other nodes.
- **Draining a node that is already drained changes nothing.**
- **Invocations of several resources can run at the same time,** for example when Terraform destroys several machines at once. Pod disruption budgets are what limits how many pods of a workload are down together.

The credentials of the provider need `get` and `patch` on nodes, `list` on nodes with `label_selector`, `list` and `get` on pods in all namespaces, `create` on `pods/eviction`, and `get` on DaemonSets.
