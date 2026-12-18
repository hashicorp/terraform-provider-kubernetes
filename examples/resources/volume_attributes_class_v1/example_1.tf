resource "kubernetes_volume_attributes_class_v1" "example" {
  metadata {
    name = "gp3-fast"
  }
  driver_name = "ebs.csi.aws.com"
  parameters = {
    type       = "gp3"
    iops       = "6000"
    throughput = "250"
  }
}

resource "kubernetes_persistent_volume_claim_v1" "example" {
  metadata {
    name = "example"
  }
  spec {
    access_modes                 = ["ReadWriteOnce"]
    storage_class_name           = "gp3"
    volume_attributes_class_name = kubernetes_volume_attributes_class_v1.example.metadata[0].name
    resources {
      requests = {
        storage = "20Gi"
      }
    }
  }
  wait_until_bound = false
}
