resource "kubernetes_gateway_class_v1" "udp_weighted" {
  metadata {
    name = "udp-weighted"
  }

  spec {
    controller_name = "example.com/gateway-controller"
  }
}

resource "kubernetes_gateway_v1" "udp_weighted" {
  metadata {
    name      = "udp-weighted"
    namespace = "default"
  }

  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.udp_weighted.metadata[0].name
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

resource "kubernetes_service_v1" "udp_syslog_v1" {
  metadata {
    name      = "syslog-v1"
    namespace = "default"
  }

  spec {
    selector = {
      app = "syslog-v1"
    }

    port {
      port        = 514
      target_port = 514
      protocol    = "UDP"
    }
  }
}

resource "kubernetes_service_v1" "udp_syslog_v2" {
  metadata {
    name      = "syslog-v2"
    namespace = "default"
  }

  spec {
    selector = {
      app = "syslog-v2"
    }

    port {
      port        = 514
      target_port = 514
      protocol    = "UDP"
    }
  }
}

resource "kubernetes_gateway_udp_route_v1" "weighted" {
  metadata {
    name      = "udp-weighted"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.udp_weighted.metadata[0].name
      section_name = "udp"
    }]

    rules = [{
      name = "split"

      backend_refs = [
        {
          name   = kubernetes_service_v1.udp_syslog_v1.metadata[0].name
          port   = 514
          weight = 90
        },
        {
          name   = kubernetes_service_v1.udp_syslog_v2.metadata[0].name
          port   = 514
          weight = 10
        },
      ]
    }]
  }
}
