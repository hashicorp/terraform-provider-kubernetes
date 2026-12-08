data "kubernetes_gateway_udp_route_v1" "example" {
  metadata {
    name      = "udp-example"
    namespace = "default"
  }
}

output "udp_route_accepted" {
  description = "Whether the example controller accepted the current generation of the UDPRoute."
  value = anytrue(flatten([
    for parent in data.kubernetes_gateway_udp_route_v1.example.status.parents : [
      for condition in parent.conditions : (
        parent.controller_name == "example.com/gateway-controller" &&
        condition.type == "Accepted" &&
        condition.status == "True" &&
        condition.observed_generation == data.kubernetes_gateway_udp_route_v1.example.metadata[0].generation
      )
    ]
  ]))
}
