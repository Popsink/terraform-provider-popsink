# Register a self-hosted deployment on the control plane. Needs an API key
# created with the organization role "admin"; no base_url.
resource "popsink_deployment" "example" {
  organization_id = var.popsink_organization_id
  name            = "production"
  type            = "self_hosted"
  url             = "https://popsink.example.com"
}

# What the data-plane's Helm chart needs: deploymentId, ingressUrl and
# deploymentJwtToken.
output "data_plane_chart_values" {
  sensitive = true
  value = yamlencode({
    deploymentMode     = "SELF_HOSTED"
    deploymentId       = popsink_deployment.example.id
    ingressUrl         = popsink_deployment.example.url
    deploymentJwtToken = { token = popsink_deployment.example.deployment_token }
  })
}
