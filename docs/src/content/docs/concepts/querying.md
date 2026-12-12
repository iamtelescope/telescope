---
title: Querying Data
description: Learn about Telescope's secure and user-friendly approach to data querying using FlyQL abstraction layer.
---

## Introduction

Telescope’s approach to data querying is designed to be both **user-friendly** and **secure**, while remaining **flexible** across various sources. By leveraging [**FlyQL**](https://github.com/iamtelescope/flyql) as an abstraction layer, Telescope decouples the query language from any specific source - a database such as ClickHouse or StarRocks, or the log API of Docker or Kubernetes. This means users can work with a consistent querying interface regardless of where the data is stored, without the complexity and risks associated with raw SQL or API queries for different sources.

Telescope reads from ClickHouse, StarRocks, Docker and Kubernetes. FlyQL is the one query layer over all of them, so the same filter works whatever the source is, in the same secure, controlled environment.

For most users, writing SQL queries is unnecessary overhead - it's both time-consuming and complex. Instead, Telescope **separates column selection from query filtering**, allowing users to build queries by choosing from **explicitly allowed columns** and applying filters in a structured manner. This design enhances transparency and security in several ways:

- **Column Selector:** Ensures that users see only permitted columns, preventing the accidental exposure of sensitive data.
- **No Direct SQL Access:** Mitigates risks such as SQL injection, unauthorized network requests, or improper file system access.

Additionally, for advanced users, **custom SQL `WHERE` conditions** are supported on ClickHouse and StarRocks sources. Users with the `raw_query` permission on the source can extend the `WHERE` clause with a SQL expression in the dialect of the database. Telescope does not parse this expression, so give the permission only to people trusted with the database - see [Raw queries](/concepts/source#raw-queries).

With FlyQL, Telescope keeps the querying process simple and the same for every kind of source, in a secure and controlled environment.
