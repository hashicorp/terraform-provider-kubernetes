resource "kubernetes_gateway_class_v1" "tcp_weighted" {
  metadata {
    name = "tcp-weighted"
  }

  spec {
    controller_name = "example.com/gateway-controller"
  }
}

resource "kubernetes_gateway_v1" "tcp_weighted" {
  metadata {
    name      = "tcp-weighted"
    namespace = "default"
  }

  spec = {
    gateway_class_name = kubernetes_gateway_class_v1.tcp_weighted.metadata[0].name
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

resource "kubernetes_service_v1" "tcp_app_v1" {
  metadata {
    name      = "tcp-app-v1"
    namespace = "default"
  }

  spec {
    selector = {
      app = "tcp-app-v1"
    }

    port {
      port        = 3000
      target_port = 3000
      protocol    = "TCP"
    }
  }
}

resource "kubernetes_service_v1" "tcp_app_v2" {
  metadata {
    name      = "tcp-app-v2"
    namespace = "default"
  }

  spec {
    selector = {
      app = "tcp-app-v2"
    }

    port {
      port        = 3000
      target_port = 3000
      protocol    = "TCP"
    }
  }
}

resource "kubernetes_gateway_tcp_route_v1" "weighted" {
  metadata {
    name      = "tcp-weighted"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.tcp_weighted.metadata[0].name
      section_name = "tcp"
    }]

    rules = [{
      name = "split"

      backend_refs = [
        {
          name   = kubernetes_service_v1.tcp_app_v1.metadata[0].name
          port   = 3000
          weight = 90
        },
        {
          name   = kubernetes_service_v1.tcp_app_v2.metadata[0].name
          port   = 3000
          weight = 10
        },
      ]
    }]
  }
}
