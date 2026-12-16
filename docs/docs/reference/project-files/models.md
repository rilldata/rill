---
note: GENERATED. DO NOT EDIT.
title: Models YAML
sidebar_position: 33
---


This file is used to define YAML models. For more information on our SQL models, see the [SQL models](/developers/build/models/) documentation.
:::tip

Both regular models and source models can use the Model YAML specification described on this page. While [SQL models](/developers/build/models) are perfect for simple transformations, Model YAML files provide advanced capabilities for complex data processing scenarios.

**When to use Model YAML:**
- **Partitions** - Optimize performance with data partitioning strategies
- **Incremental models** - Process only new or changed data efficiently
- **Pre/post execution hooks** - Run custom logic before or after model execution
- **Staging** - Create intermediate tables for complex transformations
- **Output configuration** - Define specific output formats and destinations

Model YAML files give you fine-grained control over how your data is processed and transformed, making them ideal for production workloads and complex analytics pipelines.

:::


## Properties

### `type`

_[string]_ - Refers to the resource type and must be `model` _(required)_

### `refresh`

_[object]_ - Specifies the refresh schedule that Rill should follow to re-ingest and update the underlying model data

  - **`cron`** - _[string]_ - A cron expression that defines the execution schedule

  - **`time_zone`** - _[string]_ - Time zone to interpret the schedule in (e.g., 'UTC', 'America/Los_Angeles').

  - **`disable`** - _[boolean]_ - If true, disables the resource without deleting it.

  - **`ref_update`** - _[boolean]_ - If true, allows the resource to run when a dependency updates.

  - **`run_in_dev`** - _[boolean]_ - If true, allows the schedule to run in development mode.

```yaml
refresh:
    cron: "* * * * *"
```

### `connector`

_[string]_ - Refers to the resource type and is needed when setting an explicit OLAP engine, e.g. `clickhouse`

### `sql`

_[string]_ - Raw SQL query to run against source _(required)_

### `pre_exec`

_[string]_ - SQL queries to run on the output OLAP engine (DuckDB or ClickHouse) before the main query. (optional). Ensure pre_exec queries are idempotent. Use IF NOT EXISTS statements when applicable.

```yaml
pre_exec: ATTACH IF NOT EXISTS 'dbname=postgres host=localhost port=5432 user=postgres password=postgres' AS postgres_db (TYPE POSTGRES)
```

### `post_exec`

_[string]_ - SQL query to run on the output OLAP engine (DuckDB or ClickHouse) after the main query. (optional). Ensure post_exec queries are idempotent. Use IF EXISTS statements when applicable.

```yaml
post_exec: DETACH DATABASE IF EXISTS postgres_db
```

### `create_secrets_from_connectors`

_[string, array]_ - List of connector names for which temporary secrets should be created before executing the SQL. This allows DuckDB-based models to access cloud storage (S3, GCS, Azure) using credentials from named connectors.

```yaml
create_secrets_from_connectors: my_s3_connector
```

```yaml
create_secrets_from_connectors:
    - my_s3_connector
    - my_other_s3_connector
```

### `retry`

_[object]_ - Refers to the retry configuration for the model. (optional)

  - **`attempts`** - _[integer]_ - The number of attempts to retry the model.

  - **`delay`** - _[string]_ - The delay between attempts.

  - **`exponential_backoff`** - _[boolean]_ - Whether to use exponential backoff.

  - **`if_error_matches`** - _[array of string]_ - The error messages to match.

```yaml
retry:
    attempts: 5
    delay: 10s
    exponential_backoff: true
    if_error_matches:
        - ".*OvercommitTracker.*"
        - ".*Bad Gateway.*"
        - ".*Timeout.*"
        - ".*Connection refused.*"
```

### `timeout`

_[string]_ - The maximum time to wait for model ingestion

### `incremental`

_[boolean]_ - whether incremental modeling is required (optional)

### `change_mode`

_[string]_ - Configure how changes to the model specifications are applied (optional). 'reset' will drop and recreate the model automatically, 'manual' will require a manual full or incremental refresh to apply changes, and 'patch' will switch to the new logic without re-processing historical data (only applies for incremental models).

### `state`

_[oneOf]_ - Refers to the explicitly defined state of your model, cannot be used with partitions (optional)

  - **option 1** - _[object]_ - Executes a raw SQL query against the project's data models.

    - **`sql`** - _[string]_ - Raw SQL query to run against existing models in the project. _(required)_

    - **`connector`** - _[string]_ - Specifies the connector to use when running SQL or glob queries.

  - **option 2** - _[object]_ - Executes a SQL query that targets a defined metrics view.

    - **`metrics_sql`** - _[string]_ - SQL query that targets a metrics view in the project _(required)_

  - **option 3** - _[object]_ - Calls a custom API defined in the project to compute data.

    - **`api`** - _[string]_ - Name of a custom API defined in the project. _(required)_

    - **`args`** - _[object]_ - Arguments to pass to the custom API.

  - **option 4** - _[object]_ - Uses a file-matching pattern (glob) to query data from a connector.

    - **`glob`** - _[oneOf]_ - Simple path/glob pattern or path/glob pattern with advanced options. _(required)_

      - **option 1** - _[string]_ - Glob pattern used to match files or directories in the object store.

      - **option 2** - _[object]_ - Configuration for specifying a file path/glob pattern with advanced options.

        - **`connector`** - _[string]_ - Specifies the object store connector to use (e.g. "s3", "gcs"). If not provided, it is inferred from the scheme of the path.

        - **`path`** - _[string]_ - Glob pattern used to match files or directories in the object store. _(required)_

        - **`start`** - _[string]_ - Defines the lower bound (inclusive) for partition filtering. Only partitions with paths greater than or equal to this value are considered.

        - **`end`** - _[string]_ - Defines the upper bound (exclusive) for partition filtering. Only partitions with paths less than this value are considered.

        - **`last`** - _[integer]_ - Limits the result to the last N partitions (the N highest paths in lexicographic order). This hard limit always applies, including on the first run when there is no existing data. Additionally, when previously processed partitions exist, it raises the lower bound to the Nth partition from the end of those successfully processed partitions, forming a rolling window that prevents full re-listings each time.

        - **`partition`** - _[string]_ - Controls how matched files are grouped: - "file" (default) : Each matched path is returned as a row. Use the glob pattern to match files or directories at the level you want (for example, file-level or directory-level). - "directory": groups files by directory, returning one row per directory that directly contains matched files. - "hive": groups files by directory and extracts Hive-style partition values from the path as columns. The "directory" and "hive" modes group matched files, so the glob must match files (e.g. `s3://bucket/year=*/*.parquet`); a glob that matches only directories returns an error.


        - **`rollup_files`** - _[boolean]_ - If true, includes a "files" array listing all files in each partition. Only applicable when using "directory" or "hive" partitioning with a glob that matches files.

        - **`transform_sql`** - _[string]_ - Optional DuckDB SQL query used to transform the results. The resolved data is available as a table referenced using `{{ .table }}`.

  - **option 5** - _[object]_ - Uses the status of a resource as data.

    - **`resource_status`** - _[object]_ - Based on resource status _(required)_

      - **`where_error`** - _[boolean]_ - Indicates whether the condition should trigger when the resource is in an error state.

      - **`where_resource`** - _[array of string]_ - Only include resources matching any of these `kind/name` patterns (e.g. `model/orders`, `model/*`, `*/orders`). Kinds accept shorthands like `metrics_view`; names are case-insensitive; a bare name matches any kind.

  - **option 6** - _[object]_ - Invokes multiple resolvers and returns the union of their results. Each entry in the list is a resolver definition (e.g. sql, glob, metrics_sql, api).

    - **`union`** - _[array of object]_ - List of resolver definitions whose results are combined into a single result set. _(required)_

  - **option 7** - _[object]_ - Uses AI to generate insights and analysis from metrics data. Only available for reports and alerts.

    - **`ai`** - _[object]_ - AI resolver configuration for generating automated insights _(required)_

      - **`prompt`** - _[string]_ - Custom prompt to guide the AI analysis. If not provided, a default analysis prompt is used. Required for alerts, where it is the condition that the analysis checks.

      - **`time_range`** - _[object]_ - Time range for the analysis period. Use either a Rill time expression or fixed start and end timestamps.

        - **`expression`** - _[string]_ - Rill time expression. Note that snapping excludes the period containing the reference point, so '1D as of latest/D' is the day before the latest data; use '1D as of latest/D+1D' for the last day with data.

        - **`start`** - _[string]_ - Start timestamp in ISO 8601 format

        - **`end`** - _[string]_ - End timestamp in ISO 8601 format

      - **`comparison_time_range`** - _[object]_ - Optional comparison time range for period-over-period analysis. Use either a Rill time expression or fixed start and end timestamps.

        - **`expression`** - _[string]_ - Rill time expression for the comparison period (e.g., '1D as of latest/D' when the time range is '1D as of latest/D+1D')

        - **`start`** - _[string]_ - Start timestamp in ISO 8601 format

        - **`end`** - _[string]_ - End timestamp in ISO 8601 format

      - **`time_zone`** - _[string]_ - IANA time zone used to evaluate the time range expressions (e.g., 'America/New_York'). Defaults to UTC.

      - **`explore`** - _[string]_ - Name of the explore dashboard to analyze. If provided, the analysis is limited to the metrics view of this dashboard. Combined with `watermark: inherit` on the report, time range expressions are resolved against the latest data in the metrics view instead of the report's trigger time.

      - **`dimensions`** - _[array of string]_ - List of dimensions to include in the analysis

      - **`measures`** - _[array of string]_ - List of measures to include in the analysis

      - **`where`** - _[object]_ - Optional filter expression to apply to the analysis, in the same format as metrics view query filters

```yaml
state:
    sql: SELECT MAX(date) as max_date
```

### `partitions`

_[oneOf]_ - Refers to how your data is partitioned; cannot be used with state. (optional)

  - **option 1** - _[object]_ - Executes a raw SQL query against the project's data models.

    - **`sql`** - _[string]_ - Raw SQL query to run against existing models in the project. _(required)_

    - **`connector`** - _[string]_ - Specifies the connector to use when running SQL or glob queries.

  - **option 2** - _[object]_ - Executes a SQL query that targets a defined metrics view.

    - **`metrics_sql`** - _[string]_ - SQL query that targets a metrics view in the project _(required)_

  - **option 3** - _[object]_ - Calls a custom API defined in the project to compute data.

    - **`api`** - _[string]_ - Name of a custom API defined in the project. _(required)_

    - **`args`** - _[object]_ - Arguments to pass to the custom API.

  - **option 4** - _[object]_ - Uses a file-matching pattern (glob) to query data from a connector.

    - **`glob`** - _[oneOf]_ - Simple path/glob pattern or path/glob pattern with advanced options. _(required)_

      - **option 1** - _[string]_ - Glob pattern used to match files or directories in the object store.

      - **option 2** - _[object]_ - Configuration for specifying a file path/glob pattern with advanced options.

        - **`connector`** - _[string]_ - Specifies the object store connector to use (e.g. "s3", "gcs"). If not provided, it is inferred from the scheme of the path.

        - **`path`** - _[string]_ - Glob pattern used to match files or directories in the object store. _(required)_

        - **`start`** - _[string]_ - Defines the lower bound (inclusive) for partition filtering. Only partitions with paths greater than or equal to this value are considered.

        - **`end`** - _[string]_ - Defines the upper bound (exclusive) for partition filtering. Only partitions with paths less than this value are considered.

        - **`last`** - _[integer]_ - Limits the result to the last N partitions (the N highest paths in lexicographic order). This hard limit always applies, including on the first run when there is no existing data. Additionally, when previously processed partitions exist, it raises the lower bound to the Nth partition from the end of those successfully processed partitions, forming a rolling window that prevents full re-listings each time.

        - **`partition`** - _[string]_ - Controls how matched files are grouped: - "file" (default) : Each matched path is returned as a row. Use the glob pattern to match files or directories at the level you want (for example, file-level or directory-level). - "directory": groups files by directory, returning one row per directory that directly contains matched files. - "hive": groups files by directory and extracts Hive-style partition values from the path as columns. The "directory" and "hive" modes group matched files, so the glob must match files (e.g. `s3://bucket/year=*/*.parquet`); a glob that matches only directories returns an error.


        - **`rollup_files`** - _[boolean]_ - If true, includes a "files" array listing all files in each partition. Only applicable when using "directory" or "hive" partitioning with a glob that matches files.

        - **`transform_sql`** - _[string]_ - Optional DuckDB SQL query used to transform the results. The resolved data is available as a table referenced using `{{ .table }}`.

  - **option 5** - _[object]_ - Uses the status of a resource as data.

    - **`resource_status`** - _[object]_ - Based on resource status _(required)_

      - **`where_error`** - _[boolean]_ - Indicates whether the condition should trigger when the resource is in an error state.

      - **`where_resource`** - _[array of string]_ - Only include resources matching any of these `kind/name` patterns (e.g. `model/orders`, `model/*`, `*/orders`). Kinds accept shorthands like `metrics_view`; names are case-insensitive; a bare name matches any kind.

  - **option 6** - _[object]_ - Invokes multiple resolvers and returns the union of their results. Each entry in the list is a resolver definition (e.g. sql, glob, metrics_sql, api).

    - **`union`** - _[array of object]_ - List of resolver definitions whose results are combined into a single result set. _(required)_

  - **option 7** - _[object]_ - Uses AI to generate insights and analysis from metrics data. Only available for reports and alerts.

    - **`ai`** - _[object]_ - AI resolver configuration for generating automated insights _(required)_

      - **`prompt`** - _[string]_ - Custom prompt to guide the AI analysis. If not provided, a default analysis prompt is used. Required for alerts, where it is the condition that the analysis checks.

      - **`time_range`** - _[object]_ - Time range for the analysis period. Use either a Rill time expression or fixed start and end timestamps.

        - **`expression`** - _[string]_ - Rill time expression. Note that snapping excludes the period containing the reference point, so '1D as of latest/D' is the day before the latest data; use '1D as of latest/D+1D' for the last day with data.

        - **`start`** - _[string]_ - Start timestamp in ISO 8601 format

        - **`end`** - _[string]_ - End timestamp in ISO 8601 format

      - **`comparison_time_range`** - _[object]_ - Optional comparison time range for period-over-period analysis. Use either a Rill time expression or fixed start and end timestamps.

        - **`expression`** - _[string]_ - Rill time expression for the comparison period (e.g., '1D as of latest/D' when the time range is '1D as of latest/D+1D')

        - **`start`** - _[string]_ - Start timestamp in ISO 8601 format

        - **`end`** - _[string]_ - End timestamp in ISO 8601 format

      - **`time_zone`** - _[string]_ - IANA time zone used to evaluate the time range expressions (e.g., 'America/New_York'). Defaults to UTC.

      - **`explore`** - _[string]_ - Name of the explore dashboard to analyze. If provided, the analysis is limited to the metrics view of this dashboard. Combined with `watermark: inherit` on the report, time range expressions are resolved against the latest data in the metrics view instead of the report's trigger time.

      - **`dimensions`** - _[array of string]_ - List of dimensions to include in the analysis

      - **`measures`** - _[array of string]_ - List of measures to include in the analysis

      - **`where`** - _[object]_ - Optional filter expression to apply to the analysis, in the same format as metrics view query filters

```yaml
partitions:
    glob: gcs://my_bucket/y=*/m=*/d=*/*.parquet
```

```yaml
partitions:
    connector: duckdb
    sql: SELECT range AS num FROM range(0,10)
```

### `tests`

_[array of object]_ - Define data quality tests for the model. Each test must have a `name` and either an `assert` expression or a `sql` query. An `assert` test passes when no rows violate the condition. A `sql` test passes when the query returns zero rows.

  - **`name`** - _[string]_ - A unique name for the test. _(required)_

  - **`assert`** - _[string]_ - A SQL boolean expression applied to each row of the model. The test passes if no rows violate the condition (i.e., all rows satisfy `assert`). Cannot be combined with `sql`.

  - **`sql`** - _[string]_ - A SQL query that returns rows representing test failures. The test passes if the query returns zero rows. Cannot be combined with `assert`.

  - **`connector`** - _[string]_ - The connector to use when executing the test query. Defaults to the model's connector.

```yaml
tests:
    - name: assert_positive_revenue
      assert: revenue >= 0
    - name: no_null_ids
      assert: id IS NOT NULL
```

```yaml
tests:
    - name: row_count_check
      sql: SELECT 'fail' WHERE (SELECT COUNT(*) FROM my_model) = 0
```

### `materialize`

_[boolean]_ - models will be materialized in olap

### `partitions_watermark`

_[string]_ - Refers to a customizable timestamp that can be set to check if an object has been updated (optional).

### `partitions_concurrency`

_[integer]_ - Refers to the number of concurrent partitions that can be read at the same time (optional).

### `stage`

_[object]_ - in the case of staging models, where an input source does not support direct write to the output and a staging table is required

  - **`connector`** - _[string]_ - Refers to the connector type for the staging table _(required)_

  - **`path`** - _[string]_ - Refers to the path to the staging table

```yaml
stage:
    connector: s3
    path: s3://my_bucket/my_staging_table
```

### `output`

_[object]_ - Defines the output properties.

  - **`table`** - _[string]_ - Name of the output table. If not specified, the model name is used.

  - **`materialize`** - _[boolean]_ - Whether to materialize the model as a table or view.

  - **`connector`** - _[string]_ - Refers to the connector type for the output table. Can be `clickhouse` or `duckdb` and their named connectors.

  - **`incremental_strategy`** - _[string]_ - Strategy to use for incremental updates. Can be 'append', 'merge' or 'partition_overwrite'

  - **`unique_key`** - _[array of string]_ - List of columns that uniquely identify a row for merge strategy

  - **`partition_by`** - _[string]_ - Column or expression to partition the table by

  - **`on_schema_change`** - _[string]_ - Controls what happens when an incremental run, such as a new partition, produces columns that do not match the model's existing table. With `fail` (the default), the run fails and reports which columns are new and which are missing. With `ignore`, the existing table keeps the columns it already has, so new columns are discarded and columns missing from the new data are left empty for the incoming rows. With `append_new_columns`, new columns are added to the table and left empty for the rows already in it, while columns missing from the new data are kept and left empty for the incoming rows. Column types of the existing table are always preserved, so DuckDB converts the incoming values to fit and fails the run if a value cannot be converted. Only applies to incremental models using the `merge` or `partition_overwrite` strategy, and only when the output connector is DuckDB.

  - **`pre_exec`** - _[string]_ - SQL query to run on the output OLAP engine (DuckDB or ClickHouse) before the main query. (optional). Ensure pre_exec queries are idempotent. Use IF NOT EXISTS statements when applicable.

```yaml
pre_exec: ATTACH IF NOT EXISTS 'dbname=postgres host=localhost port=5432 user=postgres password=postgres' AS postgres_db (TYPE POSTGRES)
```

  - **`post_exec`** - _[string]_ - SQL query to run on the output OLAP engine (DuckDB or ClickHouse) after the main query. (optional). Ensure post_exec queries are idempotent. Use IF EXISTS statements when applicable.

```yaml
post_exec: DETACH DATABASE IF EXISTS postgres_db
```

  - **`create_secrets_from_connectors`** - _[string, array]_ - List of connector names for which temporary secrets should be created on the output OLAP engine before executing the SQL. Only applies when the output connector is DuckDB. This allows DuckDB-based models to access cloud storage (S3, GCS, Azure) using credentials from named connectors.

```yaml
create_secrets_from_connectors: my_s3_connector
```

```yaml
create_secrets_from_connectors:
    - my_s3_connector
    - my_other_s3_connector
```

  **Additional properties for `output` when `connector` is `clickhouse`**

  - **`type`** - _[string]_ - Type to materialize the model into. Can be 'TABLE', 'VIEW' or 'DICTIONARY'

  - **`columns`** - _[string]_ - Column names and types. Can also include indexes. If unspecified, detected from the query.

  - **`engine_full`** - _[string]_ - Full engine definition in SQL format. Can include partition keys, order, TTL, etc.

  - **`engine`** - _[string]_ - Table engine to use. Default is MergeTree

  - **`order_by`** - _[string]_ - ORDER BY clause.

  - **`partition_by`** - _[string]_ - Partition BY clause.

  - **`primary_key`** - _[string]_ - PRIMARY KEY clause.

  - **`sample_by`** - _[string]_ - SAMPLE BY clause.

  - **`ttl`** - _[string]_ - TTL settings for the table or columns.

  - **`table_settings`** - _[string]_ - Table-specific settings.

  - **`query_settings`** - _[string]_ - Settings used in insert/create table as select queries.

  - **`distributed_settings`** - _[string]_ - Settings for distributed table.

  - **`distributed_sharding_key`** - _[string]_ - Sharding key for distributed table.

  - **`dictionary_source_user`** - _[string]_ - User for accessing the source dictionary table (used if type is DICTIONARY).

  - **`dictionary_source_password`** - _[string]_ - Password for the dictionary source user.

## Common Properties

### `name`

_[string]_ - Name is usually inferred from the filename, but can be specified manually.

### `refs`

_[array of string]_ - List of resource references

### `tags`

_[array of string]_ - Tags for organizing and filtering the resource (e.g. on the project dashboards list).

### `metadata`

_[object]_ - User-defined key-value metadata attached to the resource. Rill does not read or write it; it is exposed as-is on the resource's meta over the API for external tooling. Values are strings, with numbers and booleans coerced. Not supported in rill.yaml defaults.

### `dev`

_[object]_ - Overrides any properties in development environment.

### `prod`

_[object]_ - Overrides any properties in production environment.

## Additional properties for `output` when `connector` is `clickhouse`

### `type`

_[string]_ - Type to materialize the model into. Can be 'TABLE', 'VIEW' or 'DICTIONARY'

### `columns`

_[string]_ - Column names and types. Can also include indexes. If unspecified, detected from the query.

### `engine_full`

_[string]_ - Full engine definition in SQL format. Can include partition keys, order, TTL, etc.

### `engine`

_[string]_ - Table engine to use. Default is MergeTree

### `order_by`

_[string]_ - ORDER BY clause.

### `partition_by`

_[string]_ - Partition BY clause.

### `primary_key`

_[string]_ - PRIMARY KEY clause.

### `sample_by`

_[string]_ - SAMPLE BY clause.

### `ttl`

_[string]_ - TTL settings for the table or columns.

### `table_settings`

_[string]_ - Table-specific settings.

### `query_settings`

_[string]_ - Settings used in insert/create table as select queries.

### `distributed_settings`

_[string]_ - Settings for distributed table.

### `distributed_sharding_key`

_[string]_ - Sharding key for distributed table.

### `dictionary_source_user`

_[string]_ - User for accessing the source dictionary table (used if type is DICTIONARY).

### `dictionary_source_password`

_[string]_ - Password for the dictionary source user.

## Common Properties

### `name`

_[string]_ - Name is usually inferred from the filename, but can be specified manually.

### `refs`

_[array of string]_ - List of resource references

### `tags`

_[array of string]_ - Tags for organizing and filtering the resource (e.g. on the project dashboards list).

### `metadata`

_[object]_ - User-defined key-value metadata attached to the resource. Rill does not read or write it; it is exposed as-is on the resource's meta over the API for external tooling. Values are strings, with numbers and booleans coerced. Not supported in rill.yaml defaults.

### `dev`

_[object]_ - Overrides any properties in development environment.

### `prod`

_[object]_ - Overrides any properties in production environment.

## Additional properties when `connector` is `athena` or [named connector](./connectors#athena) for athena

### `output_location`

_[string]_ - Output location for query results in S3.

### `workgroup`

_[string]_ - AWS Athena workgroup to use for queries.

### `region`

_[string]_ - AWS region to connect to Athena and the output location.

## Additional properties when `connector` is `azure` or [named connector](./connectors#azure) of azure

### `path`

_[string]_ - Path to the source

### `account`

_[string]_ - Account identifier

### `uri`

_[string]_ - Source URI

### `extract`

_[object]_ - Arbitrary key-value pairs for extraction settings

### `glob`

_[object]_ - Settings related to glob file matching.

  - **`max_total_size`** - _[integer]_ - Maximum total size (in bytes) matched by glob

  - **`max_objects_matched`** - _[integer]_ - Maximum number of objects matched by glob

  - **`max_objects_listed`** - _[integer]_ - Maximum number of objects listed in glob

  - **`page_size`** - _[integer]_ - Page size for glob listing

### `batch_size`

_[string]_ - Size of a batch (e.g., '100MB')

## Additional properties when `connector` is `bigquery` or [named connector](./connectors#bigquery) of bigquery

### `project_id`

_[string]_ - ID of the BigQuery project.

## Additional properties when `connector` is `duckdb` or [named connector](./connectors#duckdb) of duckdb

### `path`

_[string]_ - Path to the data source.

### `format`

_[string]_ - Format of the data source (e.g., csv, json, parquet).

## Additional properties when `connector` is `gcs` or [named connector](./connectors#gcs) of gcs

### `path`

_[string]_ - Path to the source

### `uri`

_[string]_ - Source URI

### `extract`

_[object]_ - key-value pairs for extraction settings

### `glob`

_[object]_ - Settings related to glob file matching.

  - **`max_total_size`** - _[integer]_ - Maximum total size (in bytes) matched by glob

  - **`max_objects_matched`** - _[integer]_ - Maximum number of objects matched by glob

  - **`max_objects_listed`** - _[integer]_ - Maximum number of objects listed in glob

  - **`page_size`** - _[integer]_ - Page size for glob listing

### `batch_size`

_[string]_ - Size of a batch (e.g., '100MB')

## Additional properties when `connector` is `local_file` or [named connector](/developers/build/connectors/data-source/local-file) of local_file

### `path`

_[string]_ - Path to the data source.

### `format`

_[string]_ - Format of the data source (e.g., csv, json, parquet).

### `invalidate_on_change`

_[boolean]_ - When true, the model will be invalidated and re-processed if the source file changes.

## Additional properties when `connector` is `redshift` or [named connector](./connectors#redshift) of redshift

### `output_location`

_[string]_ - S3 location where query results are stored.

### `workgroup`

_[string]_ - Redshift Serverless workgroup to use.

### `database`

_[string]_ - Name of the Redshift database.

### `cluster_identifier`

_[string]_ - Identifier of the Redshift cluster.

### `role_arn`

_[string]_ - ARN of the IAM role to assume for Redshift access.

### `region`

_[string]_ - AWS region of the Redshift deployment.

## Additional properties when `connector` is `s3` or [named connector](./connectors#s3) of s3

### `region`

_[string]_ - AWS region

### `endpoint`

_[string]_ - AWS Endpoint

### `path`

_[string]_ - Path to the source

### `uri`

_[string]_ - Source URI

### `extract`

_[object]_ - key-value pairs for extraction settings

### `glob`

_[object]_ - Settings related to glob file matching.

  - **`max_total_size`** - _[integer]_ - Maximum total size (in bytes) matched by glob

  - **`max_objects_matched`** - _[integer]_ - Maximum number of objects matched by glob

  - **`max_objects_listed`** - _[integer]_ - Maximum number of objects listed in glob

  - **`page_size`** - _[integer]_ - Page size for glob listing

### `batch_size`

_[string]_ - Size of a batch (e.g., '100MB')

## Examples

```yaml
### Incremental model 
type: model
incremental: true
connector: bigquery
state:
    sql: SELECT MAX(date) as max_date
sql: "SELECT ... FROM events \n  {{ if incremental }} \n      WHERE event_time > '{{.state.max_date}}' \n  {{end}}\n"
output:
    connector: duckdb
```

```yaml
### Partitioned model 
type: model
partitions:
    glob:
        connector: gcs
        path: gs://rilldata-public/github-analytics/Clickhouse/2025/*/commits_*.parquet
sql: SELECT * FROM read_parquet({{ as_sql_string .partition.uri }})
output:
    connector: duckdb
    incremental_strategy: append
```

```yaml
### Partitioned Incremental model 
type: model
incremental: true
refresh:
    cron: "0 8 * * *"
partitions:
    glob:
        path: gs://rilldata-public/github-analytics/Clickhouse/2025/*/*
        partition: directory
sql: "SELECT * \n  FROM read_parquet({{ as_sql_string (printf \"gs://rilldata-public/%s/commits_*.parquet\" .partition.path) }}) \n  WHERE {{ as_sql_string .partition.path }} IS NOT NULL\n"
output:
    connector: duckdb
    incremental_strategy: append
```

```yaml
### Staging model 
type: model
connector: snowflake
# Use DuckDB to generate a range of days from 1st Jan to today
partitions:
    connector: duckdb
    sql: SELECT range as day FROM range(TIMESTAMPTZ '2024-01-01', now(), INTERVAL 1 DAY)
# Don't reload previously ingested partitions on every refresh
incremental: true
# Query Snowflake for all events belonging to the current partition
sql: SELECT * FROM events WHERE date_trunc('day', event_time) = {{ as_sql_string .partition.day }}
# Since ClickHouse can't ingest from Snowflake or vice versa, we use S3 as a temporary staging connector
stage:
    connector: s3
    path: s3://bucket/temp-data
# Produce the final output into ClickHouse, requires a clickhouse.yaml connector defined.
output:
    connector: clickhouse
```
