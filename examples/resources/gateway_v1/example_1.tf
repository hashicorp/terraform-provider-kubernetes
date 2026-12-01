resource "kubernetes_gateway_class_v1" "example" {
  metadata {
    name = "example"
  }

  spec {
    controller_name = "example.com/gateway-controller"
  }
}

resource "kubernetes_gateway_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.example.metadata[0].name

    listeners = [{
      name     = "http"
      port     = 80
      protocol = "HTTP"
    }]
  }
}
