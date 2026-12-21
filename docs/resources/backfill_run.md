---
page_title: "popsink_backfill_run Resource - Popsink"
subcategory: ""
description: |-
  Loads the rows a source table already holds into its destination, once per trigger value.
---

# popsink_backfill_run (Resource)

Loads the rows a source table already holds into its destination, once per value
of `trigger`, and waits for the end of the load.

It is meant for Terraform before 1.14 and for OpenTofu. With Terraform 1.14 or
later, prefer the [`popsink_backfill`](../actions/backfill.md) action.

## Example Usage

```hcl
resource "popsink_backfill_run" "orders" {
  subscription_id = popsink_subscription.orders.id

  # Change it to load the table again.
  trigger = "2026-12-21"
  timeout = "4h"
}
```

## Argument Reference

- `trigger` (Required) - Any value, such as a date or a ticket number. Changing it starts a new backfill.
- `subscription_id` (Optional) - The subscription to load: its source table into its destination. Exactly one of `subscription_id` and `datamodel_id` is required. Changing it starts a new backfill.
- `datamodel_id` (Optional) - The datamodel (source table) to load, into every target it is subscribed to or only `target_connector_id`. Changing it starts a new backfill.
- `target_connector_id` (Optional) - With `datamodel_id`, load only into this target connector. Changing it starts a new backfill.
- `mode` (Optional) - `append` (default) loads the table over the rows already delivered. `truncate` empties the destination table first, **which deletes its data**. Not every target can be emptied: the data-plane refuses `truncate` on Iceberg, for one. Changing it alone starts nothing: it applies to the next backfill.
- `timeout` (Optional) - How long to wait for the end of the load, as a Go duration (`30m`, `4h`). Defaults to `1h`. Changing it alone starts nothing.

## Attribute Reference

- `id` - The ID of the data-plane's backfill run. Tables of one source loaded together share a run.
- `rows_written` - How many rows the backfill wrote; null when the data-plane did not measure it.

## Behavior notes

- A backfill that is refused, fails or outlasts `timeout` fails the apply and
  is not recorded, so the next apply tries again. A table still waiting or
  loading by then is joined, not loaded twice; one that finished in the
  meantime is backfilled again.
- The reasons for a refusal are those of the
  [action](../actions/backfill.md#refusals).
- Destroying the resource only removes it from the state: the loaded rows stay,
  and a running load is not cancelled.
- There is nothing to import.
