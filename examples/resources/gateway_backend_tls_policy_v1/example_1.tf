resource "kubernetes_config_map_v1" "ca" {
  metadata {
    name      = "backend-ca"
    namespace = "default"
  }

  data = {
    "ca.crt" = file("${path.module}/ca.crt")
  }
}

resource "kubernetes_gateway_backend_tls_policy_v1" "example" {
  metadata {
    name      = "example"
    namespace = "default"
  }

  spec = {
    target_refs = [{
      group        = ""
      kind         = "Service"
      name         = "backend"
      section_name = "https"
    }]

    validation = {
      ca_certificate_refs = [{
        group = ""
        kind  = "ConfigMap"
        name  = kubernetes_config_map_v1.ca.metadata[0].name
      }]
      hostname = "backend.example.com"
    }
  }
}
