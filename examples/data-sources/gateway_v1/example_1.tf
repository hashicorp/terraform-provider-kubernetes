data "kubernetes_gateway_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }
}

output "gateway_programmed" {
  description = "Whether the controller programmed the current generation of the Gateway."
  value = anytrue([
    for condition in data.kubernetes_gateway_v1.example.status.conditions : (
      condition.type == "Programmed" &&
      condition.status == "True" &&
      condition.observed_generation == data.kubernetes_gateway_v1.example.metadata[0].generation
    )
  ])
}
