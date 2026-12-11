resource "kubernetes_resource_claim_template_v1" "preferred" {
  metadata {
    name      = "preferred-gpu"
    namespace = "default"
  }

  spec = {
    metadata = {
      labels = {
        team = "ml"
      }
    }

    spec = {
      devices = {
        requests = [{
          name = "gpu"
          first_available = [
            {
              name              = "large"
              device_class_name = "gpu.example.com"
              selectors = [{
                cel = {
                  expression = "device.capacity[\"gpu.example.com\"].memory.compareTo(quantity(\"40Gi\")) >= 0"
                }
              }]
            },
            {
              name              = "pair"
              device_class_name = "gpu.example.com"
              count             = 2
            },
          ]
        }]

        constraints = [{
          requests        = ["gpu"]
          match_attribute = "gpu.example.com/numaNode"
        }]

        config = [{
          requests = ["gpu/pair"]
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
}
