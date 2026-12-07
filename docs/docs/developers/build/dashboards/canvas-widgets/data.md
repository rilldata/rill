---
title: "Data Widgets"
sidebar_label: "Data"
sidebar_position: 00
---

import ImageCodeToggle from '@site/src/components/ImageCodeToggle';

Data widgets in Rill Canvas allow you to display raw data in various formats. These widgets are perfect for showing detailed information, metrics, and tabular data. For more information, refer to our [Components reference doc](/reference/project-files/component).

## KPI Grid

KPI grids display key performance indicators in a compact grid format with comparison capabilities. You can select up to 10 concurrent measures to display in a single widget

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/kpi.png"
  imageAlt="KPI Grid showing metrics with comparisons"
  code={`- kpi_grid:
    comparison:
      - delta
      - percent_change
    metrics_view: auction_metrics
    measures:
      - requests`}
  codeLanguage="yaml"
/>

Set `size` to make the KPI cards larger or smaller: `small`, `medium` (the default), `large` or `xlarge`. The size scales each card's value, labels, spacing and sparkline together. Larger cards need more width, so the grid fits fewer of them per row, and `small` fits more KPIs into the same space. In the visual editor, pick the size with the **Size** switcher in the KPI grid's properties.

```yaml
- kpi_grid:
    metrics_view: auction_metrics
    measures:
      - requests
    size: large
```

![The same KPI at the small, medium, large and xlarge sizes](/img/build/dashboard/canvas/kpi-sizes.png)

Widgets follow the canvas time range and time comparison by default. Override either one with `time_filters`, which takes the same `tr` and `compare_tr` parameters as an explore URL. `tr=inherit` keeps the canvas time range, and once `tr` is set a missing `compare_tr` turns delta and comparison off for that widget only. `compare_tr=inherit` follows the canvas comparison, and a comparison range such as `rill-PW` (previous week) or `rill-PY` (previous year) compares the widget against its own previous period. This works on KPI grids, tables, pivots, leaderboards, and time-series charts.

The aggregation grain works the same way with `grain`. Time-series charts and KPI sparklines bucket by the grain chosen in the canvas filter bar, and `grain=week` on its own keeps the canvas time range while bucketing that widget by week. A grain the time range cannot hold, such as `grain=month` on a seven day range, falls back to the canvas grain. Tables and pivots pick their grain through their time dimension instead.

```yaml
- kpi_grid:
    metrics_view: auction_metrics
    measures:
      - requests
    # Canvas time range, comparison off
    time_filters: tr=inherit

- line_chart:
    metrics_view: auction_metrics
    x: __time
    y: requests
    # Canvas time range, bucketed by week
    time_filters: grain=week
```

To compare a measure against a target instead of against an earlier period, add
`measure_comparisons`. The comparison is made over the selected time range.
`compare_to` can be a measure of the same metrics view or one of the grid's
`adhoc_measures`. Each measure takes at most one entry and must target a
different measure. If the target has `required_dimensions`, it has no single
total. The card shows no comparison and explains why in its tooltip:

```yaml
- kpi_grid:
    metrics_view: auction_metrics
    measures:
      - requests
    measure_comparisons:
      - measure: requests
        compare_to: target_requests
    comparison:
      - previous
      - percent_change
```

## Leaderboard

Leaderboards show ranked data with the top performers highlighted.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/leaderboard.png"
  imageAlt="Leaderboard showing top performers"
  code={`- leaderboard:
     measures:
       - requests
     metrics_view: auction_metrics
     num_rows: 7
     dimensions:
       - app_site_name`}
  codeLanguage="yaml"
/>

## Pivot/Table

Tables display detailed data in a structured format with customizable columns.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/table.png"
  imageAlt="Table showing detailed data columns"
  code={`- table:
    columns:
      - app_site_domain
      - pub_name
      - requests
      - avg_bid_floor
      - 1d_qps
    metrics_view: auction_metrics`}
  codeLanguage="yaml"
/>

### Column widths, styling, and sort

Every entry of a table's `columns` (and of a pivot's `measures`, `row_dimensions`, and `col_dimensions`) is either a field name or an object with the name plus presentation overrides for that column. Component-level properties control fitting, wrapping, and the initial sort.

```yaml
- table:
    metrics_view: auction_metrics
    fit_to_width: true
    wrap_headers: true
    sort_by: requests
    sort_dir: desc
    columns:
      - name: app_site_domain
        width: 260
        wrap: true
        label: Domain
      - pub_name
      - name: requests
        width: 120
        format_d3: ".3s"
        align: center
        delta:
          width: 80          # the Δ column shown while the widget compares
      - name: avg_bid_floor
        format_preset: currency_usd
```

| Property | Description |
|----------|-------------|
| `fit_to_width` | When the columns overflow the widget, every column without a configured `width` shrinks (down to its minimum) so the table fits instead of scrolling. Columns the viewer resizes keep their width. Defaults to `false`. |
| `wrap` | Wrap the text of dimension cells over `wrap_lines` lines instead of truncating it. Measure cells never wrap. Defaults to `false`. |
| `wrap_headers` | Wrap header labels over `wrap_lines` lines instead of truncating them. Defaults to `false`. |
| `wrap_lines` | Lines per row, and per header row, when wrapping is on. Rows keep a uniform height; longer text is clipped with an ellipsis and the full value stays available in the hover tooltip. `1` to `5`, defaults to `2`. |
| `sort_by` | Initial sort. In a `table` any column; in a `pivot` a measure (rows are ordered by its row total) or a row dimension. Viewers can still click a header to re-sort. |
| `sort_comparison` | `delta` or `percent_change`: sort on the measure's comparison column instead of its value. Only for measures of the metrics view, and only while the widget shows a time comparison; otherwise the measure's value is sorted. Clicking a Δ or Δ% header in the editor writes it. |
| `sort_dir` | `asc` or `desc`. Defaults to `desc` for measures and `asc` for dimensions. |

Per-column overrides on an entry:

| Key | Description |
|-----|-------------|
| `name` | Required. The dimension, measure, adhoc measure, or encoded time column, exactly as you would write the plain string. |
| `width` | Pixel width. Measures accept `60` to `300`, dimensions and time columns `100` to `600`. A column with a configured width is pinned: stretching and `fit_to_width` leave it alone. |
| `wrap` | Overrides the component-level `wrap` for one dimension column. |
| `align` | `left`, `center`, or `right` for the header and cells of table columns and measures. Measures default to `right`, dimensions to `left`. Row dimensions and column dimensions do not take it. |
| `label` | Header text, replacing the display name from the metrics view. In a pivot it also renames the field in the merged row-header label and the column-dimension group header. |
| `format_preset` | Number format for a measure in this widget only: `humanize`, `none`, `currency_usd`, `currency_eur`, `percentage`, or `interval_ms`. Mutually exclusive with `format_d3`. |
| `format_d3` | A [d3 format](https://d3js.org/d3-format) string for a measure in this widget only, such as `.3s` for three significant digits or `,.2f`. Mutually exclusive with `format_preset`. |
| `delta`, `percent_change` | Overrides for the measure's Δ and Δ% comparison columns, which appear while the widget shows a time comparison: an object with `width` (`60` to `300`). Only on measures of the metrics view, as adhoc measures have no comparison columns. Dragging a Δ or Δ% column edge in the editor writes it. |

In a pivot, only measures and the first row dimension render a column of their own. A measure's `width` applies to its column under every column-dimension value, and the first row dimension's `width` and `wrap` apply to the merged row-header column; row dimensions after the first take only `name` and `label`, and row dimensions never take `align`. Entries in `col_dimensions` are header groups spanning their measure columns, so they accept only `name` and `label`; to make a pivoted group wider, widen its measures. Sorting by a measure orders the rows by that measure's row total.

In the canvas editor, the widget's sidebar has switches for fitting and wrapping and a sort selector, and each field chip opens a column settings menu with the label, width, wrapping, alignment, and number format. Dragging a column edge in the editor writes the width to the YAML, and clicking a header writes the sort. Viewers of the published dashboard can still resize and re-sort; their changes are not saved.

### Measures on rows

By default every measure is a column under each column value. Set `measures_on: rows` to make every measure a row instead, with time or a dimension across the columns. The simplest case is a monthly trend of several metrics:

```yaml
- pivot:
    metrics_view: auction_metrics
    measures_on: rows
    measures:
      - requests
      - avg_bid_floor
      - 1d_qps
    col_dimensions:
      - timestamp_rill_TIME_GRAIN_MONTH
```

With `row_dimensions`, the measures come after them: every value of the last row dimension lists the measures below it.

```yaml
- pivot:
    metrics_view: auction_metrics
    measures_on: rows
    measures:
      - requests
      - avg_bid_floor
    row_dimensions:
      - pub_name
    col_dimensions:
      - timestamp_rill_TIME_GRAIN_MONTH
```

The totals column shows each row's total of its measure, and `hide_totals_row` has no effect because a total across different measures has no meaning. Time comparison adds the Δ and Δ% columns under every column value. `sort_by` a measure orders the dimension rows by that measure.

In the canvas editor, the widget's sidebar has a **Measures on** control that switches between the two layouts.

### Height

A table or pivot takes the height of its row. In the canvas editor, drag the bottom edge of the row to resize it. In YAML, set `height` on the row:

```yaml
rows:
  - height: 140px
    items:
      - table:
          metrics_view: auction_metrics
          columns:
            - pub_name
            - requests
```

A row without a `height` shows a table at 300px and a pivot at 224px. A row with one can take a table or pivot down to 114px. That leaves room for the column header, the totals row, one data row, and a horizontal scrollbar; further rows scroll inside the widget. A title, a description, and local filter chips add their own height to that minimum: a table with only a title can go down to 174px. To size a row for a short table, allow 24px for each data row.

When the row also holds other widgets, the tallest minimum applies: a table next to a chart is at least 320px tall.

Earlier versions of Rill showed a table at 300px and a pivot at 224px even when the row's `height` was lower. Such a row now renders at its `height`, down to the minimum above. If a table or pivot shrinks after an upgrade, remove the row's `height` to get the default size back, or drag the row taller.

### Click to filter

Clicking a cell or row header in a table or pivot filters the whole canvas by the values of that row, and clicking a column-dimension header in a pivot filters by that column. The table itself keeps showing every row and highlights the selection. To keep a table read-only, so selecting a row does not filter the other widgets, set `click_to_filter: false` or turn off **Click to filter** in the widget's sidebar.

```yaml
- table:
    metrics_view: auction_metrics
    click_to_filter: false
    columns:
      - app_site_domain
      - requests
```

## Adhoc measures

Tables, pivots, KPIs, KPI grids, leaderboards, and charts can define their own [adhoc measures](/guide/dashboards/explore/adhoc-measures) with `adhoc_measures`. An adhoc measure combines the metrics view's measures with an arithmetic expression, and you reference it by `name` wherever the widget accepts a measure.

```yaml
- pivot:
    metrics_view: sales_metrics
    row_dimensions:
      - region
    measures:
      - revenue
      - margin_pct
    adhoc_measures:
      - name: margin_pct
        display_name: Margin %
        expression: (revenue - cost) / revenue
        format_preset: percentage
```

In the canvas editor, select **New measure** next to the search box of a widget's measure selector to open the same dialog as in Explore dashboards. Rill writes the definition to the widget's `adhoc_measures`, and the measure selector shows an edit action next to it.

| Property | Description |
|----------|-------------|
| `name` | Required. The name you reference in `measures`, `columns`, or a chart field. It must start with a letter, contain only letters, numbers, and underscores, and not match a dimension or measure in the metrics view. |
| `expression` | Required. An arithmetic expression over the metrics view's measure names. See the [expression reference](/guide/dashboards/explore/adhoc-measures#expression-reference). |
| `display_name` | The label shown in the widget. Defaults to `name`. |
| `format_preset` | One of `humanize` (default), `none`, `currency_usd`, `currency_eur`, or `percentage`. |
| `description` | Text shown in the measure's tooltip instead of the expression. |

Adhoc measures belong to a single widget: to use the same calculation in two widgets, define it in both. When you write `adhoc_measures` by hand, follow the same rules as the editor:

- Reference only measures that don't use a window function, don't have required dimensions, and aren't time-comparison measures.
- Don't end a `name` with a comparison suffix, such as `_prev`, `_delta`, `_delta_perc`, or `_percent_of_total`, and don't include `_rill_` in it.
- Define at most 10 adhoc measures per widget.

For a calculation that many widgets or dashboards share, add a measure to the [metrics view](/developers/build/metrics-view) instead.

## Exact values

Measures that define an [`exact_expression`](/developers/build/metrics-view/measures/exact-measures) are approximate by default and show a `≈` chip next to their name in KPIs, tables, pivots and leaderboards. A chart shows one chip next to its title that covers every measure of the chart. Viewers click a chip to compute that measure, or that chart, exactly in that widget (in a leaderboard widget, in that one leaderboard) until they change the time range, comparison, grain, timezone, filters or tab. Other widgets keep their approximate values until their own chip is clicked. The selection is not part of the URL, so links and scheduled reports of the canvas open approximate. See [Exact values](/guide/dashboards/explore/exact-measures) in the guide for the chip states.

## Navigation

All Data widgets also provide a button to "Go to explore" that can navigate to the Explore dashboard if available.

![Go To Explore](/img/build/dashboard/canvas/go-to-explore.png)