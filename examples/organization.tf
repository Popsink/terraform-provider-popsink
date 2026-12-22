# Environments, users and API keys on the control plane. Same API key as
# deployments.tf.
resource "popsink_environment" "staging" {
  deployment_id = popsink_deployment.example.id
  name          = "staging"
}

resource "popsink_user" "alice" {
  organization_id = var.popsink_organization_id
  email           = "alice@example.com"
}

# Waits for Alice to join: the first apply after that gives them the role.
resource "popsink_user_access" "alice" {
  environment_id = popsink_environment.staging.id
  email          = popsink_user.alice.email
  role           = "user"
}

resource "popsink_api_key" "data_team" {
  organization_id   = var.popsink_organization_id
  name              = "data-team"
  environment_roles = { (popsink_environment.staging.id) = "admin" }
}
