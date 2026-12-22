# Contributing

## Development

```bash
make build    # lint + build
make test     # unit tests (excludes acceptance tests)
make testacc  # acceptance tests (requires a live data-plane, sets TF_ACC=1)
make docs     # regenerate docs
```

## Acceptance tests

Acceptance tests (`TestAcc*`) exercise the provider end-to-end against a **real
data-plane**: they create/update/import/destroy actual resources. They are
skipped unless `TF_ACC=1` (set by `make testacc`), so `make test` stays fast and
hermetic.

### Running locally

Point the provider at a data-plane you can safely write to, and at an
environment on it that is dedicated to the tests, then run `make testacc`:

```bash
export POPSINK_BASE_URL="https://data-plane.example.com/api"  # the API is mounted under /api
export POPSINK_API_KEY="…"              # org API key with a role on the test environment
                                        # (or POPSINK_TOKEN="…" for a standalone data-plane)
export POPSINK_TEST_ENV_ID="…"          # the test environment's id
export POPSINK_INSECURE="true"          # only for self-signed certs

make testacc                         # all acceptance tests
make testacc T=TestAccTeamResource   # a single test
```

Every object a test creates is named `tf-acc-<kind>-<random>`, lives in the
test environment, and is destroyed at the end of the test; `CheckDestroy`
fails the test if the data-plane still returns it. A run that crashes or is
cancelled can still leave objects behind: `make sweep` deletes every
connector, team and environment named `tf-acc-*` (and never the test
environment itself).

Some tests need a pre-existing object the API cannot create from Terraform and
are **skipped** unless you provide it:

| Env var | Needed by |
|---------|-----------|
| `POPSINK_TEST_USER_ID` | `TestAccTeamMemberResource` (a user to add to a team) |
| `POPSINK_TEST_DATAMODEL_ID` + `POPSINK_TEST_TARGET_CONNECTOR_ID` | `TestAccSubscriptionResource` |
| `POPSINK_TEST_BACKFILL_SUBSCRIPTION_ID` | `TestAccBackfillIceberg`, `TestAccBackfillIcebergAction` (a running subscription of a small table into an Iceberg target, its source and target connectors live; each run loads the table again) |
| `POPSINK_TEST_SECRET_NAME` + `POPSINK_TEST_SECRET_KEY` | `TestAccConnectorSecretRef` (a key of an existing Kubernetes Secret in the data-plane's worker namespace) |
| `POPSINK_TEST_ORGANIZATION_ID` | `TestAccDeploymentLive`, `TestAccOrganizationLive` (a disposable organization; `POPSINK_API_KEY` must have its organization role `admin`, and `POPSINK_CONTROL_PLANE_URL` names the control plane). Off in CI: the deployment it creates stays listed until its deletion countdown ends |
| `POPSINK_TEST_INVITE_EMAIL` | `TestAccOrganizationLive`, on top of the above: an address with no pending invitation, which receives one |
| `POPSINK_TEST_ENV_CREATE` (any value) | `TestAccEnvResource`. Off in CI: an organization API key gets no role on an environment it creates, so it can neither read nor delete it, and the test would leave one behind per run |

When a call to the API fails, the error names the request and carries the
response body verbatim (`API request POST /api/teams/ failed with status 422:
{...}`), so a failing run shows what the data-plane answered.

### CI

`.github/workflows/acceptance.yml` runs the suite against the **demo
data-plane**, in a test environment dedicated to it, on every pull request
that touches `internal/`, `go.mod` or `go.sum`, on every push to `main`,
nightly, and on demand. Runs are serialized (they share the environment), and
each ends with `make sweep`.

The repository secrets are `POPSINK_BASE_URL`, `POPSINK_API_KEY` (an
organization API key with a role on the test environment) and
`POPSINK_TEST_ENV_ID`, plus the optional ids in the table above. On `main`
(push, nightly, manual run) a missing secret fails the run. A pull request
without them, from a fork or Dependabot, which GitHub gives no secrets, gets a
notice and skips.

## Keeping `connector_type` in sync

The provider validates `connector_type` against an explicit list of accepted
values in `internal/provider/connector_resource.go` (`var connectorTypes`). This
list mirrors the data-plane `ConnectorType` enum
(`data-plane/back/domains/entities/connector_entity.py`).

**Decided drift-prevention strategy** (issue #24):

1. **Hand-maintained list, guarded by a unit test.** When the data-plane adds or
   removes a connector type, update `connectorTypes`. `TestConnectorTypesCoversDataPlaneEnum`
   guards the expected count so an accidental edit is visible in review.
2. **Opt-in drift check against a live data-plane.** Run

   ```bash
   POPSINK_BASE_URL=https://data-plane.example.com/api make check-connector-types
   ```

   It fetches the data-plane OpenAPI spec (`/openapi.json`), extracts the
   `ConnectorType` enum, and diffs it against `connectorTypes`, failing on any
   mismatch. This is intentionally **not** a blocking CI step yet: it needs a
   reachable data-plane and a stable spec.
3. **Long-term fix.** Generate `connectorTypes` from a *versioned, published*
   OpenAPI spec so the list can never drift. This is blocked on
   data-plane#2530 (publish a versioned OpenAPI spec). Once that ships, replace
   the hand-maintained list + opt-in check with generation in CI.

When you add a type, also add a per-type `configuration` example to
`docs/resources/connector.md` and `examples/connectors.tf` where the shape is
non-trivial (SaaS/token sources can share the existing HubSpot example).
