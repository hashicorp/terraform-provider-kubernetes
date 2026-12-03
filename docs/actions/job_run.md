---
subcategory: "batch/v1"
page_title: "Kubernetes: kubernetes_job_run"
description: |-
  Runs a Job once, from the job template of a CronJob or from a manifest, and waits for it to complete.
---

# Action: kubernetes_job_run

Runs a Job once and, by default, waits for it to complete. The Job comes from one of two sources:

- **The job template of an existing CronJob,** as `kubectl create job --from=cronjob/<name>` makes it. The template stays in one place, and a suspended CronJob serves as a template that only this action starts.
- **A manifest** of a `batch/v1` Job.

Use it for work that runs at a point of an apply or on demand, such as a schema migration or a backup. To manage a Job as part of the configuration, use the [`kubernetes_job_v1`](../resources/job_v1.md) resource.

~> **Note:** Actions need Terraform 1.14 or later.

- **Every invocation creates a new Job.** Invoking the action twice runs the work twice, also when the first invocation failed or timed out and its Job is still running.
- **The action does not delete the Job** and Terraform does not track it. Set `ttlSecondsAfterFinished` in the job template to have the cluster remove finished Jobs. A Job made from a CronJob is owned by that CronJob and is deleted with it.

## Example Usage

### Run a migration from a CronJob template on each release

```terraform
variable "release" {
  type = string
}

resource "kubernetes_cron_job_v1" "migrate" {
  metadata {
    name      = "db-migrate"
    namespace = "prod"
  }
  spec {
    schedule = "0 0 1 1 *"
    suspend  = true
    job_template {
      metadata {}
      spec {
        backoff_limit              = 0
        ttl_seconds_after_finished = 3600
        template {
          metadata {}
          spec {
            restart_policy = "Never"
            container {
              name    = "migrate"
              image   = "registry.example.com/app:${var.release}"
              command = ["/app/migrate"]
            }
          }
        }
      }
    }
  }
}

resource "terraform_data" "release" {
  input = var.release
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.kubernetes_job_run.migrate]
    }
  }
}

action "kubernetes_job_run" "migrate" {
  config {
    namespace = "prod"
    cron_job  = kubernetes_cron_job_v1.migrate.metadata[0].name
    timeout   = "15m"
  }
}
```

### Run a Job from a manifest

```terraform
action "kubernetes_job_run" "backup" {
  config {
    manifest = {
      apiVersion = "batch/v1"
      kind       = "Job"
      metadata = {
        generateName = "backup-"
        namespace    = "prod"
      }
      spec = {
        ttlSecondsAfterFinished = 3600
        template = {
          spec = {
            restartPolicy = "Never"
            containers = [{
              name  = "backup"
              image = "registry.example.com/backup:1.4"
            }]
          }
        }
      }
    }
  }
}
```

```shell
terraform apply -invoke=action.kubernetes_job_run.backup
```

A YAML file works as well: `manifest = yamldecode(file("${path.module}/job.yaml"))`.

## Argument Reference

The following arguments are supported in the `config` block. Set exactly one of `cron_job` and `manifest`.

* `cron_job` - (Optional) Name of an existing CronJob. The Job is made from its job template and named after it, with a generated suffix.
* `manifest` - (Optional) The Job to create, as an object with `apiVersion = "batch/v1"` and `kind = "Job"`. Give it `metadata.generateName` rather than `metadata.name` when the action runs more than once, because a Job name cannot be used again while that Job exists.
* `namespace` - (Optional) Namespace of the CronJob and of the Job. Defaults to the namespace in `manifest`, or to `default`, when it is not set; an empty value is an error.
* `wait` - (Optional) Wait for the Job to complete, and fail when it fails. Defaults to `true`.
* `timeout` - (Optional) How long to wait for the Job, as a duration such as `90s` or `10m`. Defaults to `10m`.

## Behavior

- **A Job that fails or runs past the timeout fails the action, and stays in the cluster.** A Job that is still running keeps running. The error names the reason the Job gives and, where the pods give one, why they did not succeed, such as the exit code of a container.
- **A Job counts as failed when Kubernetes gives up on it.** With the default `backoffLimit` of 6 that takes several retries; set it lower to fail sooner.
- **The cluster validates the manifest.** A field the Job API does not know is an error.
- **A fixed `metadata.name` keeps the work from running again while that Job exists.** A second invocation fails because the name is taken, where `metadata.generateName` starts the work again. Once the Job is deleted, for example by `ttlSecondsAfterFinished`, the name is free and the next invocation runs the work again.
- **The wait follows the Job the action created.** If that Job is deleted and another one is created under its name, the action fails.
- **The request to create the Job is sent once.** When its outcome is not known, for example because the connection broke or the server failed while handling it, the action fails with `Creation outcome unknown` and does not send it again. Check whether the Job exists before invoking the action again.

The credentials of the provider need `create` and `get` on Jobs, and `get` on the CronJob when `cron_job` is set. `watch` on Jobs and `list` on pods are optional: without them the action polls the Job, and reports a Job that did not complete without the reason its pods give. A Job that is deleted within a few seconds of finishing, such as one with `ttlSecondsAfterFinished = 0`, needs `watch`: polling may not see how it ended, and the action then fails.
