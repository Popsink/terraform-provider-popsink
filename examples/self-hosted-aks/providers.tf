# The data-plane API: the Helm value ingressUrl followed by /api. The
# organization API key comes from the POPSINK_API_KEY environment variable,
# so it never sits in a .tf or .tfvars file.
provider "popsink" {
  base_url = var.popsink_base_url
}

provider "azurerm" {
  subscription_id = var.azure_subscription_id
  features {}
}

# The AKS cluster that runs the data-plane. With Entra ID authentication, run
# `az aks get-credentials` then `kubelogin convert-kubeconfig -l azurecli`
# first. kubernetes_manifest reads the cluster at plan time, so the
# credentials must be valid for `terraform plan` too.
provider "kubernetes" {
  config_path    = var.kubeconfig_path
  config_context = var.kubeconfig_context
}
