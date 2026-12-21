---
name: telescope-rbac
description: Give and take access in Telescope with telescopectl - roles, role bindings, groups, service accounts and their keys.
---

# Access in Telescope

- A **role** is a set of permissions on one kind of object: `telescopectl role list`, `telescopectl role get SLUG --kind source`.
- A **binding** gives a role on an object to a user, a group or a service account: `telescopectl binding list --resource source/NAME`, `telescopectl binding create --resource source/NAME --subject group/NAME --role SLUG`.
- A **group** collects users and service accounts: `telescopectl group member add`, `telescopectl group member list`.
- A **service account** is a robot: `telescopectl serviceaccount create NAME`, then a binding, then a key.

## Keys

`telescopectl serviceaccount token create NAME --name ci --secret-file ./ci.key` writes the key to a new file only its owner can read. Tell the person where the file is; never print or read the key. A key is shown once and cannot be shown again.

## Rules

- Give the narrowest role on the narrowest object that does the job.
- Granting and revoking change who can read logs. Tell the person what you will grant to whom, and wait for their yes.
- `telescopectl user` and invites issue secrets too; the same rules apply.
