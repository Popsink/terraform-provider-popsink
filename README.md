# Terraform Provider for Popsink

[![Build Status](https://github.com/Popsink/popsink-terraform-provider/workflows/test/badge.svg)](https://github.com/Popsink/popsink-terraform-provider/actions)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Popsink/popsink-terraform-provider)](https://golang.org/)

The Popsink Terraform Provider allows you to manage Popsink teams and connectors (source and target) using Infrastructure as Code.

## Requirements

- [Terraform](https://www.terraform.io/downloads.html) >= 1.0
- [Go](https://golang.org/doc/install) >= 1.25

## Using the Provider

### Installation

Add the provider to your Terraform configuration:

```hcl
terraform {
  required_providers {
    popsink = {
      source  = "popsink/popsink"
      version = "~> 0.2"
    }
  }
}

provider "popsink" {
  # Configuration is read from environment variables:
  # POPSINK_BASE_URL, POPSINK_API_KEY (or POPSINK_TOKEN for a standalone
  # data-plane), POPSINK_INSECURE
}
```

### Quick Example

```hcl
resource "popsink_team" "example" {
  name        = "data-engineering"
  description = "Data engineering team"
}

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

## Documentation

- **Resources**: See [docs/resources/](./docs/resources/) for detailed documentation on each resource
  - [popsink_deployment](./docs/resources/deployment.md) - Self-hosted deployments, on the control plane
  - [popsink_environment](./docs/resources/environment.md) - Environments, on the control plane
  - [popsink_user](./docs/resources/user.md) and [popsink_user_access](./docs/resources/user_access.md) - Users and their role on each environment
  - [popsink_api_key](./docs/resources/api_key.md) - Organization API keys
  - [popsink_env](./docs/resources/env.md) - Environments (the foundational namespace)
  - [popsink_team](./docs/resources/team.md) - Teams
  - [popsink_team_member](./docs/resources/team_member.md) - Team membership
  - [popsink_connector](./docs/resources/connector.md) - Source and target connectors (7 types supported)
  - [popsink_subscription](./docs/resources/subscription.md) - Source-table-to-target subscriptions, with mapper and Iceberg options
  - [popsink_datamodel](./docs/resources/datamodel.md) - Adopt and manage a derived datamodel's lifecycle
  - [popsink_backfill_run](./docs/resources/backfill_run.md) - Load a table's existing rows, for Terraform before 1.14 and OpenTofu
- **Actions** (Terraform >= 1.14): [popsink_backfill](./docs/actions/backfill.md) - Load a table's existing rows
- **Data sources**: See [docs/data-sources/](./docs/data-sources/) for looking up existing resources by name
  - `popsink_env`, `popsink_team`, `popsink_connector`, `popsink_datamodel`, `popsink_pipeline`, `popsink_environment`, `popsink_regions`

- **Guides**: [Getting started: a self-hosted data-plane on AKS](./docs/guides/self-hosted-aks.md), with its complete configuration in [examples/self-hosted-aks/](./examples/self-hosted-aks/); [Adopting objects created in the UI](./docs/guides/adopting-existing-objects.md); [Installing without Internet access](./docs/guides/air-gapped-install.md); [Using OpenTofu](./docs/guides/opentofu.md)
- **Examples**: See [examples/](./examples/) for complete working configurations (environments + teams + connectors + subscriptions)

## Development

```bash
make build     # Build the provider (runs lint first)
make test      # Run unit tests
make testacc   # Run acceptance tests
make install   # Install locally for testing
make fmt       # Format code
make lint      # Run linter
make clean     # Clean build artifacts
```

### Testing locally with `terraform apply`

1. Build and install the provider:

```bash
make install
```

2. Set environment variables and run:

```bash
export POPSINK_BASE_URL="https://data-plane.ppsk.localhost/api"
export POPSINK_API_KEY="your-organization-api-key"  # or POPSINK_TOKEN for a standalone data-plane
export POPSINK_INSECURE="true"  # for self-signed certificates

cd examples/
terraform init
terraform plan
terraform apply
```
