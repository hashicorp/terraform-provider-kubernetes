resource "kubernetes_gateway_reference_grant_v1" "gateway_certificate" {
  metadata {
    name      = "gateway-certificate"
    namespace = "certificates"
  }

  spec = {
    from = [{
      group     = "gateway.networking.k8s.io"
      kind      = "Gateway"
      namespace = "frontend"
    }]

    to = [{
      group = ""
      kind  = "Secret"
      name  = "shared-tls"
    }]
  }
}
