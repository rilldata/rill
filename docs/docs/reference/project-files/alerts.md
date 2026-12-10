---
note: GENERATED. DO NOT EDIT.
title: Alert YAML
sidebar_position: 37
---

Along with dashboard-level alerts that can be created via the UI, you can develop more extensive alerting in an alert YAML file. When creating an alert via a YAML file, you'll see this denoted in the UI as `Created through code`. Alerts defined in YAML run after you deploy the project to Rill Cloud; Rill Developer doesn't run them or send their notifications.

## Properties

### `type`

_[string]_ - Refers to the resource type and must be `alert` _(required)_

### `refresh`

_[object]_ - Refresh schedule for the alert. Alerts only run in Rill Cloud, so `run_in_dev` doesn't make them run in Rill Developer.
  ```yaml
  refresh:
    cron: "* * * * *"
    #every: "24h"
  ```
 _(required)_

  - **`cron`** - _[string]_ - A cron expression that defines the execution schedule

  - **`time_zone`** - _[string]_ - Time zone to interpret the schedule in (e.g., 'UTC', 'America/Los_Angeles').

  - **`disable`** - _[boolean]_ - If true, disables the resource without deleting it.

  - **`ref_update`** - _[boolean]_ - If true, allows the resource to run when a dependency updates.

  - **`run_in_dev`** - _[boolean]_ - If true, allows the schedule to run in development mode.

### `display_name`

_[string]_ - Display name for the alert

### `intervals`

_[object]_ - Defines the alert interval to check.

  - **`duration`** - _[string]_ - An ISO 8601 duration to define the interval duration.

  - **`limit`** - _[integer]_ - Maximum number of intervals to check on invocation.

  - **`check_unclosed`** - _[boolean]_ - Whether unclosed intervals should be checked.

### `watermark`

_[string]_ - Specifies how the watermark is determined for incremental processing. Use 'trigger_time' to set it at runtime or 'inherit' to use the upstream model's watermark.

### `timeout`

_[string]_ - Defines the timeout of the alert in seconds. (optional)

### `data`

_[oneOf]_ - Data source for the alert _(required)_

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

### `for`

_[oneOf]_ - Specifies how user identity or attributes should be evaluated for security policy enforcement.

  - **option 1** - _[object]_ - Specifies a unique user identifier for applying security policies.

    - **`user_id`** - _[string]_ - The unique user ID used to evaluate security policies. _(required)_

  - **option 2** - _[object]_ - Specifies a user's email address for applying security policies.

    - **`user_email`** - _[string]_ - The user's email address used to evaluate security policies. _(required)_

  - **option 3** - _[object]_ - Specifies a set of arbitrary user attributes for applying security policies.

    - **`attributes`** - _[object]_ - A dictionary of user attributes used to evaluate security policies. _(required)_

### `export`

_[object]_ - Configuration for attaching the rows that triggered the alert to email notifications. Only supported for alerts created from a dashboard (which use the `query` property).

  - **`attach`** - _[boolean]_ - If true, attaches an export of the rows that triggered the alert to email notifications for failed checks. Files larger than 10 MB are not attached; the email says so instead.

  - **`format`** - _[string]_ - Format of the attached file. Required if `attach` is true.

  - **`include_header`** - _[boolean]_ - Whether to include header rows in the attached file

  - **`limit`** - _[integer]_ - Maximum number of rows to include in the attached file

### `on_recover`

_[boolean]_ - Send an alert when a previously failing alert recovers. Defaults to false.

### `on_fail`

_[boolean]_ - Send an alert when a failure occurs. Defaults to true.

### `on_error`

_[boolean]_ - Send an alert when an error occurs during evaluation. Defaults to false.

### `renotify`

_[boolean]_ - Enable repeated notifications for unresolved alerts. Defaults to false.

### `renotify_after`

_[string]_ - Defines the re-notification interval for the alert (e.g., '10m','24h'), equivalent to snooze duration in UI, defaults to 'Off'

### `notify`

_[object]_ - Notification configuration for email and Slack delivery _(required)_

  - **`template`** - _[string]_ - Name of the [notification template](notification-templates.md) that sets the design and wording of the notifications. Defaults to `notify.template` under `reports` or `alerts` in `rill.yaml`, and otherwise to Rill's standard design.

  - **`message`** - _[string]_ - Reserved for a note shown in the notifications, such as why they're sent. Not shown yet. At most 1,000 characters.

  - **`email`** - _[object]_ - Send notifications via email.

    - **`recipients`** - _[array of string]_ - An array of email addresses to notify. _(required)_

  - **`slack`** - _[object]_ - Send notifications via Slack.

    - **`users`** - _[array of string]_ - An array of Slack user IDs to notify.

    - **`channels`** - _[array of string]_ - An array of Slack channel names to notify.

    - **`webhooks`** - _[array of string]_ - An array of Slack webhook URLs to send notifications to.

  - **`rows_limit`** - _[integer]_ - Maximum number of rows that matched the alert criteria to include in notifications for failed checks, for example one row per dimension value when the alert is split by a dimension. Defaults to 5.

### `annotations`

_[object]_ - Key-value pairs used for annotations.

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

## Examples

```yaml
# Example: To send alert when data lags by more than 1 day to slack channel #rill-cloud-alerts
type: alert
display_name: Data lags by more than 1 day
# Check the alert every hour.
refresh:
    cron: 0 * * * *
# Query that returns non-empty results if the measures lag by more than 1 day.
data:
    sql: |-
        SELECT  *
        FROM
        (
          SELECT  MAX(event_time) AS max_time
          FROM rill_metrics_model
        )
        WHERE max_time < NOW() - INTERVAL '1 day'
# Send notifications in Slack.
notify:
    slack:
        channels:
            - '#rill-cloud-alerts'
```

```yaml
# Example: To send an email when an AI analysis finds that a condition written in words holds
type: alert
display_name: Weekly revenue drop
# AI alerts must run on a cron schedule of at most once an hour, and can't set `refresh.every`, `refresh.ref_update` or `intervals`.
refresh:
    cron: 0 9 * * *
    time_zone: America/New_York
# AI alerts must set the Rill Cloud user whose access and AI session the analysis runs with.
for:
    user_id: <user-id>
# The prompt is the condition; the alert fails, and notifies, when the analysis finds that it holds.
data:
    ai:
        prompt: Revenue dropped by more than 10% compared with the previous 7 days
        explore: sales_explore
        time_range:
            expression: 7D as of latest/D+1D # the last 7 days with data
notify:
    email:
        recipients:
            - jane@example.com
```
