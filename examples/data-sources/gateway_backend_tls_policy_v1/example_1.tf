data "kubernetes_gateway_backend_tls_policy_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }
}

output "backend_tls_policy_accepted" {
  description = "Whether some ancestor accepted the current BackendTLSPolicy generation."
  value = anytrue(flatten([
    for ancestor in data.kubernetes_gateway_backend_tls_policy_v1.example.status.ancestors : [
      for condition in ancestor.conditions : (
        condition.type == "Accepted" &&
        condition.status == "True" &&
        condition.observed_generation == data.kubernetes_gateway_backend_tls_policy_v1.example.metadata[0].generation
      )
    ]
  ]))
}
