# Two ways to get a Key Vault secret to a connector, both of which keep the
# value out of the Terraform state.

# --- 1. Kubernetes Secret reference (IBM i and Iceberg) ---
#
# External Secrets copies the Key Vault secrets into a Kubernetes Secret in the
# data-plane namespace; the connectors name it in secret_refs, and the kubelet
# hands the values to the worker pod. Neither Terraform nor the Popsink API
# ever sees them.
#
# The data-plane only accepts a Secret labelled popsink.io/connector-secret
# and popsink.io/team.<team-id>, and the team id only exists once Terraform
# has created the team: that is why Terraform manages this ExternalSecret.
resource "kubernetes_manifest" "credentials" {
  manifest = {
    apiVersion = "external-secrets.io/v1"
    kind       = "ExternalSecret"
    metadata = {
      name      = local.credentials_secret
      namespace = var.popsink_namespace
    }
    spec = {
      refreshInterval = "1h"
      secretStoreRef = {
        kind = "ClusterSecretStore"
        name = var.cluster_secret_store
      }
      target = {
        name           = local.credentials_secret
        creationPolicy = "Owner"
        template = {
          metadata = {
            labels = {
              "popsink.io/connector-secret"               = "true"
              ("popsink.io/team.${popsink_team.this.id}") = "true"
            }
          }
        }
      }
      data = [
        {
          secretKey = "ibmi-password"
          remoteRef = { key = var.key_vault_secrets.ibmi_password }
        },
        {
          secretKey = "iceberg-oauth2-client-secret"
          remoteRef = { key = var.key_vault_secrets.iceberg_oauth2_client_secret }
        },
        {
          secretKey = "adls-client-secret"
          remoteRef = { key = var.key_vault_secrets.adls_client_secret }
        },
      ]
    }
  }

  # The data-plane checks that the Secret and its keys exist when a connector
  # is saved: wait until External Secrets has written it.
  wait {
    condition {
      type   = "Ready"
      status = "True"
    }
  }
}

# --- 2. Write-only (MongoDB) ---
#
# Terraform reads the secret from Key Vault as an ephemeral value and sends it
# to the data-plane through sensitive_configuration_wo: it is in neither the
# plan nor the state. Needs no access to the cluster, but rotating it takes a
# Terraform apply (bump var.mongo_password_version).
data "azurerm_key_vault" "this" {
  name                = var.key_vault_name
  resource_group_name = var.key_vault_resource_group
}

ephemeral "azurerm_key_vault_secret" "mongo_password" {
  name         = var.key_vault_secrets.mongo_password
  key_vault_id = data.azurerm_key_vault.this.id
}
