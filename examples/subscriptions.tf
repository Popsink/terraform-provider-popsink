# One subscription per source table. The data-plane derives a datamodel for
# every table a source captures (its whitelist); popsink_datamodel finds it.
# For tens of tables, iterate over the table names instead (see the
# popsink_subscription documentation).
#
# A subscription change restarts its target's worker when that worker runs,
# never the source. The Iceberg target below sets no desired_state, so its
# worker is not started by this configuration: subscribing every table costs
# no restart.

# --- IBM i: three tables of MYLIB into Iceberg ---

data "popsink_datamodel" "ibmi_orders" {
  source_connector_id = popsink_connector.ibmi_source.id
  schema              = "MYLIB"
  table               = "ORDERS"
}

data "popsink_datamodel" "ibmi_customers" {
  source_connector_id = popsink_connector.ibmi_source.id
  schema              = "MYLIB"
  table               = "CUSTOMERS"
}

data "popsink_datamodel" "ibmi_invoices" {
  source_connector_id = popsink_connector.ibmi_source.id
  schema              = "MYLIB"
  table               = "INVOICES"
}

resource "popsink_subscription" "ibmi_orders" {
  name                = "ibmi-orders-to-iceberg"
  datamodel_id        = data.popsink_datamodel.ibmi_orders.id
  target_connector_id = popsink_connector.iceberg_target.id

  # Created as <namespace>.<table>: bronze.orders. Left unset, the data-plane
  # names the table after the source table.
  target_table_name = "orders"

  # Records Iceberg refuses land in this table, beside the data.
  error_table_enabled = true
  error_table_name    = "orders_errors"

  iceberg = {
    metadata_columns = true
  }

  desired_state = "running"
}

resource "popsink_subscription" "ibmi_customers" {
  name                = "ibmi-customers-to-iceberg"
  datamodel_id        = data.popsink_datamodel.ibmi_customers.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "customers"
}

resource "popsink_subscription" "ibmi_invoices" {
  name                = "ibmi-invoices-to-iceberg"
  datamodel_id        = data.popsink_datamodel.ibmi_invoices.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "invoices"
}

# --- MongoDB: two collections into the same Iceberg target ---

data "popsink_datamodel" "mongo_orders" {
  source_connector_id = popsink_connector.mongo_source.id
  table               = "orders"
}

data "popsink_datamodel" "mongo_customers" {
  source_connector_id = popsink_connector.mongo_source.id
  table               = "customers"
}

resource "popsink_subscription" "mongo_orders" {
  name                = "mongo-orders-to-iceberg"
  datamodel_id        = data.popsink_datamodel.mongo_orders.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "mongo_orders"
}

resource "popsink_subscription" "mongo_customers" {
  name                = "mongo-customers-to-iceberg"
  datamodel_id        = data.popsink_datamodel.mongo_customers.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "mongo_customers"
}

# --- A mapper: pick, rename and transform columns ---

resource "popsink_subscription" "customers_masked" {
  name                = "ibmi-customers-masked"
  datamodel_id        = data.popsink_datamodel.ibmi_customers.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "customers_masked"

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
    concatenate = [
      { path = "FIRSTNAME" },
      { static = " " },
      { path = "LASTNAME" },
    ]
  }

  mapper {
    key         = "created_on"
    path        = "CRTDATE"
    cast        = "date"
    cast_format = "%Y%m%d"
  }

  # Pause delivery without deleting the subscription.
  desired_state = "paused"
}
