# Self-hosted data-plane on AKS

A complete pipeline on a self-hosted Popsink data-plane running on AKS: an IBM i
source and a MongoDB source replicated into Iceberg tables registered in
Snowflake Open Catalog, with data files on ADLS Gen2. Every credential stays in
Azure Key Vault.

Follow the guide, which explains each step and what to check:
[Getting started: a self-hosted data-plane on AKS](../../docs/guides/self-hosted-aks.md).

| File | What it holds |
|------|---------------|
| `versions.tf`, `providers.tf` | Terraform 1.11+, the popsink, azurerm and kubernetes providers |
| `main.tf` | the environment lookup and the team |
| `secrets.tf` | the ExternalSecret that copies Key Vault secrets into a labelled Kubernetes Secret, and the ephemeral read of the MongoDB password |
| `connectors.tf` | the IBM i and MongoDB sources, the Iceberg target |
| `subscriptions.tf` | one subscription per table or collection |
| `outputs.tf` | the team id, each worker's status, the Iceberg tables |
| `k8s/cluster-secret-store.yaml` | one-time External Secrets setup, with workload identity |
| `k8s/secret-provider-class.yaml` | the Secrets Store CSI driver alternative |

```bash
export POPSINK_API_KEY="psk_..."
cp terraform.tfvars.example terraform.tfvars   # then fill it in
terraform init
terraform apply                 # creates everything, workers stopped
terraform apply -var run=true   # starts the workers
```
