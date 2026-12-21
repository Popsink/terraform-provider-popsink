# One subscription per source table: IBM i tables keep their name in lower
# case, MongoDB collections are prefixed with mongo_.

data "popsink_datamodel" "ibmi" {
  for_each = var.ibmi_tables

  source_connector_id = popsink_connector.ibmi.id
  schema              = var.ibmi_library
  table               = each.key
}

resource "popsink_subscription" "ibmi" {
  for_each = data.popsink_datamodel.ibmi

  name                = "${var.team_name}-ibmi-${lower(each.key)}"
  datamodel_id        = each.value.id
  target_connector_id = popsink_connector.iceberg.id

  # Created as <namespace>.<table>, for example bronze.orders.
  target_table_name = lower(each.key)

  # Rows Iceberg refuses land beside the data instead of blocking delivery.
  error_table_enabled = true
  error_table_name    = "${lower(each.key)}_errors"

  iceberg = {
    metadata_columns = true
  }
}

data "popsink_datamodel" "mongo" {
  for_each = var.mongo_collections

  source_connector_id = popsink_connector.mongo.id
  table               = each.key
}

resource "popsink_subscription" "mongo" {
  for_each = data.popsink_datamodel.mongo

  name                = "${var.team_name}-mongo-${lower(each.key)}"
  datamodel_id        = each.value.id
  target_connector_id = popsink_connector.iceberg.id
  target_table_name   = "mongo_${lower(each.key)}"

  error_table_enabled = true
  error_table_name    = "mongo_${lower(each.key)}_errors"

  iceberg = {
    metadata_columns = true
  }
}
