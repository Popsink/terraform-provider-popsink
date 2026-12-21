# The environment is created in the control-plane and synced to the
# data-plane: Terraform looks it up, it does not create it.
data "popsink_env" "this" {
  name = var.environment_name
}

resource "popsink_team" "this" {
  name        = var.team_name
  description = "IBM i and MongoDB replication into Iceberg, managed by Terraform"
  env_id      = data.popsink_env.this.id
}

locals {
  worker_state = var.run ? "running" : "stopped"

  # The Kubernetes Secret the connectors read their credentials from, and its
  # keys. Created by the ExternalSecret in secrets.tf.
  credentials_secret = "popsink-${var.team_name}-credentials"
}
