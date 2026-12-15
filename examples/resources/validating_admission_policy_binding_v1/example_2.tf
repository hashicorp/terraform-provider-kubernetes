resource "kubernetes_validating_admission_policy_v1" "example" {
  metadata = {
    name = "replica-limit"
  }

  spec = {
    failure_policy = "Fail"

    param_kind = {
      api_version = "v1"
      kind        = "ConfigMap"
    }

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
      expression = "object.spec.replicas <= int(params.data.maxReplicas)"
      message    = "Replica count exceeds the limit for this namespace"
    }]
  }
}

resource "kubernetes_validating_admission_policy_binding_v1" "example" {
  metadata = {
    name = "replica-limit"
  }

  spec = {
    policy_name        = kubernetes_validating_admission_policy_v1.example.metadata.name
    validation_actions = ["Warn", "Audit"]

    param_ref = {
      name                       = "replica-limit"
      parameter_not_found_action = "Deny"
    }

    match_resources = {
      namespace_selector = {
        match_expressions = [{
          key      = "kubernetes.io/metadata.name"
          operator = "NotIn"
          values   = ["kube-system"]
        }]
      }
    }
  }
}
