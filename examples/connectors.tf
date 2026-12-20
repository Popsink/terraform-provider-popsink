# --- Sources ---

resource "popsink_connector" "kafka_source" {
  name           = "kafka-source"
  connector_type = "KAFKA_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    bootstrap_servers = "kafka.example.com:9092"
    security_protocol = "SASL_SSL"
    sasl_mechanism    = "SCRAM-SHA-256"
    sasl_username     = "admin"
    topic             = "orders"
  }

  sensitive_configuration = {
    sasl_password = var.kafka_password
  }

  # Declaratively run the worker and wait for it to converge.
  desired_state = "running"
  state_timeout = "10m"
}

resource "popsink_connector" "postgres_source" {
  name           = "postgres-source"
  connector_type = "POSTGRES_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host      = "postgres.example.com"
    port      = "5432"
    database  = "production"
    user      = "replication_user"
    whitelist = "public.orders,public.customers"
    init_load = true
  }

  sensitive_configuration = {
    password = var.postgres_password
  }

  # Fail the apply if the credentials can't reach the database.
  validate_credentials = true
}

resource "popsink_connector" "ibmi_source" {
  name           = "ibmi-source"
  connector_type = "IBMI_SOURCE"
  team_id        = popsink_team.example.id

  # Fields: data-plane IBMISourceCredentials (ibmi_source_dto.py).
  configuration = {
    host = "ibmi.example.com"
    port = 446
    user = "POPSINK"
    # The libraries to capture: a list, even for one.
    schemas = ["MYLIB"]
    # Comma-separated tables of those libraries; empty captures none until tables are added.
    whitelist        = "MYLIB.ORDERS,MYLIB.CUSTOMERS,MYLIB.INVOICES"
    incremental_load = true
  }

  sensitive_configuration = {
    password = var.ibmi_password
  }

  desired_state = "running"
  state_timeout = "10m"
}

# The same IBM i source, with its password write-only (Terraform 1.11+): sent
# to the data-plane, never stored in the plan or the state. Terraform cannot
# see a change to a write-only value, so bump the version to rotate it.
resource "popsink_connector" "ibmi_source_write_only" {
  name           = "ibmi-source-write-only"
  connector_type = "IBMI_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host             = "ibmi.example.com"
    port             = 446
    user             = "POPSINK"
    schemas          = ["MYLIB"]
    whitelist        = "MYLIB.ORDERS,MYLIB.CUSTOMERS"
    incremental_load = true
  }

  sensitive_configuration_wo = {
    password = var.ibmi_password
  }
  sensitive_configuration_wo_version = 1
}

# The same IBM i source, with its password read from a Kubernetes Secret in
# the connector worker's namespace (for example one the Azure Key Vault CSI
# driver or External Secrets keeps in sync), labelled
# popsink.io/connector-secret=true and popsink.io/team.<team-id>=true. The
# value never goes through
# Terraform or the Popsink API: the data-plane only checks that the secret and
# the key exist, and the kubelet resolves the value on the worker pod.
resource "popsink_connector" "ibmi_source_secret_ref" {
  name           = "ibmi-source-secret-ref"
  connector_type = "IBMI_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host             = "ibmi.example.com"
    port             = 446
    user             = "POPSINK"
    schemas          = ["MYLIB"]
    whitelist        = "MYLIB.ORDERS,MYLIB.CUSTOMERS"
    incremental_load = true
  }

  secret_refs = {
    password = { name = "ibmi-credentials", key = "password" }
  }
}

resource "popsink_connector" "mongo_source" {
  name           = "mongo-source"
  connector_type = "MONGO_SOURCE"
  team_id        = popsink_team.example.id

  # Fields: data-plane MongoSourceCredentials (mongo_source_dto.py).
  configuration = {
    # No credentials in the URI: the data-plane refuses them there.
    connection_string = "mongodb://mongo-0.example.com:27017,mongo-1.example.com:27017/?replicaSet=rs0"
    user              = "popsink"
    auth_source       = "admin"
    database          = "shop"
    whitelist         = "orders,customers"

    # A document store has no catalog: declare the columns of every captured
    # collection, _id included. Types: string, int32, int64, double, bool,
    # timestamp, binary, objectid, json.
    collection_schemas = {
      orders = {
        _id        = "objectid"
        customer   = "objectid"
        total      = "double"
        created_at = "timestamp"
      }
      customers = {
        _id   = "objectid"
        email = "string"
      }
    }
  }

  sensitive_configuration = {
    password = var.mongo_password
  }
}

resource "popsink_connector" "oracle_source" {
  name           = "oracle-source"
  connector_type = "ORACLE_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host         = "oracle.example.com"
    port         = 1521
    service_name = "ORCLPDB1"
    user         = "logminer_user"
    whitelist    = "SALES.ORDERS,SALES.CUSTOMERS"
    init_load    = true
  }

  sensitive_configuration = {
    password = var.oracle_source_password
  }
}

resource "popsink_connector" "mssql_source" {
  name           = "mssql-source"
  connector_type = "MSSQL_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host                     = "mssql.example.com"
    port                     = 1433
    database                 = "production"
    user                     = "cdc_user"
    encrypt                  = true
    trust_server_certificate = false
    whitelist                = "dbo.orders,dbo.customers"
    init_load                = true
  }

  sensitive_configuration = {
    password = var.mssql_password
  }
}

resource "popsink_connector" "hubspot_source" {
  name           = "hubspot-source"
  connector_type = "HUBSPOT_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
  }

  sensitive_configuration = {
    access_token = var.hubspot_access_token
  }
}

# --- Targets ---

resource "popsink_connector" "oracle_target" {
  name           = "oracle-target"
  connector_type = "ORACLE_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    host     = "oracle.example.com"
    port     = 1521
    database = "ORCL"
    username = "admin"
    schema   = "DATA"
    table    = "ORDERS"
  }

  sensitive_configuration = {
    password = var.oracle_password
  }
}

resource "popsink_connector" "kafka_target" {
  name           = "kafka-target"
  connector_type = "KAFKA_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    bootstrap_servers = "kafka.example.com:9092"
    security_protocol = "SASL_SSL"
    sasl_mechanism    = "SCRAM-SHA-256"
    sasl_username     = "admin"
    topic             = "orders-replicated"
  }

  sensitive_configuration = {
    sasl_password = var.kafka_password
  }
}

# Iceberg on ADLS, tables registered in Snowflake Open Catalog (Polaris) through
# its REST API, data files written with a static Entra ID service principal.
# For Snowflake Horizon, set catalog_uri to the account's Horizon endpoint,
# leave oauth2_client_id empty and set scope = "session:role:<ROLE>".
resource "popsink_connector" "iceberg_target" {
  name           = "iceberg-target"
  connector_type = "ICEBERG_TARGET"
  team_id        = popsink_team.example.id

  # Fields: data-plane IcebergTargetCredentials (iceberg_target_dto.py).
  configuration = {
    catalog_type     = "rest"
    catalog_uri      = "https://myorg-myaccount.snowflakecomputing.com/polaris/api/catalog"
    warehouse        = "popsink_catalog"
    namespace        = "bronze"
    auth_mode        = "oauth2"
    oauth2_client_id = var.iceberg_oauth2_client_id
    scope            = "PRINCIPAL_ROLE:ALL"

    storage_mode      = "static"
    storage_type      = "adls"
    storage_auth      = "service_principal"
    adls_account_name = "mylake"
    adls_tenant_id    = var.azure_tenant_id
    adls_client_id    = var.adls_client_id
  }

  sensitive_configuration = {
    oauth2_client_secret = var.iceberg_oauth2_client_secret
    adls_client_secret   = var.adls_client_secret
  }
}

resource "popsink_connector" "snowflake_target" {
  name           = "snowflake-target"
  connector_type = "SNOWFLAKE_TARGET"
  team_id        = popsink_team.example.id

  configuration = {}
}

resource "popsink_connector" "postgres_target" {
  name           = "postgres-target"
  connector_type = "POSTGRES_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    host     = "postgres-dw.example.com"
    port     = "5432"
    database = "warehouse"
    user     = "loader"
    schema   = "public"
  }

  sensitive_configuration = {
    password = var.postgres_target_password
  }
}

resource "popsink_connector" "webhook_target" {
  name           = "webhook-target"
  connector_type = "WEBHOOK_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    host                = "https://example.com/ingest"
    authentication_type = "BEARER"
    request_method      = "POST"
  }

  sensitive_configuration = {
    token = var.webhook_token
  }
}
