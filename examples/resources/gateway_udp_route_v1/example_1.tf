resource "kubernetes_gateway_class_v1" "udp_example" {
  metadata {
    name = "udp-example"
  }

  spec {
    controller_name = "example.com/gateway-controller"
  }
}

resource "kubernetes_gateway_v1" "udp_example" {
  metadata {
    name      = "udp-example"
    namespace = "default"
  }

  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.udp_example.metadata[0].name
    listeners = [{
      name     = "udp"
      port     = 5300
      protocol = "UDP"
      allowed_routes = {
        kinds = [{
          kind = "UDPRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_service_v1" "udp_dns" {
  metadata {
    name      = "dns"
    namespace = "default"
  }

  spec {
    selector = {
      app = "dns"
    }

    port {
      port        = 53
      target_port = 53
      protocol    = "UDP"
    }
  }
}

resource "kubernetes_gateway_udp_route_v1" "example" {
  metadata {
    name      = "udp-example"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.udp_example.metadata[0].name
      section_name = "udp"
    }]

    rules = [{
      backend_refs = [{
        name = kubernetes_service_v1.udp_dns.metadata[0].name
        port = 53
      }]
    }]
  }
}
