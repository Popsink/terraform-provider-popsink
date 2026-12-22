---
page_title: "popsink_deployment Resource - Popsink"
subcategory: ""
description: |-
  Registers a self-hosted Popsink deployment on the control plane.
---

# popsink_deployment (Resource)

Registers a self-hosted Popsink deployment (a data-plane you install) on the
control plane, and exports what its Helm chart needs. It does not install the
data-plane: your `helm_release` does.

It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

## Example Usage

```hcl
resource "popsink_deployment" "production" {
  organization_id = var.popsink_organization_id
  name            = "production"
  type            = "self_hosted"
  url             = "https://popsink.example.com"
}

resource "kubernetes_secret_v1" "deployment_token" {
  metadata {
    name      = "popsink-deployment-token"
    namespace = "popsink"
  }

  data = {
    "deployment-jwt-token" = popsink_deployment.production.deployment_token
  }
}

resource "helm_release" "data_plane" {
  name       = "popsink"
  namespace  = "popsink"
  repository = "oci://ghcr.io/popsink/charts"
  chart      = "data-plane"
  version    = var.data_plane_chart_version

  values = [
    file("${path.module}/values.yaml"), # database, broker, schema registry…
    yamlencode({
      deploymentMode = "SELF_HOSTED"
      deploymentId   = popsink_deployment.production.id
      ingressUrl     = popsink_deployment.production.url
      deploymentJwtToken = {
        existingSecret = kubernetes_secret_v1.deployment_token.metadata[0].name
      }
    }),
  ]
}
```

Give `url` with its `https://`: the chart's `ingressUrl` takes the same value.

### What runs on the data-plane goes in another configuration

Teams, connectors and subscriptions need a `base_url` that answers when
Terraform plans, and the data-plane does not exist yet at that point. Keep them
in a separate configuration (its own state), applied once the data-plane is up,
with the `api_url` of this one as its `base_url`.

## Argument Reference

- `organization_id` (Required) - The ID of the organization the deployment belongs to, which must be the API key's own. Changing it replaces the deployment.
- `name` (Required) - The deployment name, unique in the organization: 3 to 100 letters, digits, spaces, hyphens and underscores.
- `type` (Required) - The deployment type. Only `self_hosted` is available.
- `url` (Required) - The address the data-plane is served on: https, and no path. Once the data-plane reports in, its own `ingressUrl` decides: the control plane refuses another value here, and a change of `ingressUrl` alone shows as drift. Change it in the chart first, then here.
- `deletion_protection` (Optional) - Refuse to destroy or replace the deployment while `true`. Defaults to `true`.

## Attribute Reference

- `id` - The deployment ID: the chart's `deploymentId`.
- `api_url` - The data-plane's API: the `base_url` of a provider block that manages what runs on it.
- `deployment_token` (Sensitive) - The token that authenticates the data-plane to the control plane: the chart's `deploymentJwtToken`.
- `status` - The status when last read: `offline` until the data-plane reports in, then `live`.

## The deployment token is in the state

The control plane gives the token to an API key once, when it creates the
deployment. The provider keeps it in the state, in clear text, so that later
applies can still pass it to the chart. It does not expire: store the state in an
encrypted backend with restricted access.

## Destroying a deployment

1. Set `deletion_protection = false` and apply.
2. Destroy.

The control plane does not delete the deployment at once: it starts a countdown
(7 days on the Popsink SaaS control plane), during which the deletion can be
cancelled in the console. Until it ends:

- the deployment refuses any change,
- its name and URL stay taken, so creating it again under the same name fails
  with a 409. This also applies to a replacement.

A deployment whose deletion was cancelled can be imported again.

## Import

Import by id:

```hcl
import {
  to = popsink_deployment.production
  id = "22222222-2222-4222-8222-222222222222"
}
```

An imported deployment has a null `deployment_token`, since the API gives it at
creation only. If the chart takes it from this resource, pass it from your
secret store instead. SaaS deployments cannot be imported.
