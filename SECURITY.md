# Security policy

## Report a vulnerability

Use [Report a vulnerability](https://github.com/iamtelescope/telescope/security/advisories/new)
on GitHub. The report stays private between you and the maintainer. Do not open
a public issue for it.

Tell what you did and what you got: the version, the config that matters, the
requests and their answers. A report against an old version is welcome, but it
helps to check the latest release first.

## Supported versions

Only the latest release of 1.x gets security fixes. There are no backports: a
fix comes in a new release, and the way to get it is to upgrade.

## What to expect

Telescope is made in free time, so there is no fixed time to answer. Reports
are read, and real issues are fixed before other work. When a fix is out, a
GitHub security advisory describes it, with credit to you if you want it. Please
keep the issue private until then.

## Not a vulnerability

Some powers are given on purpose, and the
[Security model](https://docs.iamtelescope.net/concepts/security/) describes
them. For example:

- a connection reaches what the server can reach, so whoever may create or edit
  one can send the server to an address of their choice;
- a kubeconfig is full trust: whoever creates or edits a connection in the
  kubeconfig mode acts as the server process;
- `raw_query` and the `settings` of a source run SQL with the rights of the
  connection's database account;
- the error text of ClickHouse and StarRocks reaches the user who sent the
  query.

A way around these limits, or a way to get one of these powers without the
permission it needs, is a vulnerability: please report it.
