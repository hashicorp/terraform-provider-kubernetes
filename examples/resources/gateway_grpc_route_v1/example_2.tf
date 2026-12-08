resource "kubernetes_gateway_grpc_route_v1" "canary" {
  metadata {
    name      = "canary"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = "example"
      section_name = "http"
    }]

    hostnames = ["grpc.example.com"]

    rules = [
      {
        name = "greeter"

        matches = [{
          method = {
            service = "helloworld.Greeter"
          }
          headers = [{
            name  = "x-canary"
            value = "true"
          }]
        }]

        filters = [{
          type = "RequestHeaderModifier"
          request_header_modifier = {
            set = [{
              name  = "x-route"
              value = "canary"
            }]
            remove = ["x-debug"]
          }
        }]

        backend_refs = [
          {
            name   = "greeter-v1"
            port   = 50051
            weight = 90
          },
          {
            name   = "greeter-v2"
            port   = 50051
            weight = 10
          },
        ]
      },
      {
        name = "reflection"

        matches = [{
          method = {
            type    = "RegularExpression"
            service = "grpc\\.reflection\\..*"
          }
        }]

        backend_refs = [{
          name = "greeter-v1"
          port = 50051
        }]
      },
    ]
  }
}
