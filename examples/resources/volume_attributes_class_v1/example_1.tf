resource "kubernetes_volume_attributes_class_v1" "example" {
  metadata {
    name = "terraform-example"
  }
  driver_name = "pd.csi.storage.gke.io"
  parameters = {
    iops = "5000"
  }
}
