---
page_title: "popsink_user Resource - Popsink"
subcategory: ""
description: |-
  Manages someone's membership of a Popsink organization, by invitation.
---

# popsink_user (Resource)

Manages someone's membership of a Popsink organization, by invitation.
It needs an organization API key created with the organization role `admin`, and
no `base_url`; see [Managing the organization](../index.md#managing-the-organization).

## Example Usage

```hcl
resource "popsink_user" "alice" {
  organization_id = var.popsink_organization_id
  email           = "alice@example.com"
}
```

## Argument Reference

- `organization_id` (Required) - The ID of the organization, which must be the API key's own. Changing it replaces the user.
- `email` (Required) - The email address to invite, in lowercase. Changing it replaces the user.

## Attribute Reference

- `id` - `<organization_id>/<email>`.
- `status` - `invited` until they join, then `member`.
- `waiting_reason` - Why someone who already had an account did not join at once, null otherwise:
  - `email_unverified` - they have not verified that address on their account,
  - `email_not_primary` - it is not the primary address of their account,
  - `unverifiable` - the control plane could not check.
- `role` - Their role on the organization.
- `user_id` - The user's ID, null until they join.

## From the invitation to the membership

Someone who has a Popsink account with that address verified joins at once.
Anyone else receives an email, and joins when they sign in. Until then the
resource is `invited`: that is a state, not an error, and an apply changes
nothing about it.

An invitation runs out after 7 days. One that ran out, was declined or was
revoked in the console is sent again by the next apply.

## Organization admins stay out of Terraform's reach

An API key invites with the role `user` only, and removes neither an admin nor
the invitation of one: a leaked key can then neither promote anyone nor lock you
out. Make and remove admins in the console. The members a directory (SCIM)
provisions are its own too: removing one answers a 409.

## Import

Import someone already invited, or already a member:

```hcl
import {
  to = popsink_user.alice
  id = "11111111-1111-4111-8111-111111111111/alice@example.com"
}
```
