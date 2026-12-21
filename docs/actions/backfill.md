---
page_title: "popsink_backfill Action - Popsink"
subcategory: ""
description: |-
  Loads the rows a source table already holds into its destination.
---

# popsink_backfill (Action)

Loads the rows a source table already holds into its destination, and waits for
the end of the load. It starts the same backfill as the Backfill button of the
Popsink UI.

An action needs **Terraform 1.14 or later**. With an older Terraform, or with
OpenTofu, use the [`popsink_backfill_run`](../resources/backfill_run.md)
resource.

## Example Usage

### Load a table when its subscription is created

```hcl
resource "popsink_subscription" "orders" {
  name                = "orders-to-iceberg"
  datamodel_id        = data.popsink_datamodel.orders.id
  target_connector_id = popsink_connector.iceberg_target.id

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.popsink_backfill.orders]
    }
  }
}

action "popsink_backfill" "orders" {
  config {
    subscription_id = popsink_subscription.orders.id
    timeout         = "4h"
  }
}
```

The source and the target connectors must be running by then: see
[Refusals](#refusals).

### Load it again by hand

```bash
terraform apply -invoke=action.popsink_backfill.orders
```

## Argument Reference

- `subscription_id` (Optional) - The subscription to load: its source table into its destination. Exactly one of `subscription_id` and `datamodel_id` is required.
- `datamodel_id` (Optional) - The datamodel (source table) to load, into every target it is subscribed to or only `target_connector_id`.
- `target_connector_id` (Optional) - With `datamodel_id`, load only into this target connector.
- `mode` (Optional) - `append` (default) loads the table over the rows already delivered. `truncate` empties the destination table first, **which deletes its data**. Not every target can be emptied: the data-plane refuses `truncate` on Iceberg, for one.
- `timeout` (Optional) - How long to wait for the end of the load, as a Go duration (`30m`, `4h`). Defaults to `1h`. A load that outlasts it fails the apply but goes on in the data-plane.

## Refusals

The apply fails with the data-plane's reason when:

- the backfill cannot start: no loader covers the source and target, a connector, table or subscription is paused, the target cannot be emptied;
- the load fails, a limit found when it starts included;
- the source connector is already running a backfill in the other `mode`. A source has one active run, and a table added to it is loaded in that run's mode, so the provider refuses rather than empty a table you asked to append to.

When `datamodel_id` reaches several targets and only some can be loaded, those
are loaded and a warning names the others.

Interrupting Terraform does not cancel a load. A table still waiting or loading
is joined by the next backfill, not loaded twice.
