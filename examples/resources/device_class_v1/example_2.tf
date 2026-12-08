resource "kubernetes_device_class_v1" "shared" {
  metadata {
    name = "shared-gpu.example.com"
  }

  spec = {
    selectors = [
      {
        cel = {
          expression = "device.driver == \"gpu.example.com\""
        }
      },
      {
        cel = {
          expression = "device.capacity[\"gpu.example.com\"].memory.compareTo(quantity(\"16Gi\")) >= 0"
        }
      },
    ]

    config = [{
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
