---
page_title: "popsink_environment Data Source - Popsink"
subcategory: ""
description: |-
  Looks up an environment of a deployment by name, on the control plane.
---

# popsink_environment (Data Source)

Looks up an environment of a deployment by name, on the control plane.
It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

## Example Usage

```hcl
data "popsink_environment" "prod" {
  deployment_id = popsink_deployment.production.id
  name          = "prod"
}
```

## Argument Reference

- `deployment_id` (Required) - The ID of the deployment.
- `name` (Required) - The environment name.

## Attribute Reference

- `id` - The environment ID, the same on the data-plane.
