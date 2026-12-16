---
title: SQLite
description: Connect to data in SQLite
sidebar_label: SQLite
sidebar_position: 80
---

<!-- WARNING: There are links to this page in source code. If you move it, find and replace the links and consider adding a redirect in docusaurus.config.js. -->

## Overview

[SQLite](https://www.sqlite.org/about.html) is a lightweight, self-contained SQL database engine renowned for its reliability, speed, and full-featured, serverless architecture. SQLite is primarily known as an in-process database and is widely used in embedded systems, mobile applications, and various small-to-medium-sized applications due to its simplicity, zero-configuration, and single-file database format. SQLite supports standard SQL syntax and includes features such as transactions and atomic commit and rollback, making it a practical choice for applications requiring a compact, efficient data management system. Rill supports connecting to and reading from a SQLite database as a source through the [DuckDB SQLite extension](https://duckdb.org/docs/extensions/sqlite.html).

## Connect to SQLite

SQLite databases are read through DuckDB's [SQLite extension](https://duckdb.org/docs/extensions/sqlite.html) using the `sqlite_scan()` function. No separate connector is needed.

Create a model file (e.g., `models/my_sqlite_data.yaml`):

```yaml
type: model
connector: duckdb
materialize: true

sql: |
  SELECT *
  FROM sqlite_scan('data/mydatabase.db', 'my_table')
```

:::note

Reading SQLite files is only supported in Rill Developer. Rill Cloud does not load DuckDB's SQLite extension, because the extension can read files outside the directories that Rill Cloud lets project SQL access.

:::

## Deploy to Rill Cloud

To deploy a project that uses a SQLite database, export the tables you need to Parquet files in your project's `data` folder, and read those files in your models instead. For example, run this query with the [DuckDB CLI](https://duckdb.org/docs/installation/) from your project directory:

```sql
COPY (SELECT * FROM sqlite_scan('data/mydatabase.db', 'my_table')) TO 'data/my_table.parquet' (FORMAT parquet)
```

Then change the model to read the Parquet file:

```yaml
type: model
connector: duckdb
materialize: true

sql: |
  SELECT *
  FROM read_parquet('data/my_table.parquet')
```
