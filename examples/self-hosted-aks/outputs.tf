output "team_id" {
  description = "The team that owns the connectors; a Secret a connector references must carry the label popsink.io/team.<this id>=true."
  value       = popsink_team.this.id
}

output "connector_status" {
  description = "Worker status of each connector: live, paused, building or error."
  value = {
    ibmi    = popsink_connector.ibmi.status
    mongo   = popsink_connector.mongo.status
    iceberg = popsink_connector.iceberg.status
  }
}

output "iceberg_tables" {
  description = "The Iceberg table each source table is delivered to."
  value = merge(
    { for t, s in popsink_subscription.ibmi : "${var.ibmi_library}.${t}" => "${var.iceberg_namespace}.${s.target_table_name}" },
    { for c, s in popsink_subscription.mongo : "${var.mongo_database}.${c}" => "${var.iceberg_namespace}.${s.target_table_name}" },
  )
}
