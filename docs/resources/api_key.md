---
page_title: "popsink_api_key Resource - Popsink"
subcategory: ""
description: |-
  Manages an organization API key and the environments it reaches.
---

# popsink_api_key (Resource)

Manages an organization API key and the environments it reaches.
It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

## Example Usage

```hcl
resource "popsink_api_key" "data_team" {
  organization_id = var.popsink_organization_id
  name            = "data-team"

  environment_roles = {
    (popsink_environment.staging.id) = "admin"
  }
}
```

### Using the key

The key is for a configuration of its own, whose provider block has the
data-plane's `base_url`:

```hcl
provider "popsink" {
  base_url = "https://popsink.example.com/api"
  api_key  = var.data_team_key
}
```

Both in one configuration, with a second provider block fed by this resource,
only works once the data-plane is up **and** has mirrored the environment,
within 10 minutes of its creation. Before that, the data-plane answers that the
environment is "not synced to this deployment yet".

## Argument Reference

- `organization_id` (Required) - The ID of the organization, which must be the one of the key the provider uses. Changing it replaces the key.
- `name` (Required) - The key's display name. Changing it replaces the key.
- `environment_roles` (Optional) - The key's role on each environment it reaches, by environment ID: `admin` to create and change resources, or `user`. Changing it keeps the key. A role given or taken in the console is reverted. Defaults to none.

## Attribute Reference

- `id` - The API key ID.
- `key` (Sensitive) - The key itself.

## The key is in the state

The control plane shows a key once, when it creates it. The provider keeps it in
the state, in clear text: store the state in an encrypted backend with
restricted access.

## Rotating a key

Replace the resource. Have the new key exist before the old one is revoked:

```hcl
resource "popsink_api_key" "data_team" {
  # …
  lifecycle {
    create_before_destroy = true
  }
}
```

```bash
terraform apply -replace=popsink_api_key.data_team
```

To rotate on a schedule, use `replace_triggered_by` with a `time_rotating`
resource.

## Revoking the key Terraform runs with

The keys and the invitations it created outlive it. If a key with the
organization role leaks, revoke it in the console, then review the API keys and
the members of the organization: the audit log names the key that created each.

A key that has an organization role itself cannot be created, changed or revoked
here: do it in the console.

## Import

```hcl
import {
  to = popsink_api_key.data_team
  id = "11111111-1111-4111-8111-111111111111/66666666-6666-4666-8666-666666666666" # <organization_id>/<key id>
}
```

An imported key has a null `key`, since the API gives it at creation only.
