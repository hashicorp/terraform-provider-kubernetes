resource "kubernetes_gateway_http_route_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name = "example"
    }]

    hostnames = ["app.example.com"]

    rules = [{
      backend_refs = [{
        name = "example"
        port = 8080
      }]
    }]
  }
}
