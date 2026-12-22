---
page_title: "popsink_environment Resource - Popsink"
subcategory: ""
description: |-
  Manages an environment of a Popsink deployment, on the control plane.
---

# popsink_environment (Resource)

Manages an environment of a Popsink deployment, on the control plane.
It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

The control plane owns the environments of the deployments attached to it. The
data-plane mirrors each one under the same id, with a `default` team, the next
time it fetches its configuration: every 10 minutes at most.

## Example Usage

```hcl
resource "popsink_environment" "staging" {
  deployment_id = popsink_deployment.production.id
  name          = "staging"
}
```

Every deployment starts with an environment named `prod`. Read its id with the
[data source](../data-sources/environment.md), or import it to manage it.

### popsink_environment or popsink_env?

- `popsink_environment` for a deployment attached to a control plane. Its
  data-plane refuses to create an environment for an API key.
- [`popsink_env`](env.md) for a standalone data-plane, or, once imported, to
  give a mirrored environment a broker of its own. Leave its `name` to
  `popsink_environment`: the data-plane takes the control plane's back.

## Argument Reference

- `deployment_id` (Required) - The ID of the deployment. Changing it replaces the environment.
- `name` (Required) - The environment name, unique in the deployment: 3 to 100 letters, digits, hyphens and underscores.
- `deletion_protection` (Optional) - Refuse to destroy or replace the environment while `true`. Defaults to `true`.

## Attribute Reference

- `id` - The environment ID, the same on the data-plane: the `env_id` of a [team](team.md).

## Destroying an environment

The data-plane deletes a removed environment **with everything it holds**, and
no countdown protects it. Set `deletion_protection = false` and apply, then
destroy.

## Import

Import by id, or by deployment and name:

```hcl
import {
  to = popsink_environment.prod
  id = "22222222-2222-4222-8222-222222222222/prod" # or the environment's id
}
```
