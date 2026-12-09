resource "kubernetes_gateway_reference_grant_v1" "route_backends" {
  metadata {
    name      = "route-backends"
    namespace = "backends"
  }

  spec = {
    from = [{
      group     = "gateway.networking.k8s.io"
      kind      = "HTTPRoute"
      namespace = "frontend"
    }]

    to = [{
      group = ""
      kind  = "Service"
    }]
  }
}
