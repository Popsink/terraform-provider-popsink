# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-22

### Added

- `popsink_deployment`: register a self-hosted deployment on the control plane
  and export what its Helm chart needs (`id`, `url`, `deployment_token`).
  `deletion_protection` is on by default. SaaS deployments are not supported yet.
- Data source `popsink_regions`: the regions Popsink hosts deployments in.
- `popsink_environment`, resource and data source: the environments of a
  deployment, on the control plane. `deletion_protection` is on by default.
- `popsink_user` and `popsink_user_access`: invite someone to the organization
  and give them a role on an environment. Both wait, without an error, for
  someone who has not joined yet.
- `popsink_api_key`: an organization API key and the environments it reaches.
  Replacing the resource rotates the key.
- All of them need an organization API key created with the organization role
  `admin`, and a control plane that accepts it. Such a key neither makes nor
  removes an organization admin.

### Changed

- `base_url` is no longer required with `api_key` when a configuration only
  manages control-plane objects. Any other object reports it as missing.
- `control_plane_url` is now used, by the objects that live on the control
  plane only.

### Fixed

- The README and the examples asked for version `~> 1.0`, which does not exist:
  `terraform init` failed on a copy of them.

## [0.1.0] - 2026-12-22

### Added

- `popsink_connector`: `terraform plan` checks a new or changed configuration
  against the schema the data-plane publishes for the connector type: missing
  required fields (including those another field makes required, such as
  `catalog_uri` of an Iceberg `rest` catalog), values outside the accepted ones,
  wrong types. Nothing is checked on a data-plane without that schema.
- Provider `ca_certificate` (env `POPSINK_CA_CERTIFICATE`): PEM-encoded CA
  certificates trusted, in addition to the system's roots, when verifying the
  data-plane's certificate; for an ingress behind a private CA, instead of
  `insecure`. A value with no certificate is refused at configuration.
- Guide: getting started with a self-hosted data-plane on AKS
  (`docs/guides/self-hosted-aks.md`), with a complete configuration in
  `examples/self-hosted-aks/`: API key, `base_url`, credentials from Azure Key
  Vault through External Secrets (`secret_refs`) or write-only, IBM i and
  MongoDB into Iceberg on Snowflake Open Catalog and ADLS, start/stop, what
  `terraform destroy` keeps, and troubleshooting.
- Provider `api_key` (env `POPSINK_API_KEY`): authenticate with a control-plane
  organization API key. The provider exchanges it for a short-lived data-plane
  token, renews the token before it expires and after a 401, and reports a 403
  as a missing role on the environment.
- API errors now name the request (method and path) next to the status and
  the response body, e.g. `API request POST /api/teams/ failed with status 422`.
- Provider `control_plane_url` (env `POPSINK_CONTROL_PLANE_URL`), reserved for
  control-plane resources; defaults to the SaaS control plane.
- `configuration` and `sensitive_configuration` on `popsink_connector`: the
  configuration as an HCL object, so the plan shows which field changes, with
  secrets in a sensitive map merged in at the top level. Examples for IBM i,
  MongoDB and Iceberg (REST catalog such as Snowflake Open Catalog, static ADLS
  service-principal storage), applied by the acceptance suite.
- Connector secrets without state: `sensitive_configuration_wo` (write-only,
  Terraform 1.11+, rotated by bumping `sensitive_configuration_wo_version`) and
  `secret_refs` (Kubernetes Secret references sent as `valueFrom`, so no secret
  goes through Terraform), beside `sensitive_configuration`. Examples for each.
- A configuration the data-plane refuses (HTTP 422) is reported on the
  configuration attribute, naming the refused field, on create, update and
  `validate_credentials`.
- `popsink_datamodel` data source: the datamodel a source connector derived
  for a table or MongoDB collection, by `source_connector_id`, `table` and
  optional `schema`, to give a subscription its `datamodel_id`.
- `mapper` blocks on `popsink_subscription`: one per destination column, with
  its source `path`, `static` value or `concatenate`d parts and its
  transformation (`cast`, `hash_method`, `encrypt_method`). A mapper changed
  outside Terraform shows in the plan.
- `iceberg` on `popsink_subscription`: metadata columns, format version,
  partition spec and table properties of an Iceberg target's table.
- `popsink_backfill` action (Terraform 1.14 or later): load the rows a source
  table already holds into its destination, from an `action_trigger` or with
  `terraform apply -invoke`. It waits for the end of the load, and fails with
  the data-plane's reason when the backfill is refused or fails.
- `popsink_backfill_run` resource: the same backfill for older Terraform and
  OpenTofu, started once per value of `trigger`.
- Drift detection on `popsink_connector`: a configuration field changed outside
  Terraform shows in the plan, and the apply reverts it. Secrets, the
  data-plane's own defaults and keys, and tables added to the source are not
  drift.
- Mirror bundles attached to each release, for Terraform and OpenTofu, and a
  guide to install the provider without Internet access and check its signature
  offline.
- OpenTofu: the acceptance suite runs on its latest release too, and a guide
  lists what differs from Terraform.
- `auto_add_tables` on `popsink_connector`, for MySQL and MongoDB sources:
  capture every eligible table, then each new one, and subscribe it to the
  targets named. The tables the data-plane adds are not drift.
- Import by name on every resource (`<environment>/<name>`), beside the id; a
  name several objects share is refused with their ids.
- Configuration generation (`terraform plan -generate-config-out`): an imported
  connector, subscription or environment reads every option back, Kubernetes
  Secret references as `secret_refs`, and applies without any change. Guide:
  adopting objects created in the UI.
- Examples and an acceptance test subscribing three IBM i tables and two
  MongoDB collections to one Iceberg target.

### Changed

- **Breaking:** `token` is no longer required. Set exactly one of `api_key` and
  `token`; a configuration with both is refused. `token` is now meant for a
  standalone data-plane with no control plane.
- `connector_type` now accepts all data-plane connector types (45) instead of 28,
  `MONGO_SOURCE` among them.
- `smt_config` on `popsink_subscription` is now the raw-JSON escape hatch for
  the mapper: a list of mapper columns (`key`, `path`, ...), compared with what
  the data-plane stores. It conflicts with `mapper` blocks.
- `target_table_name` on `popsink_subscription` left unset is named by the
  data-plane after the source table, instead of being sent empty.
- `popsink_subscription` no longer calls start or pause when the subscription
  is already in its `desired_state`, and sends `error_table_target_id` and
  `iceberg` in one update after the create: each call restarts a running target.

### Fixed

- The provider now reaches the data-plane through the proxy in `HTTPS_PROXY`
  (or `HTTP_PROXY`), except for the hosts in `NO_PROXY`; it used to connect
  directly whatever those variables said.
- A `target_table_name`, `error_table_name` or `error_table_target_id` the
  data-plane rewrites is reported naming both spellings, instead of
  "Provider produced inconsistent result after apply".
- Starting or pausing a `popsink_subscription` no longer fails with an
  inconsistent `status`.
- A `popsink_subscription` whose follow-up update fails after its creation is
  kept in state (tainted) instead of being left behind on the data-plane.
- Changing `desired_state` on an existing `popsink_connector` no longer fails
  with "Provider produced inconsistent result after apply": `status` and
  `items_count` are now unknown in the plan of an update.
- A `popsink_connector` whose start or stop fails right after its creation is
  kept in state (tainted) instead of being left behind on the data-plane, and an
  unreadable `state_timeout` is refused before the connector is created.

### Removed

- **Breaking:** `backfill` on `popsink_subscription`, which the data-plane
  ignores. Remove it from the configuration, and use the `popsink_backfill`
  action or the `popsink_backfill_run` resource.

### Deprecated

- `json_configuration` on `popsink_connector`: use `configuration` and
  `sensitive_configuration`. It keeps working; exactly one of `configuration`
  and `json_configuration` may be set.

## [0.0.2] - 2026-12-20

### Added

- `popsink_env` resource — manage environments (the foundational namespace).
- `popsink_subscription` resource — datamodel-to-target subscriptions with
  `desired_state` (running/paused) lifecycle control.
- `popsink_team_member` resource — declarative team membership.
- `popsink_datamodel` resource — adopt an existing (derived) datamodel and
  manage its `desired_state` (running/stopped) lifecycle.
- `desired_state` lifecycle control on `popsink_connector` (start/stop with
  convergence polling and a configurable `state_timeout`).
- Optional `validate_credentials` on `popsink_connector` — pre-apply credential
  validation via the data-plane per-type check-credentials endpoints.
- Data sources `popsink_env`, `popsink_team`, `popsink_connector` and
  `popsink_pipeline` for looking up existing resources by name.
- `terraform-registry-manifest.json` and release wiring for Terraform Registry
  publishing.
- Acceptance test suite (`TestAcc*`, gated on `TF_ACC=1`) exercising resources
  and data sources against a real data-plane, with contributor docs.

### Changed

- `connector_type` now accepts all data-plane connector types (28) instead of 7.
- `json_configuration` on `popsink_connector` is marked sensitive so credentials
  are redacted from plan output and logs.

### Security

- Bumped `google.golang.org/grpc` to v1.79.3 and `golang.org/x/net` to v0.55.0
  to patch CVE-2026-33186 and CVE-2026-25680.
