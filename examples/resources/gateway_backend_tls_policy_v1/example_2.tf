resource "kubernetes_gateway_backend_tls_policy_v1" "system_trust" {
  metadata {
    name      = "system-trust"
    namespace = "default"
  }

  spec = {
    target_refs = [{
      group = ""
      kind  = "Service"
      name  = "backend"
    }]

    validation = {
      well_known_ca_certificates = "System"
      hostname                   = "backend.example.com"
      subject_alt_names = [
        {
          type     = "Hostname"
          hostname = "backend.example.com"
        },
        {
          type = "URI"
          uri  = "spiffe://cluster.local/ns/default/sa/backend"
        },
      ]
    }
  }
}
