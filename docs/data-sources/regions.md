---
page_title: "popsink_regions Data Source - Popsink"
subcategory: ""
description: |-
  Lists the regions Popsink hosts deployments in.
---

# popsink_regions (Data Source)

Lists the regions Popsink hosts deployments in, from the control plane. It needs
an organization API key created with the organization role `admin`, and no
`base_url`; see
[Managing the organization](../index.md#managing-the-organization).

A self-hosted deployment has no region: `popsink_deployment` does not need this
data source.

## Example Usage

```hcl
data "popsink_regions" "all" {}

output "open_regions" {
  value = [for r in data.popsink_regions.all.regions : r.code if r.active]
}
```

## Attribute Reference

- `regions` - The SaaS regions, closed ones included. Each has:
  - `code` - The region's code.
  - `name` - The region's display name.
  - `location` - Where the region is.
  - `cloud` - The cloud provider the region runs on; empty when not published.
  - `country` - The region's ISO 3166-1 alpha-2 country code; empty when not published.
  - `active` - Whether the region takes new deployments.
