# --- Sources ---

resource "popsink_connector" "ibmi" {
  name           = "${var.team_name}-ibmi"
  connector_type = "IBMI_SOURCE"
  team_id        = popsink_team.this.id

  configuration = {
    host    = var.ibmi_host
    port    = 446
    user    = var.ibmi_user
    schemas = [var.ibmi_library]
    # Every table a subscription reads must be captured here: the data-plane
    # derives one datamodel per captured table.
    whitelist        = join(",", [for t in sort(tolist(var.ibmi_tables)) : "${var.ibmi_library}.${t}"])
    incremental_load = true
  }

  secret_refs = {
    password = { name = local.credentials_secret, key = "ibmi-password" }
  }

  desired_state = local.worker_state
  state_timeout = "10m"

  depends_on = [kubernetes_manifest.credentials]
}

resource "popsink_connector" "mongo" {
  name           = "${var.team_name}-mongo"
  connector_type = "MONGO_SOURCE"
  team_id        = popsink_team.this.id

  configuration = {
    connection_string  = var.mongo_connection_string
    user               = var.mongo_user
    auth_source        = "admin"
    database           = var.mongo_database
    whitelist          = join(",", sort(keys(var.mongo_collections)))
    collection_schemas = var.mongo_collections
  }

  sensitive_configuration_wo = {
    password = ephemeral.azurerm_key_vault_secret.mongo_password.value
  }
  sensitive_configuration_wo_version = var.mongo_password_version

  desired_state = local.worker_state
  state_timeout = "10m"
}

# --- Target: Iceberg tables in Snowflake Open Catalog, data files on ADLS ---

resource "popsink_connector" "iceberg" {
  name           = "${var.team_name}-iceberg"
  connector_type = "ICEBERG_TARGET"
  team_id        = popsink_team.this.id

  configuration = {
    catalog_type     = "rest"
    catalog_uri      = var.iceberg_catalog_uri
    warehouse        = var.iceberg_catalog_name
    namespace        = var.iceberg_namespace
    auth_mode        = "oauth2"
    oauth2_client_id = var.iceberg_oauth2_client_id
    scope            = "PRINCIPAL_ROLE:${var.iceberg_principal_role}"

    storage_mode      = "static"
    storage_type      = "adls"
    storage_auth      = "service_principal"
    adls_account_name = var.adls_account_name
    adls_tenant_id    = var.adls_tenant_id
    adls_client_id    = var.adls_client_id
  }

  secret_refs = {
    oauth2_client_secret = { name = local.credentials_secret, key = "iceberg-oauth2-client-secret" }
    adls_client_secret   = { name = local.credentials_secret, key = "adls-client-secret" }
  }

  desired_state = local.worker_state
  state_timeout = "10m"

  depends_on = [kubernetes_manifest.credentials]
}
