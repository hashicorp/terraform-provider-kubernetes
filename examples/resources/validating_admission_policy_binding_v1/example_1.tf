resource "kubernetes_validating_admission_policy_v1" "example" {
  metadata = {
    name = "replica-limit"
  }

  spec = {
    failure_policy = "Fail"

    match_constraints = {
      resource_rules = [{
        api_groups   = ["apps"]
        api_versions = ["v1"]
        operations   = ["CREATE", "UPDATE"]
        resources    = ["deployments"]
      }]
    }

    audit_annotations = [{
      key              = "replicas"
      value_expression = "string(object.spec.replicas)"
    }]

    validations = [{
      expression = "object.spec.replicas <= 5"
      message    = "Replica count must not exceed 5"
    }]
  }
}

resource "kubernetes_validating_admission_policy_binding_v1" "example" {
  metadata = {
    name = "replica-limit-test"
  }

  spec = {
    policy_name        = kubernetes_validating_admission_policy_v1.example.metadata.name
    validation_actions = ["Deny"]

    match_resources = {
      namespace_selector = {
        match_labels = {
          environment = "test"
        }
      }
    }
  }
}
