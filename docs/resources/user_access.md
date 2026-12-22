---
page_title: "popsink_user_access Resource - Popsink"
subcategory: ""
description: |-
  Gives a member of the organization a role on an environment.
---

# popsink_user_access (Resource)

Gives a member of the organization a role on an environment.
It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

## Example Usage

```hcl
resource "popsink_user" "alice" {
  organization_id = var.popsink_organization_id
  email           = "alice@example.com"
}

resource "popsink_user_access" "alice" {
  environment_id = popsink_environment.staging.id
  email          = popsink_user.alice.email
  role           = "user"
}
```

## Argument Reference

- `environment_id` (Required) - The ID of the environment. Changing it replaces the access.
- `email` (Required) - The user's email address, in lowercase. Changing it replaces the access.
- `role` (Required) - One of:
  - `admin` - manages the environment's resources and members,
  - `user` - works in the environment,
  - `reader` - sees everything and changes nothing. The control plane refuses it until the data-plane has reported in and supports it.

## Attribute Reference

- `id` - `<environment_id>/<email>`.
- `status` - `active`, or `waiting` until the user joins the organization.
- `user_id` - The user's ID, null while waiting.

## Someone who has not joined yet

A role can only be given to a member. For someone still
[invited](user.md#from-the-invitation-to-the-membership), the apply succeeds with
a warning and the access is `waiting`. Once they have joined, the next plan shows
it as an access to create, and the apply gives it: until that apply, they are in
the organization without that environment. If you invite people often, run
Terraform on a schedule.

The access reaches the data-plane when they next sign in there, or within 10
minutes.

This is the whole of someone's access: it also puts them in the environment's
`default` team. Use [`popsink_team_member`](team_member.md) for the other
teams.

## Import

```hcl
import {
  to = popsink_user_access.alice
  id = "22222222-2222-4222-8222-222222222222/alice@example.com" # <environment_id>/<email>
}
```
