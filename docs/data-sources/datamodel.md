---
page_title: "popsink_datamodel Data Source - Popsink"
subcategory: ""
description: |-
  Look up the datamodel a source connector derived for one of its tables.
---

# popsink_datamodel (Data Source)

Look up the datamodel a source connector derived for one of its tables (or
MongoDB collections), to give a [`popsink_subscription`](../resources/subscription.md)
its `datamodel_id`.

Datamodels have no create endpoint: the data-plane creates one per table the
source captures (its whitelist) when the source is created, or when a table is
added to it. A data source that refers to a `popsink_connector` created in the
same configuration is read once that connector exists.

## Example Usage

```hcl
# IBM i: tables of the MYLIB library.
data "popsink_datamodel" "ibmi" {
  for_each = toset(["ORDERS", "CUSTOMERS", "INVOICES"])

  source_connector_id = popsink_connector.ibmi_source.id
  schema              = "MYLIB"
  table               = each.key
}

# MongoDB: collections, which have no schema.
data "popsink_datamodel" "mongo_orders" {
  source_connector_id = popsink_connector.mongo_source.id
  table               = "orders"
}

resource "popsink_subscription" "orders" {
  name                = "orders-to-iceberg"
  datamodel_id        = data.popsink_datamodel.ibmi["ORDERS"].id
  target_connector_id = popsink_connector.iceberg_target.id
}
```

## Argument Reference

- `source_connector_id` (Required) - The ID of the source connector that captures the table.
- `table` (Required) - The source table or collection, as spelled in the source's whitelist, without its schema: `ORDERS` for `MYLIB.ORDERS`. Matched exactly, then case-insensitively when that is unambiguous.
- `schema` (Optional) - The schema or library of the table (`MYLIB`). Only needed when the source captures tables of the same name in two schemas.

## Attribute Reference

- `id` - The datamodel ID.
- `name` - The datamodel name.
- `label` - What the Popsink UI calls the datamodel.
- `schema` - The table's schema or library, as the data-plane stores it; null for a source with no schemas, such as MongoDB.
- `source_topic` - The Kafka topic the source publishes the table on.
- `default_target_table` - The destination name a subscription takes when it sets no `target_table_name`.

The lookup fails if the source captures no such table, naming the tables it
does capture, or if the table is captured in more than one schema and `schema`
is unset.
