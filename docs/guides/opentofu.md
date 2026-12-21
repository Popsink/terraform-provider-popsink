---
page_title: "Using OpenTofu"
subcategory: "Guides"
description: |-
  What differs when the Popsink provider runs under OpenTofu.
---

# Using OpenTofu

The provider works with OpenTofu, and its acceptance tests run on the latest
OpenTofu as well as the latest Terraform. Configurations are the same, with
these differences:

| Feature | Terraform | OpenTofu |
|---------|-----------|----------|
| [`popsink_backfill`](../actions/backfill.md) action | 1.14 or later | Not available: use the [`popsink_backfill_run`](../resources/backfill_run.md) resource, which starts a backfill each time its `trigger` changes |
| Write-only [`sensitive_configuration_wo`](../resources/connector.md#write-only-sensitive_configuration_wo) | 1.11 or later | 1.11 or later |
| [`secret_refs`](../resources/connector.md#kubernetes-secret-reference-secret_refs) | Any version | Any version |

On an OpenTofu without write-only attributes, use `secret_refs` to keep secrets
out of the state, or OpenTofu's state encryption.

Without access to a registry, install the provider from the `opentofu` bundle of
a release: see
[Installing without Internet access](air-gapped-install.md).
