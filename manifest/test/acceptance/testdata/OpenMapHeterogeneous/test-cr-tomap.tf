# Copyright IBM Corp. 2017, 2026
# SPDX-License-Identifier: MPL-2.0

# The configuration reported in issue #3026, which builds the kubelet block
# with a for-expression that wraps every value in tomap(). This makes the
# configuration type Map[Map[String]] while the API server's response decodes
# to objects, which previously produced an inconsistent-result-after-apply
# error and replaced the resource on every apply.
locals {
  kubelet = {
    systemReserved = {
      cpu                 = "400m"
      memory              = "0.5Gi"
      "ephemeral-storage" = "1Gi"
    }
    kubeReserved = {
      cpu                 = "300m"
      memory              = "1Gi"
      "ephemeral-storage" = "1Gi"
    }
    evictionHard = {
      "memory.available" = "0.5Gi"
      "nodefs.available" = "10%"
    }
  }
}

resource "kubernetes_manifest" "test" {
  manifest = {
    apiVersion = var.group_version
    kind       = var.kind
    metadata = {
      name      = var.name
      namespace = var.namespace
    }
    spec = {
      kubelet = { for k, v in local.kubelet : k => tomap(v) }
    }
  }
}
