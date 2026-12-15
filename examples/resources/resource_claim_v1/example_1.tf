resource "kubernetes_resource_claim_v1" "example" {
  metadata {
    name      = "shared-gpu"
    namespace = "default"
  }

  spec = {
    devices = {
      requests = [{
        name = "gpu"
        exactly = {
          device_class_name = "gpu.example.com"
          selectors = [{
            cel = {
              expression = "device.attributes[\"gpu.example.com\"].model == \"a100\""
            }
          }]
        }
      }]

      config = [{
        requests = ["gpu"]
        opaque = {
          driver = "gpu.example.com"
          parameters = jsonencode({
            apiVersion = "gpu.example.com/v1"
            kind       = "GpuConfig"
            sharing = {
              strategy = "TimeSlicing"
            }
          })
        }
      }]
    }
  }
}

resource "kubernetes_deployment_v1" "example" {
  metadata {
    name      = "notebooks"
    namespace = "default"
  }

  spec {
    replicas = 2

    selector {
      match_labels = {
        app = "notebooks"
      }
    }

    template {
      metadata {
        labels = {
          app = "notebooks"
        }
      }

      spec {
        resource_claims = [{
          name                = "gpu"
          resource_claim_name = kubernetes_resource_claim_v1.example.metadata[0].name
        }]

        container {
          name  = "notebook"
          image = "registry.example.com/notebook:1.0"

          resources = {
            claims = [{
              name = "gpu"
            }]
          }
        }
      }
    }
  }
}
