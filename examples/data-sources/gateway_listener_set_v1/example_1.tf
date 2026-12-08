data "kubernetes_gateway_listener_set_v1" "example" {
  metadata {
    name      = "team-a"
    namespace = "default"
  }
}

output "listener_set_accepted" {
  description = "Whether the controller accepted the current generation of the ListenerSet."
  value = anytrue([
    for condition in data.kubernetes_gateway_listener_set_v1.example.status.conditions : (
      condition.type == "Accepted" &&
      condition.status == "True" &&
      condition.observed_generation == data.kubernetes_gateway_listener_set_v1.example.metadata[0].generation
    )
  ])
}
