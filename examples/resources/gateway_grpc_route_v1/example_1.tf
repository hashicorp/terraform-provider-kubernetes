resource "kubernetes_gateway_grpc_route_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name = "example"
    }]

    hostnames = ["grpc.example.com"]

    rules = [{
      matches = [{
        method = {
          service = "helloworld.Greeter"
          method  = "SayHello"
        }
      }]

      backend_refs = [{
        name = "greeter"
        port = 50051
      }]
    }]
  }
}
