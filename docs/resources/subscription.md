---
page_title: "popsink_subscription Resource - Popsink"
subcategory: ""
description: |-
  Manages a Popsink subscription: one source table delivered to a target connector.
---

# popsink_subscription (Resource)

Manages a Popsink subscription: one source table (a datamodel) delivered to a
target [connector](connector.md), optionally through a mapper. Find the
datamodel of a source table with the [`popsink_datamodel`](../data-sources/datamodel.md)
data source.

## Example Usage

### Every table of a source into Iceberg

```hcl
data "popsink_datamodel" "ibmi" {
  for_each = toset(["ORDERS", "CUSTOMERS", "INVOICES"])

  source_connector_id = popsink_connector.ibmi_source.id
  schema              = "MYLIB"
  table               = each.key
}

resource "popsink_subscription" "ibmi_to_iceberg" {
  for_each = data.popsink_datamodel.ibmi

  name                = "ibmi-${lower(each.key)}-to-iceberg"
  datamodel_id        = each.value.id
  target_connector_id = popsink_connector.iceberg_target.id

  # Created in the target connector's namespace: bronze.orders, ...
  target_table_name = lower(each.key)

  error_table_enabled = true
  error_table_name    = "${lower(each.key)}_errors"

  iceberg = {
    metadata_columns = true
  }

  desired_state = "running"
}
```

### With a mapper

Each `mapper` block is one destination column, in order. Without any, the
subscription delivers the source columns as they are.

```hcl
resource "popsink_subscription" "customers_masked" {
  name                = "customers-masked"
  datamodel_id        = data.popsink_datamodel.ibmi["CUSTOMERS"].id
  target_connector_id = popsink_connector.iceberg_target.id

  mapper {
    key         = "customer_id"
    path        = "CUSTNO"
    cast        = "long"
    primary_key = true
    nullable    = false
  }

  mapper {
    key         = "email_hash"
    path        = "EMAIL"
    hash_method = "sha256"
  }

  mapper {
    key         = "full_name"
    concatenate = [{ path = "FIRSTNAME" }, { static = " " }, { path = "LASTNAME" }]
  }

  mapper {
    key            = "ssn"
    path           = "SSN"
    encrypt_method = "aes-256-gcm"
    encrypt_key    = var.ssn_key
  }
}
```

## Argument Reference

- `name` (Required) - The name of the subscription.
- `datamodel_id` (Required) - The datamodel (source table) this subscription reads from, usually `data.popsink_datamodel.<name>.id`. Changing this forces a new subscription.
- `target_connector_id` (Required) - The target connector this subscription delivers to. Changing this forces a new subscription.
- `target_table_name` (Optional) - The destination table. Left unset, the data-plane names it after the source table (with its schema when two schemas of the source hold the same table). On an Iceberg target the table is created in the target connector's `namespace`. A name the target cannot carry is rewritten by the data-plane; the provider reports it as an error naming both spellings.
- `mapper` (Optional, block, repeatable) - One destination column each. Conflicts with `smt_config`.
  - `key` (Required) - The destination column name.
  - `path` (Optional) - The source field the value is read from.
  - `static` (Optional) - A constant value, used when neither `path` nor `concatenate` supplies one.
  - `static_on` (Optional) - `always` (default) or `create`. HubSpot targets only.
  - `concatenate` (Optional) - A list of `{ path = ... }` or `{ static = ... }` parts joined into the value.
  - `cast` (Optional) - `string`, `int`, `long`, `float`, `double`, `decimal`, `bool`, `date`, `datetime` or `time`.
  - `cast_format` (Optional) - A strftime pattern for a date or time cast; `p,s` for a decimal cast (default `38,9`).
  - `primary_key` (Optional) - Whether the column is part of the destination's key. Defaults to false.
  - `nullable` (Optional) - Whether the column accepts nulls. Defaults to true.
  - `partition` (Optional) - BigQuery targets only: partition the created history table on this column.
  - `hash_method` (Optional) - `md5`, `sha256` or `sha512`.
  - `encrypt_method` (Optional) - `aes-256-gcm`; requires `encrypt_key`.
  - `encrypt_key` (Optional, Sensitive) - The encryption passphrase. The data-plane reads it back as `<redacted>`; sending `<redacted>` keeps the stored key.
- `smt_config` (Optional) - The mapper as raw JSON (`jsonencode([...])`): a list of mapper columns with the data-plane's field names (`key`, `path`, `cast`, `concatenate_fields`, ...). An escape hatch for a field the `mapper` blocks do not cover yet. Conflicts with `mapper`.
- `iceberg` (Optional) - Iceberg targets only. Left unset, the data-plane's defaults apply and are not tracked.
  - `metadata_columns` (Optional) - Add `__kafka_partition`, `__kafka_offset`, `__kafka_timestamp` and `__ingested_at` to every row. On for a new subscription.
  - `format_version` (Optional) - `2` or `3`; the target connector's default when unset.
  - `partition` (Optional) - The partition spec: a list of `{ column, transform }`, transform being `identity`, `year`, `month`, `day`, `hour`, `bucket[N]` or `truncate[W]`.
  - `table_properties` (Optional) - Merged over the target connector's defaults.

  `format_version`, `partition` and `table_properties` only apply to a table the target has not created yet.
- `error_table_enabled` (Optional) - Whether records the target refuses go to an error table instead of blocking delivery.
- `error_table_name` (Optional) - Name of the error table. Refused when the target cannot carry it, or when a subscription of the same target already delivers into it.
- `error_table_target_id` (Optional) - Another target connector that receives the error-table rows. Leave it unset on a target that keeps its error tables itself, such as Iceberg.
- `consumer_id` (Optional) - Consumer ID for the subscription.
- `desired_state` (Optional) - `running` (enabled) or `paused` (disabled). A new subscription runs unless this says otherwise.

## Attribute Reference

- `id` - The unique identifier of the subscription.
- `status` - The current runtime status (e.g. `live`, `paused`, `building`, `error`).
- `config_hash` - Server-computed stable hash of the subscription configuration.

## Drift

A mapper changed outside Terraform (in the UI, say) shows in the next plan, in
the form it is configured in (`mapper` blocks or `smt_config`). Defaults the
data-plane fills in (`nullable = true`, `static_on = "always"`) and encryption
keys, which it never reads back, are not drift. So are `iceberg` options when
`iceberg` is unset.

## Loading existing rows

A subscription delivers the changes its source streams. To load the rows the
table already holds, start a backfill: with the
[`popsink_backfill`](../actions/backfill.md) action (Terraform 1.14 or later),
which an `action_trigger` can invoke when the subscription is created, or with
the [`popsink_backfill_run`](backfill_run.md) resource.

## Target restarts

Creating, changing, starting or pausing a subscription restarts its target
connector's worker when that worker is running, so it reads its new set of
subscriptions; the source is never restarted. The provider spends one call per
subscription created, plus one when `error_table_target_id` or `iceberg` is set
and one when `desired_state = "paused"`. To subscribe many tables without
restarting a running target once per table, create the target stopped
(`desired_state = "stopped"` on its `popsink_connector`, or unset) and start it
once the subscriptions exist.

## Import

Import by id, or by name:

```hcl
import {
  to = popsink_subscription.example
  id = "production/example" # or the id
}
```

The mapper is read as `mapper` blocks, with `encrypt_key` left unset. Names are
not unique: the import fails and lists the ids when several share the name.

`terraform plan -generate-config-out=generated.tf` then writes the
configuration; see
[Adopting objects created in the UI](../guides/adopting-existing-objects.md).
