resource "kubernetes_gateway_v1" "https" {
  metadata {
    name      = "example-https"
    namespace = "default"
  }

  spec = {
    gateway_class_name = "example"

    listeners = [{
      name     = "https"
      hostname = "*.example.com"
      port     = 443
      protocol = "HTTPS"

      tls = {
        certificate_refs = [{
          name = "example-tls"
        }]
      }

      allowed_routes = {
        namespaces = {
          from = "Selector"
          selector = {
            match_labels = {
              "gateway-access" = "example"
            }
          }
        }
        kinds = [{
          kind = "HTTPRoute"
        }]
      }
    }]
  }
}
