terraform {
  # 1.11: write-only arguments (sensitive_configuration_wo) and ephemeral
  # resources (the MongoDB password read from Key Vault).
  required_version = ">= 1.11"

  required_providers {
    popsink = {
      source  = "popsink/popsink"
      version = "~> 1.0"
    }

    # Reads the MongoDB password from Key Vault as an ephemeral value: it is
    # never written to the plan or the state.
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 5.0"
    }

    # Manages the ExternalSecret that copies the Key Vault secrets into the
    # data-plane namespace, labelled for the team Terraform creates.
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "~> 2.36"
    }
  }
}
