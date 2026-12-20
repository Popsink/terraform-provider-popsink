---
page_title: "popsink_connector Resource - Popsink"
subcategory: ""
description: |-
  Manages a Popsink connector (source or target).
---

# popsink_connector (Resource)

Manages a Popsink connector. A connector represents a data source or target integration (e.g., Kafka, Oracle, PostgreSQL, IBM i, Iceberg, Snowflake).

## Supported connector types

`connector_type` accepts any of the Popsink data-plane connector types. Every type
listed here can be created from Terraform.

**Sources**: `KAFKA_SOURCE`, `IBMI_SOURCE`, `ORACLE_SOURCE`, `POSTGRES_SOURCE`,
`MSSQL_SOURCE`, `MSSQL_LOG_SOURCE`, `MSSQL_CT_SOURCE`, `MYSQL_SOURCE`,
`MARIADB_SOURCE`, `DB2_SOURCE`, `DB2_LOG_SOURCE`, `MONGO_SOURCE`,
`POSTGRES_DLT_SOURCE`, `MYSQL_DLT_SOURCE`, `MSSQL_DLT_SOURCE`, `ORACLE_DLT_SOURCE`,
`IBMI_DLT_SOURCE`, `DB2_DLT_SOURCE`, `FILESYSTEM_DLT_SOURCE`, `DLT_SOURCE`,
`ZENDESK_SOURCE`, `SHOPIFY_SOURCE`, `PIPEDRIVE_SOURCE`, `HUBSPOT_SOURCE`,
`GOOGLE_ADS_SOURCE`, `FACEBOOK_ADS_SOURCE`, `SHAREPOINT_SOURCE`,
`SALESFORCE_SOURCE`, `POPSINK_SOURCE`, `DATAGEN_SOURCE`, `BIGQUERY_SOURCE`,
`SNOWFLAKE_SOURCE`.

**Targets**: `ORACLE_TARGET`, `KAFKA_TARGET`, `ICEBERG_TARGET`, `PARQUET_TARGET`,
`UNITY_CATALOG_TARGET`, `SNOWFLAKE_TARGET`, `POSTGRES_TARGET`, `MSSQL_TARGET`,
`MARIADB_TARGET`, `ELASTICSEARCH_TARGET`, `BIGQUERY_TARGET`, `WEBHOOK_TARGET`,
`HUBSPOT_TARGET`.

A data-plane older than the provider may not know every type listed here; it
then refuses the connector with an error naming `connector_type`.

The fields inside `configuration` depend on the connector type: they are the
data-plane's `json_configuration` fields for that type. The IBM i, MongoDB and
Iceberg examples are applied by the provider's acceptance suite against a real
data-plane; the others cover a representative selection. SaaS sources (Zendesk,
Shopify, Pipedrive, Salesforce, Google Ads, Facebook Ads, SharePoint) follow the
same token/OAuth pattern as the HubSpot example.

## Example Usage

### Kafka Source

```hcl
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
}
```

### PostgreSQL Source

```hcl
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
}
```

### IBM i Source

```hcl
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
    whitelist        = "MYLIB.ORDERS,MYLIB.CUSTOMERS"
    incremental_load = true
  }

  sensitive_configuration = {
    password = var.ibmi_password
  }

  desired_state = "running"
  state_timeout = "10m"
}
```

### MongoDB Source

```hcl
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
```

### Oracle Source

```hcl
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
    password = var.oracle_password
  }
}
```

### SQL Server Source

```hcl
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
```

### MySQL Source

```hcl
resource "popsink_connector" "mysql_source" {
  name           = "mysql-source"
  connector_type = "MYSQL_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host      = "mysql.example.com"
    port      = 3306
    database  = "production"
    user      = "replication_user"
    whitelist = "production.orders,production.customers"
    init_load = true
  }

  sensitive_configuration = {
    password = var.mysql_password
  }
}
```

### HubSpot Source (SaaS / token-based)

```hcl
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
```

### Oracle Target

```hcl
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
```

### Kafka Target

```hcl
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
```

### Iceberg Target (Snowflake Open Catalog, ADLS)

```hcl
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
```

### Snowflake Target

```hcl
resource "popsink_connector" "snowflake_target" {
  name           = "snowflake-target"
  connector_type = "SNOWFLAKE_TARGET"
  team_id        = popsink_team.example.id

  configuration = {}
}
```

### PostgreSQL Target

```hcl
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
```

### Unity Catalog Target

```hcl
resource "popsink_connector" "unity_catalog_target" {
  name           = "unity-catalog-target"
  connector_type = "UNITY_CATALOG_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    auth_method          = "spn"
    storage_account_name = "mydatalake"
    container_name       = "delta"
    workspace_url        = "https://adb-1234567890.0.azuredatabricks.net"
    catalog_name         = "main"
    schema_name          = "cdc"
  }

  sensitive_configuration = {
    tenant_id                = var.azure_tenant_id
    client_id                = var.azure_client_id
    client_secret            = var.azure_client_secret
    databricks_client_id     = var.databricks_client_id
    databricks_client_secret = var.databricks_client_secret
  }
}
```

### Elasticsearch Target

```hcl
resource "popsink_connector" "elasticsearch_target" {
  name           = "elasticsearch-target"
  connector_type = "ELASTICSEARCH_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    url         = "https://es.example.com:9243"
    auth_method = "api_key"
    verify_ssl  = true
  }

  sensitive_configuration = {
    api_key = var.elasticsearch_api_key
  }
}
```

### BigQuery Target

```hcl
resource "popsink_connector" "bigquery_target" {
  name           = "bigquery-target"
  connector_type = "BIGQUERY_TARGET"
  team_id        = popsink_team.example.id

  configuration = {
    project = "my-gcp-project"
    dataset = "cdc"
  }

  sensitive_configuration = {
    service_account = var.gcp_service_account_json
  }
}
```

### Webhook Target

```hcl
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
```

## Argument Reference

- `name` (Required) - The name of the connector. Must only contain alphanumeric characters, hyphens, and underscores.
- `connector_type` (Required) - The type of connector. See [Supported connector types](#supported-connector-types) for the full list of accepted values.
- `configuration` (Optional) - The connector configuration, as an object whose keys are the data-plane's configuration fields for `connector_type` (numbers, booleans, lists and nested objects as the field expects them). Not sensitive, so `terraform plan` shows which field changes. Exactly one of `configuration` and `json_configuration` must be set.
- `sensitive_configuration` (Optional, Sensitive) - A map of secret configuration fields (passwords, client secrets, access keys), merged into `configuration` at its top level before the connector is sent to the data-plane. Redacted from `terraform plan` output and logs. A key may not be set in both. Cannot be combined with `json_configuration`. See [Handling secrets](#handling-secrets).
- `json_configuration` (Optional, Sensitive, **Deprecated**) - The connector configuration as a JSON string, sensitive as a whole. Use `configuration` and `sensitive_configuration` instead; see [Migrating from `json_configuration`](#migrating-from-json_configuration).
- `team_id` (Required) - The ID of the team that owns this connector.
- `desired_state` (Optional) - Desired lifecycle state of the connector worker: `running` or `stopped`. When set, the provider starts/stops the worker and waits for the status to converge. Omit to leave the worker in whatever state the API defaults to. Only applies to connector types with a controllable worker (e.g. Kafka sources configured for retention). See [Lifecycle control](#lifecycle-control-desired_state).
- `state_timeout` (Optional) - Maximum time to wait for the worker to reach `desired_state`, as a Go duration (e.g. `"5m"`, `"90s"`). Defaults to `"5m"`.
- `validate_credentials` (Optional) - When `true`, validate the connector's credentials before create/update. Defaults to `false`. See [Pre-apply credential validation](#pre-apply-credential-validation).

## Attribute Reference

- `id` - The unique identifier of the connector.
- `items_count` - The number of items associated with this connector.
- `status` - The current status of the connector.

## Handling secrets

A connector's configuration typically carries credentials — database passwords,
SASL secrets, API keys. This section describes how those credentials are
protected and the recommended way to supply them.

### Sensitive marking

`configuration` is not sensitive, so the plan shows which field changes. Put
credentials in `sensitive_configuration`: that attribute is marked `Sensitive`,
so its values are **redacted from `terraform plan` output and CI logs**, and the
provider merges them into the configuration it sends. Terraform still records
both in state, so protect your state backend accordingly (encryption at rest,
restricted access).

### Recommended: pass credentials through sensitive variables

Never hard-code secrets in `.tf` files. Declare them as sensitive input variables
and reference them from `sensitive_configuration`:

```hcl
variable "postgres_password" {
  type      = string
  sensitive = true
}

resource "popsink_connector" "postgres_source" {
  name           = "postgres-source"
  connector_type = "POSTGRES_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host     = "postgres.example.com"
    port     = "5432"
    database = "production"
    user     = "replication_user"
  }

  sensitive_configuration = {
    password = var.postgres_password
  }
}
```

Supply the value via `TF_VAR_postgres_password`, a `*.auto.tfvars` file kept out of
version control, or your CI secret store.

### Preferred: `valueFrom` secret references (credentials never enter state)

The Popsink data-plane supports referencing credentials from a Kubernetes Secret
instead of embedding the literal value. When a configuration field uses a
`valueFrom` reference, the credential value never reaches Terraform — it is
resolved by the data-plane at worker launch — so it is never written to plan
output *or* state:

```hcl
configuration = {
  host     = "postgres.example.com"
  user     = "replication_user"
  password = { valueFrom = { secretName = "pg-creds", key = "password" } }
}
```

A `valueFrom` reference is not secret, so it belongs in `configuration`.
Use `valueFrom` wherever your deployment provisions secrets out of band; fall back
to inline sensitive variables only when no suitable Secret exists.

### Read-back behavior and drift

`GET /connectors/{id}` **redacts inline credentials** in its response: each
sensitive value is replaced by the fixed sentinel `"<redacted>"`, and the API
exposes a stable `config_hash` computed over the original (unredacted)
configuration for drift detection. Because the server never returns the real
credential, the provider keeps the `configuration`, `sensitive_configuration`
and `json_configuration` values from your configuration in state rather than
overwriting them with the redacted read-back —
this avoids a perpetual credential diff. A consequence is that **drift in
credential fields performed outside Terraform is not detected by value
comparison**; `config_hash`-based drift detection is tracked as a follow-up.

### Write-only attributes — evaluated, not adopted (yet)

Terraform 1.11+ / plugin-framework ≥1.15 support
[write-only arguments](https://developer.hashicorp.com/terraform/plugin/framework/resources/write-only-arguments),
which are never persisted to state. We evaluated exposing a
`json_configuration_wo` variant and decided **not** to adopt it in this release:

- The recommended `valueFrom` pattern already keeps credentials out of state
  entirely, which is a stronger guarantee than write-only (the value never even
  reaches the provider).
- A write-only config would force pairing with a server-provided drift signal
  (`config_hash`) to remain usable, which is a larger change tracked separately.

This decision will be revisited alongside `config_hash`-based drift detection.

## Lifecycle control (`desired_state`)

Connector workers have their own lifecycle (start/stop). By default a connector
created through Terraform is left in whatever state the API assigns it. Set
`desired_state` to manage it declaratively:

```hcl
resource "popsink_connector" "kafka_source" {
  name           = "kafka-source"
  connector_type = "KAFKA_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    bootstrap_servers = "kafka.example.com:9092"
    topic             = "orders"
  }

  desired_state = "running"
  state_timeout = "10m"
}
```

Behavior:

- On create and update, if the worker is not already in `desired_state`, the
  provider calls the start/stop endpoint and **polls `GET /connectors/{id}`
  until the status converges** (`live` for `running`, `paused` for `stopped`),
  or `state_timeout` elapses (which fails the apply).
- It is a **no-op when the worker already matches** the desired state.
- Starting a worker that ends in `error` completes the apply with a warning
  (the start was issued but the worker did not become healthy) — inspect the
  worker logs.
- On read, `desired_state` is refreshed from the observed worker status, so a
  worker stopped out-of-band shows a diff on the next plan and is restarted.

The same start/stop + convergence pattern applies to
[subscriptions](subscription.md) via their own `desired_state`.

## Pre-apply credential validation

By default a connector is created first and any credential/connectivity problem
surfaces asynchronously at runtime (the worker fails). Set
`validate_credentials = true` to fail fast at apply time instead:

```hcl
resource "popsink_connector" "pg" {
  name           = "pg-source"
  connector_type = "POSTGRES_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host = "postgres.example.com"
    user = "replication_user"
  }

  sensitive_configuration = {
    password = var.postgres_password
  }

  validate_credentials = true
}
```

Behavior:

- Before `POST /connectors/` (and before an update when the configuration
  changes), the provider calls the data-plane's per-type check-credentials
  endpoint (`POST /{connector-type}/check-credentials`) with the configuration.
- If validation fails, the apply is **aborted with the API's error message** and
  no connector is created/changed. A field the endpoint refuses is named, as in
  [Configuration errors](#configuration-errors).
- If the connector type has no validation endpoint (e.g. `KAFKA_TARGET`,
  `DATAGEN_SOURCE`), the apply fails with a clear message asking you to set
  `validate_credentials = false` for that connector.

The default is `false` because validation requires the data-plane to reach the
source/target system at apply time, which is not always possible from CI.

## Configuration errors

When the data-plane refuses a connector (HTTP 422), the provider reports an
error on the attribute that carries the configuration, naming the refused field:

```text
Error: Invalid Connector Configuration Field "storage_type"

  with popsink_connector.iceberg_target,
  on main.tf line 14, in resource "popsink_connector" "iceberg_target":
  14:   configuration = {

The data-plane refused storage_type: Input should be 's3', 'adls' or 'gcs'
```

A refused secret is reported on its key of `sensitive_configuration`. Rules
that span several fields (for example "a rest catalog needs:
oauth2_client_secret") are reported on `configuration` with the data-plane's
message, which names the fields involved.

The data-plane checks field by field on the per-type `check-credentials`
endpoint; on create it applies only some of those checks. Set
`validate_credentials = true` to have every field checked before the connector
is created. A field the data-plane does not know (a typo in a key) is not
refused: plan-time validation against the data-plane's schema is a follow-up.

## Migrating from `json_configuration`

Replace `json_configuration = jsonencode({ ... })` with
`configuration = { ... }`, and move the secret keys to
`sensitive_configuration`:

```hcl
# Before
json_configuration = jsonencode({
  host     = "postgres.example.com"
  user     = "replication_user"
  password = var.postgres_password
})

# After
configuration = {
  host = "postgres.example.com"
  user = "replication_user"
}

sensitive_configuration = {
  password = var.postgres_password
}
```

The next apply sends the same configuration to the data-plane once (an
in-place update) and records the new attributes in state.

## Import

Connectors can be imported using their ID:

```bash
terraform import popsink_connector.example <connector-id>
```
