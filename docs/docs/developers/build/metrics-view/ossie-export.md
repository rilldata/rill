---
title: Export to Ossie
description: Export metrics views as an Apache Ossie semantic model for other BI tools, warehouses and AI agents
sidebar_label: Export to Ossie
sidebar_position: 60
---

:::info Preview
Ossie export is in preview until Ossie 0.3.0 is released. The document layout may change with the specification.
:::

[Apache Ossie (Incubating)](https://github.com/apache/ossie) is an open, vendor-neutral format for semantic models. Rill can export metrics views as an Ossie document, so that other tools can reuse their dimensions and measures: Snowflake semantic views, dbt, other BI tools, and AI agents.

Each metrics view becomes one dataset of the document. Rill reports everything it could not map exactly, and validates every export against the Ossie schema.

## Exporting with the CLI

Use [`rill semantic export ossie`](/reference/cli/semantic/export/ossie) against a project running locally with `rill start`, or against a Rill Cloud project:

```bash
# Every metrics view of a local project, as YAML on stdout
rill semantic export ossie --local

# Two metrics views of a Rill Cloud project, to a file
rill semantic export ossie my-project --metrics-view orders --metrics-view returns -o sales.ossie.yaml

# Ossie 0.1.1 as JSON, with the full report on stdout
rill semantic export ossie --local --ossie-version 0.1.1 -o sales.ossie.json --format json > report.json
```

The document goes to stdout as YAML, or to the file you pass with `-o`, as JSON if its name ends in `.json` and as YAML otherwise. The command prints warnings and errors to stderr, and exits with an error if anything is reported as an error. The document is written either way, so you can inspect it. Use `--strict` to fail on any warning, for example in CI to catch settings that only Rill understands.

Without `--metrics-view`, the command exports every valid metrics view you can access and leaves out metrics views with errors, reporting each one. By default the semantic model takes the metrics view's name when you export one metrics view, and the project's name otherwise; set it with `--name`.

## How metrics views map to Ossie

| Rill | Ossie 0.3.0.dev0 |
|---|---|
| Metrics view | Dataset. `source` is its model or table; `description` and `ai_instructions` become `description` and `ai_context.instructions` |
| Dimension with a `column` | Field with a `dimension`, whose `sql` is the column |
| Dimension with an `expression` | Field with a `dimension`, whose expression is written under the engine's dialect, such as `DUCKDB` or `CLICKHOUSE` |
| Time dimension | `dimension.is_time: true` |
| `display_name`, `description`, `tags` | `display_name`, `description`, `extended_metadata.group_labels` |
| Simple measure | Dataset metric, written under the engine's dialect. Columns it reads are declared as fields without a `dimension` |
| Derived measure | Model metric that composes the dataset metrics, such as `AGG(orders.revenue) / AGG(orders.orders)` |
| `lower_is_better` | `extended_metadata.desired_direction: lower_is_better` |

Rill does not yet check whether an expression is portable SQL, so dimension and measure expressions are only written under the engine's dialect. A tool that reads another dialect cannot use them until it translates them.

### The RILL extension

What Ossie cannot express goes into a `RILL` extension, versioned with `_v: 1`, on the dataset, field or metric it belongs to. Each of these settings is reported as `NOT_PORTABLE`:

- Formatting (`format_preset`, `format_d3`), `valid_percent_of_total`, `treat_nulls_as` and `uri`.
- The metrics view's display name, time settings (smallest time grain, time grains, time zone, first day of week and month, watermark) and `cache`.
- Annotations and rollups.
- Dimensions and measures that Ossie cannot express with the same values: `unnest` and lookup dimensions, and window, `per` and time comparison measures, along with measures that `require` dimensions or are derived from those. Their complete definitions go into the dataset extension's `dimensions` and `measures` lists.

```yaml
nonportable_extensions:
  - vendor_name: RILL
    data:
      _v: 1
      smallest_time_grain: hour
      dimensions:
        - name: tags
          column: tags
          unnest: true
```

`rill semantic import ossie` reads the RILL extension back, so exporting a metrics view and importing the document again gives the same dimensions and measures. Two things change on the way:

- Derived measures come back after the simple measures, because Ossie lists them separately as model metrics.
- Annotations and rollups are not applied on import yet.

### What is never exported

- **Security policies.** Rill applies your security policies to the export: dimensions and measures hidden from you are left out, and so are measures that depend on them. The policies themselves are never exported (`SECURITY_NOT_EXPORTED`); attach new ones in the project that imports the document.
- **Query attributes**, which are templated with each user's attributes (`SETTING_NOT_EXPORTED`).

### Metrics views imported from Ossie

A metrics view that `rill semantic import ossie` generated keeps a reference to its source document. When you export it and can read the project's files, Rill exports the source document's extensions from other vendors again unchanged (`EXTENSION_PRESERVED`), so a round trip keeps, for example, Snowflake or dbt settings.

## Ossie versions

| `--ossie-version` | Use it for |
|---|---|
| `0.3.0.dev0` (default) | The current Ossie specification. It keeps the most information, including the RILL extension |
| `0.1.1` | Snowflake's `SYSTEM$CREATE_SEMANTIC_VIEW_FROM_OSSIE_YAML` and dbt's Ossie import, which read only this release |

Ossie 0.1.1 holds much less than 0.3.0.dev0:

- It only allows the dialects `ANSI_SQL`, `SNOWFLAKE`, `MDX`, `TABLEAU`, `DATABRICKS` and `MAQL`. Expressions written only for another engine, such as DuckDB or ClickHouse, are refused with an error. Use 0.1.1 for metrics views on Snowflake or Databricks.
- It has no dataset metrics, so measures become model metrics over `<dataset>.<field>`.
- It has no display names, data types, `extended_metadata` or `RILL` vendor, so these are left out and reported as lost.

## The report

Each issue has a code, a severity, the path of the element in the document, what happened to it, and a message:

```
warning NOT_PORTABLE datasets[orders].metrics[revenue]: `format_preset` has no Ossie counterpart and is kept only in the RILL extension
```

| Severity | Meaning |
|---|---|
| `info` | Mapped as is, or a deliberate omission |
| `warning` | Kept only in the RILL extension, approximated, or lost |
| `error` | Refused or invalid: the export is incomplete. `--strict` reports warnings as errors |

The action is `kept`, `approximated`, `lost` or `refused`. Codes you may see:

| Code | Meaning |
|---|---|
| `MAPPED` | The element maps to Ossie |
| `NOT_PORTABLE` | A setting or element only the RILL extension carries |
| `NOT_IN_VERSION` | The requested Ossie version cannot hold the element or property |
| `NAME_CONFLICT` | Metrics that would share a name, such as derived measures of the same name in several metrics views, are renamed `<dataset>__<name>`, with a numeric suffix such as `_2` if that name is taken too. In 0.3.0.dev0, the RILL extension keeps the original name |
| `REFERENCE_UNRESOLVED` | A measure depends on a dimension or measure hidden from you, so it is left out |
| `EXTENSION_PRESERVED` | An extension of the source document is exported again |
| `SECURITY_NOT_EXPORTED`, `SETTING_NOT_EXPORTED` | Security policies and query attributes, which are never exported |
| `METRICS_VIEW_INVALID` | A metrics view with errors, or whose table cannot be looked up, left out of an export of all metrics views |
| `SCHEMA_VIOLATION` | The document does not conform to the Ossie schema |

`--format json` prints every issue as JSON on stdout instead, so it requires `-o` for the document. The report shares the `document`, `ossie_version`, `issues`, `summary` and `failed` fields with `rill semantic import ossie --format json`.

```json
{
  "document": "sales.ossie.yaml",
  "ossie_version": "0.3.0.dev0",
  "issues": [
    {"code": "MAPPED", "severity": "info", "path": "datasets[orders]", "action": "kept", "message": "the metrics view maps to a dataset over orders"}
  ],
  "summary": {"error": 0, "info": 21, "warning": 3},
  "failed": false
}
```
