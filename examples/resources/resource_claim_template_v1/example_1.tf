resource "kubernetes_device_class_v1" "gpu" {
  metadata {
    name = "gpu.example.com"
  }

  spec = {
    selectors = [{
      cel = {
        expression = "device.driver == \"gpu.example.com\""
      }
    }]
  }
}

resource "kubernetes_resource_claim_template_v1" "example" {
  metadata {
    name      = "single-gpu"
    namespace = "default"
  }

  spec = {
    spec = {
      devices = {
        requests = [{
          name = "gpu"
          exactly = {
            device_class_name = kubernetes_device_class_v1.gpu.metadata[0].name
          }
        }]
      }
    }
  }
}

resource "kubernetes_deployment_v1" "example" {
  metadata {
    name      = "inference"
    namespace = "default"
  }

  spec {
    replicas = 2

    selector {
      match_labels = {
        app = "inference"
      }
    }

    template {
      metadata {
        labels = {
          app = "inference"
        }
      }

      spec {
        resource_claims = [{
          name                         = "gpu"
          resource_claim_template_name = kubernetes_resource_claim_template_v1.example.metadata[0].name
        }]

        container {
          name  = "inference"
          image = "registry.example.com/inference:1.0"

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
