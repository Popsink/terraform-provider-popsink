# One subscription per source table. The data-plane derives a datamodel for
# every table a source captures (its whitelist); popsink_datamodel finds it.
#
# A subscription change restarts its target's worker when that worker runs,
# never the source. The Iceberg target below sets no desired_state, so its
# worker is not started by this configuration: subscribing every table costs
# no restart.

# --- IBM i: three tables of MYLIB into Iceberg ---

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

  # Created as <namespace>.<table>: bronze.orders, ... Left unset, the
  # data-plane names the table after the source table.
  target_table_name = lower(each.key)

  # Records Iceberg refuses land in this table, beside the data.
  error_table_enabled = true
  error_table_name    = "${lower(each.key)}_errors"

  iceberg = {
    metadata_columns = true
  }

  desired_state = "running"
}

# --- MongoDB: two collections into the same Iceberg target ---

data "popsink_datamodel" "mongo" {
  for_each = toset(["orders", "customers"])

  source_connector_id = popsink_connector.mongo_source.id
  table               = each.key
}

resource "popsink_subscription" "mongo_to_iceberg" {
  for_each = data.popsink_datamodel.mongo

  name                = "mongo-${each.key}-to-iceberg"
  datamodel_id        = each.value.id
  target_connector_id = popsink_connector.iceberg_target.id
  target_table_name   = "mongo_${each.key}"

  desired_state = "running"
}

# --- A mapper: pick, rename and transform columns ---

resource "popsink_subscription" "customers_masked" {
  name                = "ibmi-customers-masked"
  datamodel_id        = data.popsink_datamodel.ibmi["CUSTOMERS"].id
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
