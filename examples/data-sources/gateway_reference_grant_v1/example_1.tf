data "kubernetes_gateway_reference_grant_v1" "gateway_certificate" {
  metadata {
    name      = "gateway-certificate"
    namespace = "certificates"
  }
}

output "trusted_namespaces" {
  description = "Source namespaces named in the grant's from entries."
  value = distinct([
    for source in data.kubernetes_gateway_reference_grant_v1.gateway_certificate.spec.from : source.namespace
  ])
}
