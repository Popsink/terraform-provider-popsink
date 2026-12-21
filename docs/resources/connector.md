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

To follow the database instead of listing its tables, leave out `whitelist` and
set [`auto_add_tables`](#auto-add-new-tables-auto_add_tables).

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
- `sensitive_configuration` (Optional, Sensitive) - A map of secret configuration fields (passwords, client secrets, access keys), merged into `configuration` at its top level before the connector is sent to the data-plane. Redacted from `terraform plan` output and logs, but stored in state. A key may be set in only one of `configuration`, `sensitive_configuration`, `sensitive_configuration_wo` and `secret_refs`. Cannot be combined with `json_configuration`. See [Handling secrets](#handling-secrets).
- `sensitive_configuration_wo` (Optional, Sensitive, Write-only) - Like `sensitive_configuration`, but never stored in the plan or the state. Requires Terraform 1.11 or later and `sensitive_configuration_wo_version`. See [Write-only](#write-only-sensitive_configuration_wo).
- `sensitive_configuration_wo_version` (Optional) - Version of `sensitive_configuration_wo`: increment it to send new write-only values (rotation).
- `secret_refs` (Optional) - A map from configuration field to a Kubernetes Secret key in the worker's namespace, `{ name = "...", key = "..." }`, sent as a `valueFrom` reference. No secret value goes through Terraform. See [Kubernetes Secret reference](#kubernetes-secret-reference-secret_refs).
- `json_configuration` (Optional, Sensitive, **Deprecated**) - The connector configuration as a JSON string, sensitive as a whole. Use `configuration` and `sensitive_configuration` instead; see [Migrating from `json_configuration`](#migrating-from-json_configuration).
- `auto_add_tables` (Optional) - `MYSQL_SOURCE` and `MONGO_SOURCE` only: capture every eligible table, then each new one. See [Auto add new tables](#auto-add-new-tables-auto_add_tables).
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
SASL secrets, API keys. Keep them out of `configuration`, which is not sensitive
(the plan shows its values), and supply each one in one of three ways. All three
add top-level keys to the configuration the data-plane receives, can be combined
in one connector, and a key may be set in only one of them (or in
`configuration`); the plan refuses a key set twice.

| Way | Attribute | In plan output | In state | Terraform |
|-----|-----------|----------------|----------|-----------|
| Sensitive | `sensitive_configuration` | redacted | **yes** | any |
| Write-only | `sensitive_configuration_wo` + `sensitive_configuration_wo_version` | no | no | 1.11+ |
| Kubernetes Secret reference | `secret_refs` | the reference only | the reference only | any |

Whichever you use, the data-plane reads every credential back as `"<redacted>"`.
The provider never writes that read-back into state: it keeps what you
configured, so a secret never shows as [drift](#drift).

### Sensitive: `sensitive_configuration`

The simplest way. Values are **redacted from `terraform plan` output and CI
logs**, but Terraform records them in state, so protect your state backend
(encryption at rest, restricted access). Never hard-code them in `.tf` files:
declare sensitive input variables.

```hcl
variable "ibmi_password" {
  type      = string
  sensitive = true
}

resource "popsink_connector" "ibmi_source" {
  # ...
  sensitive_configuration = {
    password = var.ibmi_password
  }
}
```

Supply the value via `TF_VAR_ibmi_password`, a `*.auto.tfvars` file kept out of
version control, or your CI secret store.

### Write-only: `sensitive_configuration_wo`

With Terraform 1.11 or later,
[write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral/write-only)
are sent to the provider and on to the data-plane, but **never stored in the
plan or the state**. The value can come from an ephemeral variable or an
ephemeral resource (for example a secret manager's).

```hcl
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
```

Since nothing is stored, Terraform cannot see that a write-only value changed.
`sensitive_configuration_wo_version` is the signal: **to rotate, set the new
value and increment the version**; the next apply sends the current values. A
new value with the same version plans nothing (it is still sent the next time
any configuration attribute changes). The version is required with
`sensitive_configuration_wo`.

### Kubernetes Secret reference: `secret_refs`

The Popsink data-plane can read a credential from a Kubernetes Secret in the
connector worker's namespace. Name the Secret and the key for each field:

```hcl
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
```

The provider sends each entry as a `valueFrom` reference
(`{"valueFrom": {"secretName": "ibmi-credentials", "key": "password"}}`). **No
secret value ever goes through Terraform or the Popsink API**: the kubelet
resolves it on the worker pod. This fits a self-hosted deployment whose secrets
live in a vault, kept in sync into the namespace by the Azure Key Vault CSI
driver or External Secrets.

The data-plane only lets a connector reference a Secret labelled for the
connector's team, with both `popsink.io/connector-secret=true` and
`popsink.io/team.<team-id>=true` (one team label per team allowed to use it):

```bash
kubectl label secret ibmi-credentials -n <data-plane namespace> \
  popsink.io/connector-secret=true popsink.io/team.<team-id>=true
```

When the connector is saved, the data-plane checks that the Secret exists in
the worker namespace (the data-plane's own namespace) with those labels, that
the key exists, and that the Secret is not one of the data-plane's own;
otherwise the apply fails naming the reference. The
[AKS getting-started guide](../guides/self-hosted-aks.md) shows a Secret kept in
sync with Azure Key Vault and labelled from Terraform. Changing the Secret's content is not a
Terraform change: restart the connector worker to pick it up.

A `valueFrom` block written directly in `configuration`
(`password = { valueFrom = { secretName = "...", key = "..." } }`) is sent the
same way; `secret_refs` is the shorter form.

### Read-back behavior

`GET /connectors/{id}` **redacts inline credentials** in its response: each
sensitive value is replaced by the fixed sentinel `"<redacted>"` (a `valueFrom`
reference is returned as is). The provider never writes that sentinel into the
state.

## Auto add new tables (`auto_add_tables`)

A MySQL or MongoDB source can follow its database: the data-plane captures every
eligible table (or collection) the patterns keep, looks for new ones at an
interval, and subscribes each to the targets you name.

```hcl
resource "popsink_connector" "shop" {
  name           = "shop"
  connector_type = "MYSQL_SOURCE"
  team_id        = popsink_team.example.id

  configuration = {
    host     = "mysql.example.com"
    port     = 3306
    database = "shop"
    user     = "replication_user"
    # No whitelist: every eligible table the patterns keep.
  }

  sensitive_configuration = {
    password = var.mysql_password
  }

  auto_add_tables = {
    enabled          = true
    include_patterns = ["*"]
    exclude_patterns = ["tmp_*", "_*_gho", "_*_ghc", "_*_del", "_*_new", "_*_old"]
    targets          = [popsink_connector.lake.id]

    subscription_template = {
      target_table_name = "raw_{table}"
      follow_schema     = true
    }
  }
}
```

- `enabled` (Required) - Whether new tables are discovered and added. Switching it on lists the source's tables, so the data-plane must be able to connect to the source. `false` stops discovery; the tables already added stay.
- `include_patterns` (Optional) - Glob patterns (`*`, `?`, `[abc]`, case-sensitive) on the bare table or collection name. Defaults to `["*"]`.
- `exclude_patterns` (Optional) - Glob patterns a table must not match. Defaults to the shadow tables of gh-ost and pt-online-schema-change (`_*_gho`, `_*_ghc`, `_*_del`, `_*_new`, `_*_old`); setting it replaces them.
- `manually_excluded` (Optional) - Tables never added. The data-plane adds a table here when its datamodel is deleted. See below.
- `targets` (Optional) - IDs of the target connectors, of the same team, each added table is subscribed to. Without any, the tables are captured but delivered nowhere.
- `poll_interval_minutes` (Optional) - Minutes between two discoveries, from 1 to 1440. Defaults to 5.
- `subscription_template` (Optional) - What the subscriptions it creates share:
  - `target_table_name` - Destination table; `{table}` stands for the source table's name. Defaults to that name.
  - `smt_config` - Mapper, as a JSON list of mapper columns (`jsonencode([...])`), without encryption key.
  - `error_table_enabled`, `error_table_name` - Error table for the records the target refuses.
  - `apply_mapper`, `follow_schema`, `excluded_columns` - As on a subscription.

What Terraform compares:

- **Added tables are never drift**, and while the option is on the source's
  `whitelist` is not compared at all: leave it out. A `whitelist` you do set
  narrows the first selection (the other tables are recorded in
  `manually_excluded`), and its tables are added back whenever the configuration
  is sent.
- **`manually_excluded` left out is the data-plane's list**: Terraform neither
  shows nor changes it. Once set, Terraform owns it: a table excluded in the UI
  shows in the plan, and the apply takes it off the list, so discovery captures
  it again. Set it to `[]` to clear it.
- The other fields are compared like the configuration. A field you remove goes
  back to its default; removing the block turns the option off.

The subscriptions and datamodels created for the added tables are not in the
Terraform state.

## Drift

A configuration field changed outside Terraform (in the UI, say) shows in the
next plan, and the apply sends your configuration again, which reverts it. This
covers a field you set, one you leave to its default, and an option added or
removed. `name` and `desired_state` are compared too.

The provider records what the data-plane stored when Terraform last wrote the
configuration, as hashes in the resource's private state, and reports only what
moved since. Defaults and keys the data-plane adds itself are therefore not
drift.

Not reported:

- **Secrets**: the keys of `sensitive_configuration`,
  `sensitive_configuration_wo` and `secret_refs`, and any credential the
  data-plane redacts.
- **Tables added** to the source's `whitelist` (or `topic`) outside Terraform:
  the data-plane never drops a table on update, only when its datamodel is
  deleted, so an apply could not undo it. A configured table that was removed is
  reported, and the apply adds it back, unless `auto_add_tables` is on.
- Changes made before the provider recorded anything: after upgrading from a
  version without drift detection, the first refresh takes the data-plane's
  configuration as the reference.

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

## Plan-time validation

When a connector is created or its configuration changes, `terraform plan`
checks the configuration against the schema the data-plane publishes for the
`connector_type` (`GET /connector-types/{type}/schema`), and fails on:

- a required field that is missing, including one another field makes
  required: `catalog_uri` for an Iceberg target whose `catalog_type` is `rest`,
  the credentials an `auth_mode` or a `storage_auth` needs;
- a value outside the ones the field accepts;
- an object or a list where a single value is expected, or text where a whole
  number is.

```text
Error: Invalid Connector Configuration

"catalog_uri" is required for connector type ICEBERG_TARGET when catalog_type is "rest".
```

A value only known at apply counts as set. On an update, a secret left out is
not reported: the data-plane keeps the stored one. Error messages never contain
the value.

Nothing is checked, and the plan goes on, when the data-plane does not publish a
schema: an older version, a type whose configuration is free-form (`DLT_SOURCE`,
`KAFKA_TARGET`, `POPSINK_SOURCE`, `DATAGEN_SOURCE`, `HUBSPOT_TARGET`), or a
data-plane that cannot be reached during the plan. The apply then reports what
the data-plane refuses.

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

A refused secret is reported on its key of `sensitive_configuration`,
`sensitive_configuration_wo` or `secret_refs`. Rules
that span several fields (for example "a rest catalog needs:
oauth2_client_secret") are reported on `configuration` with the data-plane's
message, which names the fields involved.

The data-plane checks field by field on the per-type `check-credentials`
endpoint; on create it applies only some of those checks. Set
`validate_credentials = true` to have every field checked before the connector
is created. A field the data-plane does not know (a typo in an optional key) is
not refused.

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

Import by id, or by name:

```hcl
import {
  to = popsink_connector.example
  id = "production/example" # or the id
}
```

A credential typed in the UI is imported as `"<redacted>"` in `configuration`,
which keeps the stored value; a Kubernetes Secret reference is imported as
`secret_refs`.

`terraform plan -generate-config-out=generated.tf` then writes the
configuration; see
[Adopting objects created in the UI](../guides/adopting-existing-objects.md).
