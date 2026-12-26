# Copyright IBM Corp. 2017, 2026
# SPDX-License-Identifier: MPL-2.0

data "kubernetes_resource" "test" {
  api_version = var.group_version
  kind        = var.kind
  metadata {
    name      = var.name
    namespace = var.namespace
  }
}

data "kubernetes_resources" "test" {
  api_version = var.group_version
  kind        = var.kind
  namespace   = var.namespace
}
