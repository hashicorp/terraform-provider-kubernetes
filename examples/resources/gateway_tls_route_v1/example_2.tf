resource "kubernetes_gateway_tls_route_v1" "weighted" {
  metadata {
    name      = "weighted"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = "example"
      section_name = "tls"
    }]

    hostnames = ["*.example.com"]

    rules = [{
      name = "split"

      backend_refs = [
        {
          name   = "app-v1"
          port   = 8443
          weight = 90
        },
        {
          name   = "app-v2"
          port   = 8443
          weight = 10
        },
      ]
    }]
  }
}
