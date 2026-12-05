# Copyright IBM Corp. 2017, 2026
# SPDX-License-Identifier: MPL-2.0

# The kubelet sub-keys have different shapes: systemReserved and kubeReserved
# carry cpu/memory/ephemeral-storage, evictionHard carries entirely different
# keys, and maxPods is a scalar.
resource "kubernetes_manifest" "test" {
  manifest = {
    apiVersion = var.group_version
    kind       = var.kind
    metadata = {
      name      = var.name
      namespace = var.namespace
    }
    spec = {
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
        maxPods = 110
      }
    }
  }
}
