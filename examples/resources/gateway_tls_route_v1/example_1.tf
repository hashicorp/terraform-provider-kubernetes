resource "kubernetes_gateway_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    gateway_class_name = "example"

    listeners = [{
      name     = "tls"
      port     = 443
      protocol = "TLS"

      tls = {
        mode = "Passthrough"
      }

      allowed_routes = {
        kinds = [{
          kind = "TLSRoute"
        }]
      }
    }]
  }
}

resource "kubernetes_gateway_tls_route_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = kubernetes_gateway_v1.example.metadata[0].name
      section_name = "tls"
    }]

    hostnames = ["app.example.com"]

    rules = [{
      backend_refs = [{
        name = "example"
        port = 8443
      }]
    }]
  }
}
