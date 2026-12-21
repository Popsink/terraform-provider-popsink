---
page_title: "Adopting objects created in the UI"
subcategory: "Guides"
description: |-
  Bring connectors, subscriptions and teams made in the Popsink UI under Terraform, without recreating them.
---

# Adopting objects created in the UI

Connectors and subscriptions made in the UI can be managed by Terraform without
being recreated: no new snapshot, no restart. Terraform (1.5 or later) writes
the configuration for you.

## 1. Name what to import

Write one `import` block per object. The `id` is the object's id, or its name:

| Resource | By name |
|----------|---------|
| `popsink_env` | `<environment>` |
| `popsink_team` | `<environment>/<team>` |
| `popsink_team_member` | `<environment>/<team>/<user email>` |
| `popsink_connector` | `<environment>/<connector>` |
| `popsink_datamodel` | `<environment>/<datamodel>` |
| `popsink_subscription` | `<environment>/<subscription>` |

```hcl
import {
  to = popsink_connector.ibmi
  id = "production/ibmi-erp"
}

import {
  to = popsink_connector.lake
  id = "production/lake"
}

import {
  to = popsink_subscription.orders
  id = "production/orders"
}
```

Subscription and datamodel names are not unique: when several objects share the
name, the import fails and lists their ids.

## 2. Generate the configuration

```bash
terraform plan -generate-config-out=generated.tf
```

Every option that is set is written out. Review the file, then replace the ids
with references (`popsink_connector.lake.id`) where you want the dependency.

### Credentials

The data-plane never reads a credential back:

- A Kubernetes Secret reference is imported as `secret_refs`: nothing to do.
- A credential typed in the UI is imported as `"<redacted>"` in `configuration`,
  which tells the data-plane to keep the value it holds. The plan warns and
  names each one. To manage it in Terraform, remove it from `configuration` and
  set it in `secret_refs`, `sensitive_configuration_wo` or
  `sensitive_configuration`; see
  [Handling secrets](../resources/connector.md#handling-secrets).
- `encrypt_key` in a subscription's `mapper`, and the broker credentials of
  `popsink_env`, are generated as `null`. **Set them before you change the
  mapper or `retention_configuration`**: those are sent as a whole.

## 3. Apply

```bash
terraform apply
```

The summary must read `0 to add, 0 to change, 0 to destroy`: the objects enter
the state and nothing is sent to the data-plane. The next `terraform plan` is
empty. You can then delete the `import` blocks.
