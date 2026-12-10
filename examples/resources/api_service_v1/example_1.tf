resource "kubernetes_api_service_v1" "example" {
  metadata {
    name = "v1beta1.metrics.example.com"
  }

  spec {
    group                  = "metrics.example.com"
    group_priority_minimum = 100
    version                = "v1beta1"
    version_priority       = 100

    service {
      name      = "metrics-server"
      namespace = "kube-system"
    }
  }
}
