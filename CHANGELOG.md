# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Provider `api_key` (env `POPSINK_API_KEY`): authenticate with a control-plane
  organization API key. The provider exchanges it for a short-lived data-plane
  token, renews the token before it expires and after a 401, and reports a 403
  as a missing role on the environment.
- API errors now name the request (method and path) next to the status and
  the response body, e.g. `API request POST /api/teams/ failed with status 422`.
- Provider `control_plane_url` (env `POPSINK_CONTROL_PLANE_URL`), reserved for
  control-plane resources; defaults to the SaaS control plane.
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

- **Breaking:** `token` is no longer required. Set exactly one of `api_key` and
  `token`; a configuration with both is refused. `token` is now meant for a
  standalone data-plane with no control plane.
- `connector_type` now accepts all data-plane connector types (28) instead of 7.
- `json_configuration` on `popsink_connector` is marked sensitive so credentials
  are redacted from plan output and logs.

### Security

- Bumped `google.golang.org/grpc` to v1.79.3 and `golang.org/x/net` to v0.55.0
  to patch CVE-2026-33186 and CVE-2026-25680.
