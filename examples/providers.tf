# Terraform configuration for Popsink provider
terraform {
  required_providers {
    popsink = {
      source  = "popsink/popsink"
      version = "~> 0.2"
    }
  }
}

provider "popsink" {
  # Configuration will be read from environment variables:
  # POPSINK_BASE_URL (required, except to manage control-plane objects only)
  # POPSINK_API_KEY (an organization API key), or POPSINK_TOKEN for a
  # standalone data-plane: set exactly one of the two
}
