resource "kubernetes_device_class_v1" "example" {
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
