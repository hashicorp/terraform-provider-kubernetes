resource "kubernetes_gateway_listener_set_v1" "https" {
  metadata {
    name      = "team-a-https"
    namespace = "default"
  }

  spec = {
    parent_ref = {
      name = "example"
    }

    listeners = [{
      name     = "team-a-https"
      hostname = "team-a.example.com"
      port     = 443
      protocol = "HTTPS"

      tls = {
        certificate_refs = [{
          name = "team-a-tls"
        }]
      }
    }]
  }
}
