---
page_title: "Popsink Provider"
subcategory: ""
description: |-
  The Popsink provider is used to interact with Popsink API resources to manage teams and connectors.
---

# Popsink Provider

The Popsink provider allows you to manage Popsink teams and connectors using Terraform.

Use the navigation to the left to read about the available resources.

## Schema

### Required

One of `api_key` or `token`; they conflict with each other.

### Optional

- `base_url` (String) The base URL of the data-plane API, ending in `/api`. Required for everything but the objects that [live on the control plane](#managing-the-organization). Can also be set via the `POPSINK_BASE_URL` environment variable.
- `api_key` (String, Sensitive) An organization API key issued by the control plane. Can also be set via the `POPSINK_API_KEY` environment variable. Conflicts with `token`.
- `token` (String, Sensitive) A raw data-plane bearer token, for a standalone data-plane with no control plane. Can also be set via the `POPSINK_TOKEN` environment variable. Conflicts with `api_key`.
- `control_plane_url` (String) The base URL of the control-plane API. Used by the objects that [live there](#managing-the-organization). Can also be set via the `POPSINK_CONTROL_PLANE_URL` environment variable. Defaults to `https://control-plane-api.popsink.com/api`.
- `insecure` (Boolean) Skip TLS certificate verification. Can also be set via the `POPSINK_INSECURE` environment variable. Defaults to `false`. Never applies to the default `control_plane_url`. Prefer `ca_certificate`.
- `ca_certificate` (String) PEM-encoded CA certificates to trust, in addition to the system's, when verifying the data-plane's certificate. Can also be set via the `POPSINK_CA_CERTIFICATE` environment variable. See [TLS and proxies](#tls-and-proxies).

## Authentication

### Organization API key (recommended)

Create an organization API key in the control plane and give it a role on each
environment Terraform manages: `admin` to create or change resources. The
provider exchanges the key for a 10-minute data-plane token when it starts, and
exchanges it again when that token expires or the data-plane answers 401, so a
revoked key stops working within minutes.

```bash
export POPSINK_BASE_URL="https://data-plane.example.com/api"
export POPSINK_API_KEY="your-organization-api-key"
export POPSINK_INSECURE="true"  # optional, for self-signed certificates
```

Then in your Terraform configuration:

```hcl
provider "popsink" {}
```

You can also configure the provider directly:

```hcl
provider "popsink" {
  base_url = "https://data-plane.example.com/api"
  api_key  = var.popsink_api_key
}
```

A request the key has no role for fails with a 403 that says so.

API key login needs a self-hosted data-plane attached to a control plane.

### Managing the organization

These objects live on the control plane:

- [`popsink_deployment`](resources/deployment.md) and the data source [`popsink_regions`](data-sources/regions.md),
- [`popsink_environment`](resources/environment.md), also a [data source](data-sources/environment.md),
- [`popsink_user`](resources/user.md) and [`popsink_user_access`](resources/user_access.md),
- [`popsink_api_key`](resources/api_key.md).

They need an organization API key created with the **organization role** `admin`,
which is set when the key is created: an existing key cannot be given it. Such a
key manages every deployment, environment and user of its organization, its
admins excepted, so keep it apart from the keys that only manage connectors.

They need no `base_url`, since a deployment is registered before its data-plane
exists:

```hcl
provider "popsink" {
  api_key = var.popsink_organization_admin_key
}
```

### Data-plane token (standalone data-plane)

For a data-plane that does not report to a control plane, set a data-plane
bearer token instead:

```hcl
provider "popsink" {
  base_url = "https://data-plane.example.com/api"
  token    = var.popsink_token
  insecure = true
}
```

Set `token` or `POPSINK_TOKEN` only when no API key is set: the provider refuses
a configuration that has both.

## TLS and proxies

The provider verifies the data-plane's certificate against the trust store of
the machine that runs Terraform. For an ingress whose certificate a private CA
issued, give that CA's certificate (or a bundle of several) in
`ca_certificate`; it is trusted in addition to the system's roots:

```hcl
provider "popsink" {
  base_url       = "https://popsink.internal.example.com/api"
  ca_certificate = file("${path.module}/corporate-ca.pem")
}
```

or, in CI:

```bash
export POPSINK_CA_CERTIFICATE="$(cat corporate-ca.pem)"
```

`insecure = true` skips verification altogether: the API key and the tokens
then go to whoever answers on that address. Use it only to try things out.

The provider reaches both APIs through the proxy named by `HTTPS_PROXY`
(or `HTTP_PROXY` for an `http://` URL), except for the hosts in `NO_PROXY`.

## Outbound connections

The provider connects to the data-plane's `base_url` and, only when a
configuration has an object that
[lives there](#managing-the-organization), to `control_plane_url`. It connects to nothing else: it has no telemetry, no
version check and no analytics. Terraform itself, not the provider, contacts its
registry during `init` and HashiCorp's checkpoint service; see
[Installing without Internet access](guides/air-gapped-install.md) to avoid
both.

## Guides

- [Getting started: a self-hosted data-plane on AKS](guides/self-hosted-aks.md) -
  from an API key to an IBM i and MongoDB replication into Iceberg, with
  credentials in Azure Key Vault
- [Adopting objects created in the UI](guides/adopting-existing-objects.md) -
  import by name and configuration generation
- [Installing without Internet access](guides/air-gapped-install.md) - from the
  mirror bundle attached to each release
- [Using OpenTofu](guides/opentofu.md) - what differs from Terraform

## Resources

- [popsink_deployment](resources/deployment.md) - Register self-hosted deployments on the control plane
- [popsink_environment](resources/environment.md) - Manage the environments of a deployment
- [popsink_user](resources/user.md) - Invite users to the organization
- [popsink_user_access](resources/user_access.md) - Give users a role on an environment
- [popsink_api_key](resources/api_key.md) - Manage organization API keys
- [popsink_team](resources/team.md) - Manage Popsink teams
- [popsink_connector](resources/connector.md) - Manage Popsink connectors (source/target)
