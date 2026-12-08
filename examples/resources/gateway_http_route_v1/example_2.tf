resource "kubernetes_gateway_http_route_v1" "canary" {
  metadata {
    name      = "canary"
    namespace = "default"
  }

  spec = {
    parent_refs = [{
      name         = "example"
      section_name = "http"
    }]

    hostnames = ["app.example.com"]

    rules = [
      {
        name = "api"

        matches = [{
          path = {
            type  = "PathPrefix"
            value = "/api"
          }
          headers = [{
            name  = "x-canary"
            value = "true"
          }]
          method = "GET"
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
            name   = "api-v1"
            port   = 8080
            weight = 90
          },
          {
            name   = "api-v2"
            port   = 8080
            weight = 10
          },
        ]

        timeouts = {
          request         = "10s"
          backend_request = "5s"
        }
      },
      {
        name = "legacy"

        matches = [{
          path = {
            type  = "Exact"
            value = "/old"
          }
        }]

        filters = [{
          type = "RequestRedirect"
          request_redirect = {
            path = {
              type              = "ReplaceFullPath"
              replace_full_path = "/api"
            }
            status_code = 301
          }
        }]
      },
    ]
  }
}
