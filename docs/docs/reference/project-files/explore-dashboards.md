---
note: GENERATED. DO NOT EDIT.
title: Explore Dashboard YAML
sidebar_position: 36
---

Explore dashboards provide an interactive way to explore data with predefined measures and dimensions.

## Properties

### `type`

_[string]_ - Refers to the resource type and must be `explore` _(required)_

### `display_name`

_[string]_ - Refers to the display name for the explore dashboard

### `metrics_view`

_[string]_ - Refers to the metrics view resource _(required)_

### `description`

_[string]_ - Refers to the description of the explore dashboard

### `banner`

_[string]_ - Refers to the custom banner displayed at the header of an explore dashboard. Supports inline markdown (bold, italics, strikethrough, inline code and links).

### `ai_prompts`

_[array of oneOf]_ - Suggested prompts shown as starters in the AI chat for this dashboard. Each entry is either a prompt string or an object with `label` and `prompt`. If not set, the project-level `ai_prompts` from rill.yaml are shown instead. At most 8 distinct entries.

  - **option 1** - _[string]_ - The prompt. A short label is derived from its first words.

  - **option 2** - _[object]_ - A prompt with an explicit label.

    - **`label`** - _[string]_ - Short label shown on the prompt's button (at most 40 characters). Derived from the prompt if omitted.

    - **`prompt`** - _[string]_ - The full question sent to the AI when the user picks the prompt. _(required)_

```yaml
- Which campaigns drove the biggest change in impressions this week?
- label: CTR outliers
  prompt: Which publishers have a click-through rate far above or below the average?
```

### `dimensions`

_[oneOf]_ - List of dimension names. Use '*' to select all dimensions (default)

  - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

  - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

  - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

    - **`regex`** - _[string]_ - Select fields using a regular expression

    - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic, such as `COLUMNS(lambda c: c LIKE 'total_%')`.

    - **`exclude`** - _[object]_ - Select all fields except those listed here

```yaml
# Example: Select a dimension
dimensions:
    - country
```

```yaml
# Example: Select all dimensions except one
dimensions:
    exclude:
        - country
```

```yaml
# Example: Select all dimensions that match a regex
dimensions:
    regex: "^public_.*$"
```

### `measures`

_[oneOf]_ - List of measure names. Use '*' to select all measures (default)

  - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

  - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

  - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

    - **`regex`** - _[string]_ - Select fields using a regular expression

    - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic, such as `COLUMNS(lambda c: c LIKE 'total_%')`.

    - **`exclude`** - _[object]_ - Select all fields except those listed here

```yaml
# Example: Select a measure
measures:
    - sum_of_total
```

```yaml
# Example: Select all measures except one
measures:
    exclude:
        - sum_of_total
```

```yaml
# Example: Select all measures that match a regex
measures:
    regex: "^public_.*$"
```

```yaml
# Example: Select all measures that match a DuckDB expression
measures:
    expr: "COLUMNS(lambda c: c LIKE 'total_%')"
```

### `theme`

_[oneOf]_ - Name of the theme to use. Only one of theme and embedded_theme can be set.

  - **option 1** - _[string]_ - Name of an existing theme to apply to the dashboard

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

### `time_ranges`

_[array of oneOf]_ - Overrides the list of default time range selections available in the dropdown. It can be a string or an object with a 'range' and optional 'comparison_offsets'.
  ```yaml
  time_ranges:
    - PT15M // Simplified syntax to specify only the range
    - PT1H
    - PT6H
    - P7D
    - range: P5D // Advanced syntax to specify comparison_offsets as well
    - P4W
    - rill-TD // Today
    - rill-WTD // Week-To-date
  ```


  - **option 1** - _[string]_ - An [ISO 8601](https://en.wikipedia.org/wiki/ISO_8601#Durations) duration or one of the [Rill ISO 8601 extensions](/reference/time-syntax/rill-iso-extensions#extensions) extensions for the selection.

  - **option 2** - _[object]_ - Object containing time range and comparison configuration

    - **`range`** - _[string]_ - An [ISO 8601](https://en.wikipedia.org/wiki/ISO_8601#Durations) duration or one of the [Rill ISO 8601 extensions](/reference/time-syntax/rill-iso-extensions#extensions) extensions for the selection. _(required)_

    - **`comparison_offsets`** - _[array of oneOf]_ - List of time comparison options for this time range selection (optional). Must be one of the [Rill ISO 8601 extensions](https://docs.rilldata.com/reference/rill-iso-extensions#extensions).

      - **option 1** - _[string]_ - Offset string only (range is inferred)

      - **option 2** - _[object]_ - Object containing offset and range configuration for time comparison

        - **`offset`** - _[string]_ - Time offset for comparison (e.g., 'P1D' for one day ago)

        - **`range`** - _[string]_ - Custom time range for comparison period

### `time_zones`

_[array of string]_ - Refers to the time zones that should be pinned to the top of the time zone selector. It should be a list of [IANA time zone identifiers](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones)

### `lock_time_zone`

_[boolean]_ - When true, the dashboard will be locked to the first time provided in the time_zones list. When no time_zones are provided, the dashboard will be locked to UTC

### `allow_custom_time_range`

_[boolean]_ - Defaults to true, when set to false it will hide the ability to set a custom time range for the user.

### `defaults`

_[object]_ - Defines the defaults YAML struct.
  ```yaml
  defaults: #define all the defaults within here
    dimensions:
      - dim_1
      - dim_2
    measures:
      - measure_1
      - measure_2
    time_range: P1M
    comparison_mode: dimension #time, none
    comparison_dimension: filename
    filters: "country = 'US' AND device IN ('mobile', 'tablet')"
  ```


  - **`dimensions`** - _[oneOf]_ - Provides the default dimensions to load on viewing the dashboard

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic, such as `COLUMNS(lambda c: c LIKE 'total_%')`.

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`measures`** - _[oneOf]_ - Provides the default measures to load on viewing the dashboard

    - **option 1** - _[string]_ - Wildcard(*) selector that includes all available fields in the selection

    - **option 2** - _[array of string]_ - Explicit list of fields to include in the selection

    - **option 3** - _[object]_ - Advanced matching using regex, DuckDB expression, or exclusion

      - **`regex`** - _[string]_ - Select fields using a regular expression

      - **`expr`** - _[string]_ - DuckDB SQL expression to select fields based on custom logic, such as `COLUMNS(lambda c: c LIKE 'total_%')`.

      - **`exclude`** - _[object]_ - Select all fields except those listed here

  - **`time_range`** - _[string]_ - Refers to the default time range shown when a user initially loads the dashboard. The value must be either an [ISO 8601 duration](https://en.wikipedia.org/wiki/ISO_8601#Durations) (for example, PT12H for 12 hours, P1M for 1 month, or P26W for 26 weeks) or one of the [Rill ISO 8601 extensions](https://docs.rilldata.com/reference/rill-iso-extensions#extensions).

  - **`comparison_mode`** - _[string]_ - Controls how to compare current data with historical or categorical baselines. Options: `none` (no comparison), `time` (compares with past based on default_time_range), `dimension` (compares based on comparison_dimension values)

  - **`comparison_dimension`** - _[string]_ - For dimension mode, specify the comparison dimension by name.

  - **`filters`** - _[string]_ - Default filter applied when a user initially loads the dashboard, written as a Metrics SQL `WHERE` expression, for example `country = 'US' AND device IN ('mobile', 'tablet')`. It can only reference dimensions and measures shown in the explore. An explore has a single metrics view, so this is one expression and not a map keyed by metrics view as on a canvas dashboard.

### `filters`

_[object]_ - Configures the filters of the explore dashboard.
  ```yaml
  filters:
    pinned:
      - device
    required:
      - advertiser
    single_select:
      - advertiser
  ```


  - **`pinned`** - _[array of string]_ - Dimension or measure names to pin in the filter bar. Pinned filters stay visible even when they have no value, and viewers cannot remove them. The filter bar shows them in the order listed. Each name must be a measure or a dimension shown in the explore, other than a time dimension.

  - **`required`** - _[array of string]_ - Dimension or measure names that must have a value before the explore renders. Required filters are implicitly pinned, and come before the pinned filters in the order listed; to place a required filter among the pinned ones, list it under `pinned` as well. Combine with `defaults.filters` so the explore opens with a value already set. Each name must be a measure or a dimension shown in the explore, other than a time dimension.

  - **`single_select`** - _[array of string]_ - Dimension names whose filter holds one value at a time. Picking a value, including from a leaderboard, replaces the current one, and viewers cannot exclude values or match on text. Combine with `required` and `defaults.filters` so a value is always set. Each name must be a dimension shown in the explore, other than a time dimension.

### `embeds`

_[object]_ - Configuration options for embedded dashboard views

  - **`hide_pivot`** - _[boolean]_ - When true, hides the pivot table view in embedded mode

### `security`

_[object]_ - Defines [security rules and access control policies](/developers/build/metrics-view/security) for dashboards (without row filtering)

  - **`access`** - _[oneOf]_ - Expression indicating if the user should be granted access to the dashboard. If not defined, it will resolve to false and the dashboard won't be accessible to anyone. Needs to be a valid SQL expression that evaluates to a boolean.

    - **option 1** - _[string]_ - SQL expression that evaluates to a boolean to determine access

    - **option 2** - _[boolean]_ - Direct boolean value to allow or deny access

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
