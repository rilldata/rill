---
note: GENERATED. DO NOT EDIT.
title: Metrics View YAML
sidebar_position: 34
---

In your Rill project directory, create a metrics view, `<metrics_view>.yaml`, file in the `metrics` directory. Rill will ingest the metric view definition next time you run `rill start`.

## Properties

### `version`

_[string]_ - The version of the metrics view schema

### `type`

_[string]_ - Refers to the resource type and must be `metrics_view`

### `connector`

_[string]_ - Refers to the connector type for the metrics view, see [OLAP engines](/developers/build/connectors/olap) for more information

### `display_name`

_[string]_ - Refers to the display name for the metrics view

### `description`

_[string]_ - Refers to the description for the metrics view

### `ai_instructions`

_[string]_ - Extra instructions for [AI agents](/guide/ai/mcp). Used to guide natural language question answering and routing.

### `parent`

_[string]_ - Refers to the parent metrics view from which this metrics view is derived. If specified, this will inherit properties from the parent metrics view, and `dimensions` and `measures` can only override the presentation of the parent's fields (see [overrides in derived metrics views](#overrides-in-derived-metrics-views))

### `model`

_[string]_ - Refers to the model powering the dashboard (either model or table is required)

### `database`

_[string]_ - Refers to the database to use in the OLAP engine (to be used in conjunction with table). Otherwise, will use the default database or schema if not specified

### `database_schema`

_[string]_ - Refers to the schema to use in the OLAP engine (to be used in conjunction with table). Otherwise, will use the default database or schema if not specified

### `table`

_[string]_ - Refers to the table powering the dashboard, should be used instead of model for dashboards create from external OLAP tables (either table or model is required)

### `timeseries`

_[string]_ - Refers to the timestamp column from your model that will underlie x-axis data in the line charts. If not specified, the line charts will not appear

### `watermark`

_[string]_ - A SQL expression that tells us the max timestamp that the measures are considered valid for. Usually does not need to be overwritten

### `data_time_range`

_[string]_ - Optional [time range syntax](/reference/time-syntax) expression describing the base table's time coverage (e.g. `-5Y to now`). When set, Rill skips the `min`/`max` OLAP probe for the base table and uses the declared bounds for coverage checks. The start must be bounded; `inf` and `earliest` are rejected. To declare full history, use a concrete early bound such as `-100Y to now` or omit this field to probe the table.

### `smallest_time_grain`

_[string]_ - Refers to the smallest time granularity the user is allowed to view. The valid values are: millisecond, second, minute, hour, day, week, month, quarter, year

### `time_grains`

_[array of string]_ - Time grains offered by dashboards for bucketing the time dimension. Accepts the standard grains (second, minute, hour, day, week, month, quarter, year) and the multiples 5m, 10m, 15m, 30m, 2h, 3h, 4h, 6h, 8h and 12h (also spelled like `10 minutes`). When set, it replaces the default list, which is the standard grains at or above `smallest_time_grain`. Multiples are aligned to the start of the day in the dashboard time zone.

### `base_time_grain`

_[string]_ - Optional time grain the base table stores `timeseries` at, for example `day` for a Druid datasource ingested with a day query granularity. It declares that every row's timestamp is on a boundary of this grain in `base_time_zone`. Rollup routing rounds query time bounds up to the next boundary, so a time range that starts or ends inside a day can still use a day rollup. Rill only checks that the base table's earliest and latest timestamps are on a boundary, and skips that check when `data_time_range` is set; if other rows are not on a boundary, queries routed to a rollup return wrong results. Week boundaries start on `first_day_of_week`. Quarter and year boundaries are calendar quarters and years starting in January, regardless of `first_month_of_year`; for fiscal quarters or years whose boundaries all fall on the first day of a calendar month, use `month`, and otherwise `day` if every timestamp is at local midnight. The valid values are: millisecond, second, minute, hour, day, week, month, quarter, year

### `base_time_zone`

_[string]_ - IANA time zone of the `base_time_grain` boundaries (e.g. America/New_York). Defaults to UTC. Requires `base_time_grain`.

### `first_day_of_week`

_[integer]_ - Refers to the first day of the week for time grain aggregation (for example, Sunday instead of Monday). The valid values are 1 through 7 where Monday=1 and Sunday=7

### `first_month_of_year`

_[integer]_ - Refers to the first month of the year for time grain aggregation. The valid values are 1 through 12 where January=1 and December=12

### `max_query_time_range`

_[string]_ - The maximum time span any single query against this metrics view may cover, expressed as an ISO 8601 duration with day-or-larger granularity (e.g. `P90D`, `P3M`, `P1Y`). Sub-day durations such as `PT12H` are not supported. Applies independently to the primary and comparison time ranges. If unset, no limit is enforced.

### `dimensions`

_[array of object]_ - Relates to exploring segments or dimensions of your data and filtering the dashboard. In a derived metrics view, entries override the presentation of the parent's dimensions instead (see [overrides in derived metrics views](#overrides-in-derived-metrics-views))

  - **`name`** - _[string]_ - a stable identifier for the dimension

  - **`display_name`** - _[string]_ - a display name for your dimension

  - **`description`** - _[string]_ - a freeform text description of the dimension

  - **`tags`** - _[array of string]_ - optional list of tags for categorizing the dimension (defaults to empty)

  - **`type`** - _[string]_ - Dimension type: "geo" for geospatial dimensions, "time" for time dimensions, or "categorical" for categorical dimensions. Default is undefined and the type will be inferred instead.

  - **`column`** - _[string]_ - A categorical column.

  - **`expression`** - _[string]_ - A non-aggregate expression such as string_split(domain, '.'). One of column and expression is required, but cannot have both at the same time.

  - **`filter_scope`** - _[string]_ - Optional SQL predicate over the underlying table defining which rows user WHERE filters on this dimension affect. For example, `row_type = 'conversion'` retains delivery rows for both Include and Exclude filters. Rows where the scope is false or null pass the dimension filter. Shared filters and security policies still apply. Does not scope HAVING filters or change grouping. Scoped dimensions cannot be used with rollups.

  - **`unnest`** - _[boolean]_ - If true, allows multi-valued dimensions to be unnested (such as lists), and filters will automatically switch to "contains" instead of exact match.

  - **`uri`** - _[string, boolean]_ - Enable if your dimension is a clickable URL to enable single-click navigation (boolean or valid SQL expression).

  - **`lookup_table`** - _[string]_ - The name of a ClickHouse dictionary to use for query-time lookups. Use `database.dictionary_name` for dictionaries in a non-default database. All three `lookup_*` fields (`lookup_table`, `lookup_key_column`, `lookup_value_column`) must be specified together. See [Query-Time Joins](/developers/build/metrics-view/dimensions/lookup) for details.

  - **`lookup_key_column`** - _[string]_ - the primary key column in the lookup dictionary that corresponds to the dimension's `column` in the fact table

  - **`lookup_value_column`** - _[string]_ - the attribute column in the lookup dictionary whose values will be displayed for this dimension

  - **`lookup_default_expression`** - _[string]_ - an optional SQL expression used as a fallback value when no match is found in the dictionary (maps to `dictGetOrDefault`)

  - **`lookup_group_by_key`** - _[boolean]_ - If true, queries that group by this dimension group by the lookup key first, resolve the lookup value once per key, and then regroup by value. Enable it for dictionaries with few keys (up to the low hundreds of thousands); it uses more memory and loses its advantage for very high-cardinality keys. See [Query-Time Joins](/developers/build/metrics-view/dimensions/lookup) for details.

### `measures`

_[array of object]_ - Used to define the numeric aggregates of columns from your data model. In a derived metrics view, entries override the presentation of the parent's measures instead (see [overrides in derived metrics views](#overrides-in-derived-metrics-views))

  - **`name`** - _[string]_ - a stable identifier for the measure _(required)_

  - **`display_name`** - _[string]_ - the display name of your measure.

  - **`label`** - _[string]_ - a label for your measure, deprecated use display_name

  - **`description`** - _[string]_ - a freeform text description of the measure

  - **`tags`** - _[array of string]_ - optional list of tags for categorizing the measure (defaults to empty)

  - **`type`** - _[string]_ - Measure calculation type: "simple" for basic aggregations, "derived" for calculations using other measures, or "time_comparison" for period-over-period analysis. Defaults to "simple" unless dependencies exist.

  - **`expression`** - _[string]_ - a combination of operators and functions for aggregations

  - **`exact_expression`** - _[string]_ - An optional exact variant of `expression` for measures whose default expression is approximate (e.g. `expression: uniq(user_id)` with `exact_expression: uniqExact(user_id)` in ClickHouse, or `approx_count_distinct(user_id)` with `count(DISTINCT user_id)` in DuckDB). Dashboards show the approximate value by default and only use the exact expression when a viewer or query explicitly asks for exact values. It shares all other measure settings with `expression`. Only simple measures without a `window` can define it: derived measures are calculated from the measures as a query computes them.

  - **`window`** - _[anyOf]_ - A measure window can be defined as a keyword string (e.g. 'time' or 'all') or an object with detailed window configuration. For more information, see the [window functions](/developers/build/metrics-view/measures/windows) documentation.

    - **option 1** - _[string]_ - Shorthand: `time` or `true` means time-partitioned, `all` means non-partitioned.

    - **option 2** - _[object]_ - Detailed window configuration for measure calculations, allowing control over partitioning, ordering, and frame definition.

      - **`partition`** - _[boolean]_ - Controls whether the window is partitioned. When true, calculations are performed within each partition separately.

      - **`order`** - _[string]_ - Specifies the fields to order the window by, determining the sequence of rows within each partition.

        - **option 1** - _[string]_ - Simple field name as a string.

        - **option 2** - _[array of oneOf]_ - List of field selectors, each can be a string or an object with detailed configuration.

          - **option 1** - _[string]_ - Shorthand field selector, interpreted as the name.

          - **option 2** - _[object]_ - Detailed field selector configuration with name and optional time grain.

            - **`name`** - _[string]_ - Name of the field to select. _(required)_

            - **`time_grain`** - _[string]_ - Time grain for time-based dimensions.

      - **`frame`** - _[string]_ - Defines the window frame boundaries for calculations, specifying which rows are included in the window relative to the current row.

  - **`per`** - _[oneOf]_ - Dimensions to partition the measure by.

    - **option 1** - _[string]_ - Simple field name as a string.

    - **option 2** - _[array of oneOf]_ - List of field selectors, each can be a string or an object with detailed configuration.

      - **option 1** - _[string]_ - Shorthand field selector, interpreted as the name.

      - **option 2** - _[object]_ - Detailed field selector configuration with name and optional time grain.

        - **`name`** - _[string]_ - Name of the field to select. _(required)_

        - **`time_grain`** - _[string]_ - Time grain for time-based dimensions.

  - **`requires`** - _[oneOf]_ - Uses an available measure or dimension in your metrics view to set a required parameter. Cannot be used with simple measures. See [referencing measures](/developers/build/metrics-view/measures/referencing) for more information.

    - **option 1** - _[string]_ - Simple field name as a string.

    - **option 2** - _[array of oneOf]_ - List of field selectors, each can be a string or an object with detailed configuration.

      - **option 1** - _[string]_ - Shorthand field selector, interpreted as the name.

      - **option 2** - _[object]_ - Detailed field selector configuration with name and optional time grain.

        - **`name`** - _[string]_ - Name of the field to select. _(required)_

        - **`time_grain`** - _[string]_ - Time grain for time-based dimensions.

  - **`valid_percent_of_total`** - _[boolean]_ - Indicates whether the measure's values sum across dimension values, which is true of sums and false of averages, ratios and distinct counts. When true, dashboards show percent-of-total values for the measure, and explore time series stack dimension comparisons by default when this is true of every measure in the explore.

  - **`format_preset`** - _[string]_ - Controls the formatting of this measure using a predefined preset. Measures cannot have both `format_preset` and `format_d3`. If neither is supplied, the measure will be formatted using the `humanize` preset by default.
  
    Available options:
    - `humanize`: Round numbers into thousands (K), millions(M), billions (B), etc.
    - `none`: Raw output.
    - `currency_usd`: Round to 2 decimal points with a dollar sign ($).
    - `currency_eur`: Round to 2 decimal points with a euro sign (€).
    - `percentage`: Convert a rate into a percentage with a % sign.
    - `interval_ms`: Convert milliseconds into human-readable durations like hours (h), days (d), years (y), etc. (optional)


  - **`format_d3`** - _[string]_ - Controls the formatting of this measure using a [d3-format](https://d3js.org/d3-format) string. If an invalid format string is supplied, the measure will fall back to `format_preset: humanize`. A measure cannot have both `format_preset` and `format_d3`. If neither is provided, the humanize preset is used by default. Example: `format_d3: ".2f"` formats using fixed-point notation with two decimal places. Example: `format_d3: ",.2r"` formats using grouped thousands with two significant digits. (optional)

  - **`format_d3_locale`** - _[object]_ - Locale configuration passed through to D3, enabling changes to the currency symbol and other formatting options. For details, see the docs for D3's formatLocale.
    ```yaml
    format_d3: "$,"
    format_d3_locale:
      grouping: [3, 2]
      currency: ["₹", ""]
    ```


    - **`grouping`** - _[array]_ - Grouping for the currency symbol.

    - **`currency`** - _[array]_ - the currency symbol

  - **`treat_nulls_as`** - _[string]_ - Configures the value to fill in for missing time buckets. This also works generally as COALESCE over non-empty time buckets.

  - **`lower_is_better`** - _[boolean]_ - When true, decreases in this measure are favorable (e.g. bounce rate, latency, error count). UI surfaces that render comparison deltas (KPIs, big numbers, leaderboards, pivot tables, time-series tooltips) swap their positive/negative coloring accordingly.

### `tag_order`

_[array of string]_ - Display order of the `tags` set on dimensions and measures, for example in the tag lists of the dimension and measure pickers and the pivot table.
Tags listed here come first, in this order, followed by any other tags in the order they first appear on a dimension or measure.
Each tag must be set on at least one dimension or measure.
A derived metrics view uses the parent's order unless it sets its own.

```yaml
tag_order:
  - Revenue
  - Engagement
  - Geography
```


### `parent_dimensions`

_[oneOf]_ - Optional field selectors for dimensions to inherit from the parent metrics view.

  - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

  - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

  - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

    - **`regex`** - _[string]_ - Select fields using a regular expression

    - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

    - **`exclude`** - _[object]_ - Select all fields except those listed here

### `parent_measures`

_[oneOf]_ - Optional field selectors for measures to inherit from the parent metrics view.

  - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

  - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

  - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

    - **`regex`** - _[string]_ - Select fields using a regular expression

    - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

    - **`exclude`** - _[object]_ - Select all fields except those listed here

### `annotations`

_[array of object]_ - Used to define annotations that can be displayed on charts

  - **`name`** - _[string]_ - A stable identifier for the annotation. Defaults to model or table names when not specified

  - **`model`** - _[string]_ - Refers to the model powering the annotation (either table or model is required). The model must have 'time' and 'description' columns. Optional columns include 'time_end' for range annotations and 'grain' to specify when the annotation should appear based on dashboard grain level.

  - **`database`** - _[string]_ - Refers to the database to use in the OLAP engine (to be used in conjunction with table). Otherwise, will use the default database or schema if not specified

  - **`database_schema`** - _[string]_ - Refers to the schema to use in the OLAP engine (to be used in conjunction with table). Otherwise, will use the default database or schema if not specified

  - **`table`** - _[string]_ - Refers to the table powering the annotation, should be used instead of model for annotations from external OLAP tables (either table or model is required)

  - **`connector`** - _[string]_ - Refers to the connector to use for the annotation

  - **`measures`** - _[oneOf]_ - Specifies which measures to apply the annotation to. Applies to all measures if not specified

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

      - **`exclude`** - _[object]_ - Select all fields except those listed here

### `rollups`

_[array of object]_ - Pre-aggregated rollup tables that can be used to accelerate queries. When a query's dimensions, measures, time grain, and time range match a rollup, the query is automatically routed to the rollup table instead of the base table.

  - **`model`** - _[string]_ - Refers to the model or table powering the rollup (required) _(required)_

  - **`database`** - _[string]_ - Refers to the database to use in the OLAP engine

  - **`database_schema`** - _[string]_ - Refers to the schema to use in the OLAP engine

  - **`time_grain`** - _[string]_ - The time grain of the rollup (required). Valid values are: millisecond, second, minute, hour, day, week, month, quarter, year _(required)_

  - **`time_zone`** - _[string]_ - IANA timezone of the rollup table (e.g. America/New_York). For day+ grains, queries are only routed to the rollup if the query timezone matches.

  - **`dimensions`** - _[oneOf]_ - Optional field selectors for dimensions to include in the rollup from the base metrics view. If not specified, all dimensions are included.

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`measures`** - _[oneOf]_ - Optional field selectors for measures to include in the rollup from the base metrics view. If not specified, all measures are included.

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`data_time_range`** - _[string]_ - Optional [time range syntax](/reference/time-syntax) expression describing the rollup's time coverage (e.g. `-1Y to now`, `-5Y to -1Y`). When set, Rill skips the `min`/`max` OLAP probe for this rollup and uses the declared bounds for coverage checks. The start must be bounded; `inf` and `earliest` are rejected. To declare full history, use a concrete early bound such as `-100Y to now` or omit this field to probe the table.

### `security`

_[object]_ - Defines [security rules and access control policies](/developers/build/metrics-view/security) for resources

  - **`access`** - _[oneOf]_ - Expression indicating if the user should be granted access to the dashboard. If not defined, it will resolve to false and the dashboard won't be accessible to anyone. Needs to be a valid SQL expression that evaluates to a boolean.

    - **option 1** - _[string]_ - SQL expression that evaluates to a boolean to determine access

    - **option 2** - _[boolean]_ - Direct boolean value to allow or deny access

  - **`row_filter`** - _[string]_ - SQL expression to filter the underlying model by. Can leverage templated user attributes to customize the filter for the requesting user. Needs to be a valid SQL expression that can be injected into a WHERE clause

  - **`include`** - _[array of object]_ - List of dimension or measure names to include in the dashboard. If include is defined all other dimensions and measures are excluded

    - **`if`** - _[string]_ - Expression to decide if the column should be included or not. It can leverage templated user attributes. Needs to be a valid SQL expression that evaluates to a boolean _(required)_

    - **`names`** - _[anyOf]_ - List of fields to include. Should match the name of one of the dashboard's dimensions or measures _(required)_

      - **option 1** - _[array of string]_ - List of specific field names to include

      - **option 2** - _[string]_ - Wildcard '*' to include all fields

  - **`exclude`** - _[array of object]_ - List of dimension or measure names to exclude from the dashboard. If exclude is defined all other dimensions and measures are included

    - **`if`** - _[string]_ - Expression to decide if the column should be excluded or not. It can leverage templated user attributes. Needs to be a valid SQL expression that evaluates to a boolean _(required)_

    - **`names`** - _[anyOf]_ - List of fields to exclude. Should match the name of one of the dashboard's dimensions or measures _(required)_

      - **option 1** - _[array of string]_ - List of specific field names to exclude

      - **option 2** - _[string]_ - Wildcard '*' to exclude all fields

  - **`rules`** - _[array of object]_ - List of detailed security rules that can be used to define complex access control policies

    - **`type`** - _[string]_ - Type of security rule - access (overall access), field_access (field-level access), or row_filter (row-level filtering) _(required)_

    - **`action`** - _[string]_ - Whether to allow or deny access for this rule

    - **`if`** - _[string]_ - Conditional expression that determines when this rule applies. Must be a valid SQL expression that evaluates to a boolean

    - **`names`** - _[array of string]_ - List of field names this rule applies to (for field_access type rules)

    - **`all`** - _[boolean]_ - When true, applies the rule to all fields (for field_access type rules)

    - **`sql`** - _[string]_ - SQL expression for row filtering (for row_filter type rules)

### `cache`

_[object]_ - Enable caching of query results for metrics views backed by externally-managed tables (e.g. in Snowflake, BigQuery). These settings have no effect for metrics views backed by Rill models (where queries are automatically cached and invalidated when the model is refreshed).
Each cache entry is keyed by a hash of the query combined with the latest result of `key_sql`. Cached results stay valid as long as `key_sql` returns the same value; when its result changes, prior results become unreachable. `key_sql` itself runs at most once per `key_ttl`, decoupling freshness checks from query traffic.
Example: a `key_sql` of `SELECT MAX(updated_at) FROM orders` with `key_ttl: 5m` checks for new data every 5 minutes but only invalidates cached results when new data has actually landed.


  - **`enabled`** - _[boolean]_ - Whether to cache query results for this metrics view. Defaults to false for metrics views backed by externally-managed tables and to true for metrics views backed by a Rill model.

  - **`key_sql`** - _[string]_ - SQL returning a single value used in the cache key, typically a max timestamp, version, or row count. Cached results are invalidated when this value changes. Optional; defaults to the metrics view's watermark expression (which itself defaults to `MAX(<time dimension>)`).

  - **`key_ttl`** - _[string]_ - How often `key_sql` is re-evaluated, as a Go duration string (e.g. `30s`, `5m`, `1h`). The previous result is reused between evaluations. Defaults to `60s`.

  - **`timestamps_ttl`** - _[string]_ - TTL for caching the min/max timestamp queries used to populate a metrics view's rollups. Only takes effect when the metrics view has rollups defined and query result caching (`enabled`) is off — otherwise rollup timestamps are cached alongside other query results under `key_ttl`. Go duration string (e.g. `5m`). Defaults to `5m`.

### `query_attributes`

_[object]_ - Key-value pairs that Rill attaches to every query the metrics view sends to the OLAP engine, for example to attribute warehouse cost or audit queries by user. Values support templating with user attributes and environment variables, such as `'{{ .user.email }}'` or `'{{ .env.team }}'`, and are resolved for each query. Keys may contain only letters, digits, underscores, hyphens, and dots.
How the attributes are delivered depends on the OLAP engine: ClickHouse receives them as query settings, Druid as query context parameters, and Databricks as query tags. Other engines ignore them. See [Query attributes](/developers/build/metrics-view/query-attributes) for details.


```yaml
query_attributes:
    rill_user: '{{ .user.email }}'
    department: '{{ .user.department | default "unknown" }}'
```

### `explore`

_[object]_ - Defines an optional inline explore view for the metrics view. If not specified a default explore will be emitted unless `skip` is set to true.

  - **`skip`** - _[boolean]_ - If true, disables the explore view for this metrics view.

  - **`name`** - _[string]_ - Name of the explore view.

  - **`display_name`** - _[string]_ - Display name for the explore view.

  - **`description`** - _[string]_ - Description for the explore view.

  - **`banner`** - _[string]_ - Custom banner displayed at the header of the explore view. Supports inline markdown (bold, italics, strikethrough, inline code and links).

  - **`ai_prompts`** - _[array of oneOf]_ - Suggested prompts shown as starters in the AI chat for this dashboard. Each entry is either a prompt string or an object with `label` and `prompt`. If not set, the project-level `ai_prompts` from rill.yaml are shown instead. At most 8 distinct entries.

    - **option 1** - _[string]_ - The prompt. A short label is derived from its first words.

    - **option 2** - _[object]_ - A prompt with an explicit label.

      - **`label`** - _[string]_ - Short label shown on the prompt's button (at most 40 characters). Derived from the prompt if omitted.

      - **`prompt`** - _[string]_ - The full question sent to the AI when the user picks the prompt. _(required)_

```yaml
- Which campaigns drove the biggest change in impressions this week?
- label: CTR outliers
  prompt: Which publishers have a click-through rate far above or below the average?
```

  - **`dimensions`** - _[oneOf]_ - Dimensions to include in the explore view. Defaults to all dimensions in the metrics view.

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`measures`** - _[oneOf]_ - Measures to include in the explore view. Defaults to all measures in the metrics view.

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`theme`** - _[oneOf]_ - Name of the theme to use or define a theme inline. Either theme name or inline theme can be set.

    - **option 1** - _[string]_ - Name of an existing theme to apply to the explore view.

    - **option 2** - _[object]_ - Inline theme configuration.

      - **`colors`** - _[object]_ - Used to override the dashboard colors. Either primary or secondary color must be provided.

        - **`primary`** - _[string]_ - Overrides the primary blue color in the dashboard. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats. Note that the hue of the input colors is used for variants but the saturation and lightness is copied over from the [blue color palette](https://tailwindcss.com/docs/customizing-colors).

        - **`secondary`** - _[string]_ - Overrides the secondary color in the dashboard. Applies to the loading spinner only as of now. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

      - **`light`** - _[object]_ - Light theme color configuration

        - **`primary`** - _[string]_ - Primary color for light theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

        - **`secondary`** - _[string]_ - Secondary color for light theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

        - **`kpi-positive`** - _[string]_ - Color for positive KPI delta values in light theme. Defaults to fg-secondary (gray).

        - **`kpi-negative`** - _[string]_ - Color for negative KPI delta values in light theme. Defaults to red.

        - **`variables`** - _[object]_ - CSS variables for the light theme, as a map from variable name to value. See [Variables](/reference/project-files/themes#variables) for the supported names. A variable can also be set directly in `light`, next to `primary`; if it is set in both places, the value under `variables` is used.

      - **`dark`** - _[object]_ - Dark theme color configuration

        - **`primary`** - _[string]_ - Primary color for dark theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

        - **`secondary`** - _[string]_ - Secondary color for dark theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

        - **`kpi-positive`** - _[string]_ - Color for positive KPI delta values in dark theme. Defaults to fg-secondary (gray).

        - **`kpi-negative`** - _[string]_ - Color for negative KPI delta values in dark theme. Defaults to red.

        - **`variables`** - _[object]_ - CSS variables for the dark theme, as a map from variable name to value. See [Variables](/reference/project-files/themes#variables) for the supported names. A variable can also be set directly in `dark`, next to `primary`; if it is set in both places, the value under `variables` is used.

      - **`font`** - _[object]_ - Font for the text of the dashboard, including its charts, filter bar and AI panel. Rill Cloud's own navigation outside the dashboard keeps Rill's font.

        - **`family`** - _[string]_ - A single font family name such as `Brand Sans`, or a generic family such as `system-ui`. Rill falls back to its default font while the font loads or if it is unavailable. _(required)_

        - **`files`** - _[array of object]_ - Font files that provide the family. Without files, the font must be installed on the viewer's device.

          - **`path`** - _[string]_ - Path of a `.woff2`, `.woff`, `.ttf` or `.otf` file, relative to the project root. It must be inside the project's `public` folder (or another of the `public_paths` in `rill.yaml`). _(required)_

          - **`weight`** - _[string, integer]_ - Font weight the file provides, from 1 to 1000. Use a range such as `100 900` for a variable font. Defaults to `400`.

          - **`style`** - _[string]_ - Font style the file provides. Defaults to `normal`.

      - **`chrome`** - _[object]_ - Border and font tokens for the dashboard's chrome, which is the navigation bar of an embedded dashboard, the filter bar, the filter pills and the AI panel. Their colors are set in `light` and `dark`.

        - **`border_width`** - _[string, integer]_ - Width of the chrome's borders, from `0px` to `8px`. Defaults to `1px`.

        - **`font_size`** - _[string, integer]_ - Font size of the chrome's labels, from `10px` to `20px`. Defaults to each label's own size.

        - **`font_weight`** - _[string, integer]_ - Font weight of the chrome's labels, from 100 to 900. Defaults to each label's own weight.

  - **`time_ranges`** - _[array of oneOf]_ - Overrides the list of default time range selections available in the dropdown. It can be a string or an object with a 'range' and optional 'comparison_offsets'.

    - **option 1** - _[string]_ - An [ISO 8601](https://en.wikipedia.org/wiki/ISO_8601#Durations) duration or one of the [Rill ISO 8601 extensions](/reference/time-syntax/rill-iso-extensions#extensions) extensions for the selection.

    - **option 2** - _[object]_ - Object containing time range and comparison configuration

      - **`range`** - _[string]_ - An [ISO 8601](https://en.wikipedia.org/wiki/ISO_8601#Durations) duration or one of the [Rill ISO 8601 extensions](/reference/time-syntax/rill-iso-extensions#extensions) extensions for the selection. _(required)_

      - **`comparison_offsets`** - _[array of oneOf]_ - List of time comparison options for this time range selection (optional). Must be one of the [Rill ISO 8601 extensions](https://docs.rilldata.com/reference/rill-iso-extensions#extensions).

        - **option 1** - _[string]_ - Offset string only (range is inferred)

        - **option 2** - _[object]_ - Object containing offset and range configuration for time comparison

          - **`offset`** - _[string]_ - Time offset for comparison (e.g., 'P1D' for one day ago)

          - **`range`** - _[string]_ - Custom time range for comparison period

  - **`time_zones`** - _[array of string]_ - List of time zones to pin to the top of the time zone selector. Should be a list of IANA time zone identifiers.

  - **`lock_time_zone`** - _[boolean]_ - When true, the explore view will be locked to the first time zone provided in the time_zones list. If no time_zones are provided, it will be locked to UTC.

  - **`allow_custom_time_range`** - _[boolean]_ - Defaults to true. When set to false, hides the ability to set a custom time range for the user.

  - **`defaults`** - _[object]_ - Preset UI state to show by default.

    - **`dimensions`** - _[oneOf]_ - Default dimensions to load on viewing the explore view.

      - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

      - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

      - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

        - **`regex`** - _[string]_ - Select fields using a regular expression

        - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

        - **`exclude`** - _[object]_ - Select all fields except those listed here

    - **`measures`** - _[oneOf]_ - Default measures to load on viewing the explore view.

      - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

      - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

      - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

        - **`regex`** - _[string]_ - Select fields using a regular expression

        - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic

        - **`exclude`** - _[object]_ - Select all fields except those listed here

    - **`time_range`** - _[string]_ - Default time range to display when the explore view loads.

    - **`comparison_mode`** - _[string]_ - Default comparison mode for metrics (none, time, or dimension).

    - **`comparison_dimension`** - _[string]_ - Default dimension to use for comparison when comparison_mode is 'dimension'.

    - **`filters`** - _[string]_ - Default filter applied when the explore view loads, written as a Metrics SQL `WHERE` expression, for example `country = 'US'`. It can only reference dimensions and measures shown in the explore view.

  - **`filters`** - _[object]_ - Configures the filters of the explore view.

    - **`pinned`** - _[array of string]_ - Dimension or measure names to pin in the filter bar. Pinned filters stay visible even when they have no value, and viewers cannot remove them. The filter bar shows them in the order listed. Each name must be a measure or a dimension shown in the explore view, other than a time dimension.

    - **`required`** - _[array of string]_ - Dimension or measure names that must have a value before the explore view renders. Required filters are implicitly pinned, and come before the pinned filters in the order listed; to place a required filter among the pinned ones, list it under `pinned` as well. Each name must be a measure or a dimension shown in the explore view, other than a time dimension.

    - **`single_select`** - _[array of string]_ - Dimension names whose filter holds one value at a time. Picking a value replaces the current one, and viewers cannot exclude values or match on text. Each name must be a dimension shown in the explore view, other than a time dimension.

  - **`embeds`** - _[object]_ - Configuration options for embedded explore views.

    - **`hide_pivot`** - _[boolean]_ - When true, hides the pivot table view in embedded mode.

## Overrides in derived metrics views

When `parent` is set, `dimensions` and `measures` don't define new fields.
Each entry names a dimension or measure of the parent that `parent_dimensions` or `parent_measures` selects, and overrides how it is presented, for example to relabel a field defined in a generated parent file.
Keys that an entry sets replace the parent's values, and keys that it leaves out are inherited.
Keys that define a field, such as `column`, `expression`, `type`, `window`, `per` or `requires`, are errors.
An override cannot clear a value: empty values, and `false` for `lower_is_better` or `valid_percent_of_total`, are errors.
See [Derived metrics views](/developers/build/metrics-view/derived-metrics-views#dimensions-and-measures) for examples.

### `dimensions`

_[array of object]_ - Overrides of the parent's dimensions

  - **`name`** - _[string]_ - The name of the parent dimension to override _(required)_

  - **`display_name`** - _[string]_ - Replaces the dimension's display name

  - **`description`** - _[string]_ - Replaces the dimension's description

  - **`tags`** - _[array of string]_ - Replaces the dimension's tags

### `measures`

_[array of object]_ - Overrides of the parent's measures

  - **`name`** - _[string]_ - The name of the parent measure to override _(required)_

  - **`display_name`** - _[string]_ - Replaces the measure's display name

  - **`description`** - _[string]_ - Replaces the measure's description

  - **`tags`** - _[array of string]_ - Replaces the measure's tags

  - **`format_preset`** - _[string]_ - Replaces the measure's format preset, and drops a `format_d3` and `format_d3_locale` set by the parent

  - **`format_d3`** - _[string]_ - Replaces the measure's d3 format, and drops a `format_preset` set by the parent

  - **`format_d3_locale`** - _[object]_ - Replaces the measure's d3 locale. The measure must have a `format_d3`, set by the parent or by the override

  - **`lower_is_better`** - _[boolean]_ - Set to `true` to mark decreases in the measure as favorable

  - **`valid_percent_of_total`** - _[boolean]_ - Set to `true` to render percent-of-total values for the measure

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
