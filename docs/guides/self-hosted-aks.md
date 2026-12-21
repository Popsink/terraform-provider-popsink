---
page_title: "Getting started: a self-hosted data-plane on AKS"
subcategory: "Guides"
description: |-
  From an empty environment to an IBM i and MongoDB replication into Iceberg (Snowflake Open Catalog on ADLS), with credentials kept in Azure Key Vault.
---

# Getting started: a self-hosted data-plane on AKS

This guide takes you from a self-hosted Popsink data-plane running on Azure
Kubernetes Service (AKS) and attached to the Popsink control-plane to a running
pipeline managed by Terraform:

- an **IBM i** source and a **MongoDB** source,
- an **Iceberg** target whose tables are registered in **Snowflake Open
  Catalog** and whose data files are written to **ADLS Gen2**,
- one **subscription** per source table,
- every credential kept in **Azure Key Vault**: none is written to a `.tf`
  file, the plan or the state.

The complete configuration is in
[`examples/self-hosted-aks`](https://github.com/Popsink/terraform-provider-popsink/tree/main/examples/self-hosted-aks).
The steps below explain it and what to check at each stage.

## What you need

- The data-plane installed with the Popsink Helm chart in `SELF_HOSTED` mode,
  reporting to the control-plane (see
  [Install on Kubernetes](https://docs.popsink.com/deployment/install/kubernetes)).
  This guide assumes it runs in the namespace `popsink`.
- An **environment** created for it in the control-plane. Terraform looks it
  up by name; it does not create it.
- **Organization admin** rights in the control-plane, to create the API key.
- Terraform **1.11** or later (write-only arguments).
- `az` and `kubectl` access to the AKS cluster (with Entra ID authentication,
  also `kubelogin`).
- An Azure Key Vault, and the [External Secrets
  Operator](https://external-secrets.io) installed in the cluster. Step 3 shows
  the alternatives.
- The source and target prepared on their side:
  - IBM i: journaling and a user profile, see
    [IBM i source](https://docs.popsink.com/connectors/source/ibmi).
  - MongoDB: a replica set and a user with read access to the oplog, see
    [MongoDB source](https://docs.popsink.com/connectors/source/mongodb).
  - Snowflake Open Catalog: a catalog, a service connection and its principal
    role, and an ADLS Gen2 account with a service principal that can write to
    it, see [Iceberg target](https://docs.popsink.com/connectors/target/iceberg).
- Network: the AKS cluster reaches the IBM i (port 446 and the host servers),
  MongoDB, Snowflake and ADLS; the machine that runs Terraform reaches the
  data-plane ingress, directly or through `HTTPS_PROXY`. If a private CA
  issued the ingress's certificate, see [TLS and private
  ingresses](#tls-and-private-ingresses).

## Step 1: create an organization API key

Terraform authenticates with an organization API key. The data-plane checks it
with the control-plane, then hands the provider a token that lasts 10 minutes.
The provider renews that token on its own.

1. In the control-plane, open **API** in the sidebar and click **Generate API
   key**.
2. Name the key after what uses it, for example `terraform-production`.
3. Give it the **admin** role on the environment of your data-plane. The role
   applies to every team of that environment. A key with the `user` role can
   read, but it cannot create or change connectors (the API answers 403).
4. Copy the key (`psk_…`). It is shown **once**: put it in your secret store
   (Key Vault or your CI's secret variables) right away.

The provider reads the key from `POPSINK_API_KEY`. Keep it out of `.tf` and
`.tfvars` files:

```bash
export POPSINK_API_KEY="$(az keyvault secret show --vault-name kv-popsink-prod --name terraform-api-key --query value -o tsv)"
```

A revoked key stops working within 10 minutes, when the current token expires.

## Step 2: find `base_url`

`base_url` is the URL of the data-plane's ingress, the Helm value
`ingressUrl`, followed by `/api`. The UI and the API share the same host.

```bash
helm get values <release> -n popsink | grep ingressUrl
# ingressUrl: https://popsink.example.com
```

Here `base_url` is `https://popsink.example.com/api`. Check it and the key
together before running Terraform:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' \
  -X POST https://popsink.example.com/api/auth/jwt/login-from-api-key \
  -H 'Content-Type: application/json' \
  -d "{\"api_key\": \"$POPSINK_API_KEY\"}"
```

`200` means you are ready. For any other answer, see
[Troubleshooting](#troubleshooting).

## Step 3: get the credentials from Key Vault to the connectors

A connector can receive a credential in three ways. Each one keeps the value
out of the state, except the first:

| Way | Attribute | Value in state | Rotation |
|-----|-----------|----------------|----------|
| Sensitive | `sensitive_configuration` | yes | `terraform apply` |
| Write-only | `sensitive_configuration_wo` | no | bump `sensitive_configuration_wo_version`, apply |
| Kubernetes Secret reference | `secret_refs` | no (only the reference) | update Key Vault, restart the worker |

The example uses the last two:

- the IBM i and Iceberg credentials come from a **Kubernetes Secret** that
  External Secrets keeps in sync with Key Vault. The value never goes through
  Terraform or the Popsink API: the kubelet hands it to the worker pod.
- the MongoDB password is read from Key Vault by Terraform as an **ephemeral**
  value and sent **write-only**. This needs no access to the cluster.

### Secret references: what the data-plane checks

When a connector that references a Secret is saved, the data-plane refuses the
reference unless:

- the Secret is in the data-plane's namespace (`popsink`), which is where the
  connector workers run;
- the Secret has both labels `popsink.io/connector-secret=true` and
  `popsink.io/team.<team-id>=true`, with the id of the team that owns the
  connector (one such label per team allowed to use it);
- the key exists in the Secret;
- the Secret is not one of the data-plane's own (its database, Kafka, JWT or
  ingress TLS secrets, for example).

The team id only exists once Terraform has created the team, so the example
has Terraform manage the `ExternalSecret` too, with the team label in its
template.

### Set up External Secrets (once)

The cluster administrator gives External Secrets read access to the vault with
AKS workload identity:

1. Enable the OIDC issuer and workload identity on the cluster.
2. Create a user-assigned managed identity. Give it the **Key Vault Secrets
   User** role on the vault. Federate it with the service account
   `system:serviceaccount:external-secrets:popsink-key-vault-reader`.
3. Fill in and apply
   [`k8s/cluster-secret-store.yaml`](https://github.com/Popsink/terraform-provider-popsink/tree/main/examples/self-hosted-aks/k8s/cluster-secret-store.yaml):

```bash
kubectl apply -f k8s/cluster-secret-store.yaml
kubectl get clustersecretstore azure-key-vault   # STATUS Valid, READY True
```

Then create the secrets in the vault under the names the example expects (see
`key_vault_secrets` in `variables.tf`):

```bash
az keyvault secret set --vault-name kv-popsink-prod --name popsink-ibmi-password --value '...'
az keyvault secret set --vault-name kv-popsink-prod --name popsink-mongo-password --value '...'
az keyvault secret set --vault-name kv-popsink-prod --name popsink-open-catalog-client-secret --value '...'
az keyvault secret set --vault-name kv-popsink-prod --name popsink-adls-client-secret --value '...'
```

The identity that runs Terraform also needs to read `popsink-mongo-password`
(the ephemeral read), and to create `ExternalSecret` objects in the `popsink`
namespace.

### Alternatives

- **Secrets Store CSI driver** (the AKS add-on
  `azure-keyvault-secrets-provider`): it writes a Kubernetes Secret only while
  a pod mounts the volume, and the connector workers do not mount it.
  [`k8s/secret-provider-class.yaml`](https://github.com/Popsink/terraform-provider-popsink/tree/main/examples/self-hosted-aks/k8s/secret-provider-class.yaml)
  pairs the `SecretProviderClass` with a small Deployment that keeps it
  mounted. Create the team first (`terraform apply -target=popsink_team.this`),
  then label the Secret with its id.
- **No cluster access from Terraform**: send every credential write-only, as
  the example does for MongoDB, and drop the `kubernetes` provider.
- **A Secret you manage yourself**: any Secret in the namespace with the two
  labels works.

```bash
kubectl label secret my-credentials -n popsink \
  popsink.io/connector-secret=true "popsink.io/team.$(terraform output -raw team_id)=true"
```

## Step 4: configure the example

```bash
git clone https://github.com/Popsink/terraform-provider-popsink.git
cd terraform-provider-popsink/examples/self-hosted-aks
cp terraform.tfvars.example terraform.tfvars
```

Fill in `terraform.tfvars`: `base_url`, the environment name, the Azure
subscription and vault, the kubeconfig context, and the sources and target.
Two things to get right:

- `ibmi_tables` lists the tables of `ibmi_library` to replicate, in upper case
  as on the IBM i. The IBM i connector captures exactly these tables.
- `mongo_collections` declares the columns of every collection, `_id`
  included. A document store has no catalog to read them from.

Store the state in a backend that is encrypted and access-controlled, such as an
`azurerm` backend on a private storage account. The state holds no
credentials, but it holds your connectors' configuration.

## Step 5: create the pipeline

The first apply creates everything with the workers **stopped**
(`run = false`):

```bash
terraform init
terraform apply
```

In order, Terraform:

1. looks up the environment and creates the team;
2. creates the `ExternalSecret` and waits until the Secret is written;
3. creates the IBM i and MongoDB sources and the Iceberg target. The
   data-plane derives a **datamodel** for each captured table or collection;
4. looks up each datamodel (`data.popsink_datamodel`) and creates one
   subscription per table into the Iceberg target.

Each subscription change restarts its target's worker if it runs. Keeping the
workers stopped during this first apply avoids a restart per table.

Then start the workers:

```bash
terraform apply -var run=true
```

Set `run = true` in `terraform.tfvars` to keep it. The provider starts each
worker and waits up to `state_timeout` (10 minutes) until it reads `live`.
`terraform output connector_status` shows the state of each, and the
`iceberg_tables` output lists the table each source table lands in, for
example `bronze.orders`.

The IBM i and MongoDB sources take an initial snapshot first, then stream
changes. Follow the progress in the Popsink UI.

## Start, stop, pause

| To | Change | Effect |
|----|--------|--------|
| stop the whole pipeline | `run = false` | every worker stopped; nothing deleted, capture resumes from where it stopped |
| stop one connector | its `desired_state = "stopped"` | that worker only |
| stop delivering one table | its subscription's `desired_state = "paused"` | the target worker restarts without that table |
| add a table | add it to `ibmi_tables` | the source is updated to capture it, a datamodel and a subscription are created |

A worker stopped outside Terraform (in the UI) shows as a change at the next
plan, and the apply restarts it.

## What `terraform destroy` removes, and what it keeps

`terraform destroy` deletes, in this order:

- the **subscriptions**: Popsink stops delivering those tables;
- the **connectors**: their workers are stopped and removed, with the
  datamodels of the sources;
- the `ExternalSecret`, and with it the Kubernetes Secret it created;
- the **team**.

It does **not** remove:

- the **Iceberg tables** and their **error tables** in Snowflake Open Catalog,
  nor the **data files** on ADLS. A REST catalog belongs to its
  administrator: Popsink never drops its tables. Drop them in Snowflake if you
  no longer need them;
- the **Kafka topics** the sources wrote to;
- the **environment** (it was only looked up), the **API key**, and the
  secrets in **Key Vault**;
- the `ClusterSecretStore` and anything else you applied with `kubectl`.

If you recreate the pipeline afterwards, the subscriptions write into the
existing tables.

## Troubleshooting

### When the provider starts

| Message | Cause | Fix |
|---------|-------|-----|
| `the data-plane rejected the API key (HTTP 401)` | The key is mistyped, revoked, from another organization, or has **no role on an environment of this data-plane**. | Check the key on the **API** page of the control-plane (its preview shows the last characters) and its environments. A key granted another deployment's environment gets a 401 here. |
| `has no API key login route (HTTP 404)` | `base_url` does not end in `/api`, or points somewhere else (the control-plane, the UI path). | Use `ingressUrl` + `/api`. |
| `API key exchange failed with status 503` | The data-plane cannot reach the control-plane, or the environment is not synced yet (a new environment or a new grant). | Retry after a minute. If it persists, check the data-plane's outbound access to `controlPlaneUrl` and its deployment token. |
| `API key exchange failed with status 502` | The control-plane refused the data-plane's verification request. | Check the data-plane's `deploymentId` and deployment token (Helm values). |
| `API key exchange failed with status 400 ... only available in SELF_HOSTED mode` | The data-plane is not installed in `SELF_HOSTED` mode. | Set `deploymentMode: SELF_HOSTED`, or use a data-plane `token` for a standalone data-plane. |
| `Conflicting credentials` | Both `POPSINK_API_KEY` and `POPSINK_TOKEN` are set. | Unset `POPSINK_TOKEN`. |

### During the apply

- **403 on a resource** (`failed with status 403 (forbidden)`): the key has the
  `user` role on the environment. Give it `admin` in the control-plane; the
  provider picks the new role up at its next token, within 10 minutes, or
  right away on the next run.
- **422 on a configuration**: the data-plane refused a field, and the error
  names it:

  ```text
  Error: Invalid Connector Configuration Field "storage_type"

  The data-plane refused storage_type: Input should be 's3', 'adls' or 'gcs'
  ```

  A rule that spans several fields is reported on `configuration` with a
  message that names them. On create the data-plane runs only some of its
  checks: set `validate_credentials = true` on a connector to have every field
  checked and its credentials tried before it is created. This needs the
  data-plane to reach the source or target at apply time.
- **A refused Secret reference** (status 400, naming the field): the Secret is
  missing, is in another namespace, lacks one of the two labels or carries
  another team's label, lacks the key, or is one of the data-plane's own. Check
  it with:

  ```bash
  kubectl get secret popsink-erp-replication-credentials -n popsink --show-labels
  ```

- **The ExternalSecret never becomes ready** (the apply waits on
  `kubernetes_manifest.credentials`): `kubectl describe externalsecret -n popsink`
  shows why, usually a missing vault permission or a misspelled secret name.
- **`no datamodel` from `popsink_datamodel`**: the source does not capture that
  table. The error lists the tables it captures; check the spelling in
  `ibmi_tables` or `mongo_collections`.
- **A worker ends in `error`** after `run = true`: the apply completes with a
  warning. The cause is in the connector's logs in the Popsink UI, or in the
  worker pod's logs in the `popsink` namespace. Usually it is network access
  from the cluster or a missing privilege on the source.

### TLS and private ingresses

An ingress with a certificate from a private CA fails with `x509: certificate
signed by unknown authority`. Give the provider that CA's certificate (PEM; a
bundle of several works too). It is trusted in addition to the system's
roots:

```hcl
provider "popsink" {
  base_url       = var.popsink_base_url
  ca_certificate = file("${path.module}/corporate-ca.pem")
}
```

or, without changing the configuration (in CI, say):

```bash
export POPSINK_CA_CERTIFICATE="$(cat corporate-ca.pem)"
```

To get the CA from the cluster, look at the ingress's TLS Secret
(`kubectl get ingress -n popsink -o yaml`, then the `ca.crt` key of that
Secret when it has one), or ask whoever issued the certificate. A value that
holds no certificate fails with `Invalid CA certificate`.

`insecure = true` (or `POPSINK_INSECURE=true`) skips certificate verification
altogether. The API key and the tokens are then sent to whoever answers on
that address: use it only to try things out, never in CI. With both set,
`insecure` wins and the provider warns.

An internal ingress (a private IP, or an internal load balancer) is only
reachable from inside the virtual network: run Terraform on a self-hosted CI
agent or a VM in that network, through a VPN, or through an HTTP proxy that
reaches it. The provider uses the proxy in `HTTPS_PROXY`, except for the hosts
in `NO_PROXY`.
