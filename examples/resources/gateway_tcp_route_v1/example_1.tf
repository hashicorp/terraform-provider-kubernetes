resource "kubernetes_gateway_class_v1" "tcp_example" {
  metadata {
    name = "tcp-example"
  }

  spec {
    controller_name = "example.com/gateway-controller"
  }
}

resource "kubernetes_gateway_v1" "tcp_example" {
  metadata {
    name      = "tcp-example"
    namespace = "default"
  }

  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.tcp_example.metadata[0].name
    listeners = [{
      name     = "tcp"
      port     = 9300
      protocol = "TCP"
      allowed_routes = {
        kinds = [{
          kind = "TCPRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_service_v1" "tcp_example" {
  metadata {
    name      = "tcp-example"
    namespace = "default"
  }

  spec {
    selector = {
      app = "tcp-example"
    }

    port {
      port        = 3000
      target_port = 3000
      protocol    = "TCP"
    }
  }
}

resource "kubernetes_gateway_tcp_route_v1" "example" {
  metadata {
    name      = "tcp-example"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.tcp_example.metadata[0].name
      section_name = "tcp"
    }]

    rules = [{
      backend_refs = [{
        name = kubernetes_service_v1.tcp_example.metadata[0].name
        port = 3000
      }]
    }]
  }
}
