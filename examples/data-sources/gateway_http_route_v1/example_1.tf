data "kubernetes_gateway_http_route_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }
}

output "http_route_accepted" {
  description = "Whether the example controller accepted the current generation of the HTTPRoute."
  value = anytrue(flatten([
    for parent in data.kubernetes_gateway_http_route_v1.example.status.parents : [
      for condition in parent.conditions : (
        parent.controller_name == "example.com/gateway-controller" &&
        condition.type == "Accepted" &&
        condition.status == "True" &&
        condition.observed_generation == data.kubernetes_gateway_http_route_v1.example.metadata[0].generation
      )
    ]
  ]))
}
