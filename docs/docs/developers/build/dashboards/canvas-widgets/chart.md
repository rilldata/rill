---
title: "Chart Widgets"
sidebar_label: "Chart"
sidebar_position: 10
---

import ImageCodeToggle from '@site/src/components/ImageCodeToggle';

Chart widgets in Rill Canvas allow you to visualize your data in various formats. You can create charts dynamically in the Canvas Dashboard or through individual component files. For more information, refer to our [Components reference doc](/reference/project-files/component).

## Bar Chart

Bar charts are ideal for comparing values across different categories.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/bar.png"
  imageAlt="Bar chart example showing sales data"
  code={`- bar_chart:
      metrics_view: bids_metrics
      color: primary
      x:
        field: advertiser_name
        limit: 20
        showNull: true
        type: nominal
        sort: -y
      y:
        field: total_bids
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
         
/>

### Horizontal Bar Chart

`x` and `y` always name the field drawn on that axis. To draw the bars from left to right, which works well for long category labels or many categories, put the measure on `x` and the dimension on `y`. Sort values refer to axes, so `sort: -x` on `y` orders the categories by the measure. The same layout works for `stacked_bar` and `stacked_bar_normalized`; line and area charts always keep the dimension on `x`.

```yaml
- bar_chart:
    metrics_view: bids_metrics
    color: primary
    x:
      field: total_bids
      type: quantitative
      zeroBasedOrigin: true
    y:
      field: advertiser_name
      limit: 20
      type: nominal
      sort: -x
```

### Axis label orientation

Category labels on the x-axis are laid out automatically: they stay upright when they fit, tilt to 45° when they do not, and only turn vertical when the chart is too narrow for angled text. Long labels are shortened with an ellipsis; hovering a bar shows the full value in its tooltip. To force an orientation, choose **Label orientation** in the field settings or set `labelAngle` on the `x` field to `0` (horizontal), `-45` (angled) or `-90` (vertical).

## Line Chart

Line charts are perfect for showing trends over time.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/line.png"
  imageAlt="Line chart example showing revenue trends"
  code={`- line_chart:
      metrics_view: bids_metrics
      color:
        field: device_os
        limit: 3
        type: nominal
      x:
        field: __time
        limit: 20
        sort: -y
        type: temporal
      y:
        field: total_bids
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
/>

## Stacked Area Chart

Area charts show the magnitude of change over time with filled areas.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/stacked-area.png"
  imageAlt="Area chart showing filled areas over time"
  code={`- area_chart:
      color:
        field: app_or_site
        type: nominal
      metrics_view: auction_metrics
      x:
        field: __time
        limit: 20
        showNull: true
        type: temporal
      y:
        field: requests
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
/>

## Stacked Bar Chart

Stacked bar charts show multiple data series stacked on top of each other.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/stacked-bar.png"
  imageAlt="Stacked bar chart showing multiple measures"
  code={`- stacked_bar:
      color:
        field: rill_measures
        legendOrientation: top
        type: value
      metrics_view: bids_metrics
      x:
        field: __time
        limit: 20
        type: temporal
      y:
        field: clicks
        fields:
          - video_starts
          - video_completes
          - ctr
          - clicks
          - ecpm
          - impressions
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
/>

## Stacked Bar Normalized

Normalized stacked bars show proportions instead of absolute values.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/stacked-bar-normalized.png"
  imageAlt="Normalized stacked bar chart showing proportions"
  code={`- stacked_bar_normalized:
      color:
        field: username
        limit: 3
        type: nominal
      metrics_view: rill_commits_metrics
      x:
        field: date
        limit: 20
        type: temporal
      y:
        field: number_of_commits
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
/>

## Donut Chart

Donut charts display data as segments of a circle with a hollow center.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/donut.png"
  imageAlt="Donut chart showing data segments"
  code={`- donut_chart:
      color:
        field: username
        limit: 20
        type: nominal
      innerRadius: 50
      measure:
        field: number_of_commits
        type: quantitative
      metrics_view: rill_commits_metrics`}
  codeLanguage="yaml"
/>

## Funnel Chart

Funnel charts show the flow through a process with decreasing/increasing values at each stage. 

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/funnel.png"
  imageAlt="Funnel chart showing process flow"
  code={`- funnel_chart:
      color: stage
      measure:
        field: total_users_measure
        type: quantitative
      metrics_view: Funnel_Dataset_metrics
      mode: width
      stage:
        field: stage
        limit: 15
        type: nominal`}
  codeLanguage="yaml"
/>

## Heat Map

Heat maps visualize data density using color intensity across two dimensions.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/heatmap.png"
  imageAlt="Heat map showing data density"
  code={`- heatmap:
      color:
        field: total_bids
        type: quantitative
      metrics_view: bids_metrics
      x:
        field: day
        limit: 10
        type: nominal
        sort:
          - Sunday
          - Monday
          - Tuesday
          - Wednesday
          - Thursday
          - Friday
          - Saturday
      y:
        field: hour
        limit: 24
        type: nominal
        sort: y`}
  codeLanguage="yaml"
/>

## Combo Chart

Combo charts combine different chart types (like bars and lines) in a single visualization.

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/combo.png"
  imageAlt="Combo chart combining bars and lines"
  code={`- combo_chart:
      color:
        field: measures
        legendOrientation: top
        type: value
      metrics_view: auction_metrics
      x:
        field: __time
        limit: 20
        type: temporal
      y1:
        field: 1d_qps
        mark: bar
        type: quantitative
        zeroBasedOrigin: true
      y2:
        field: requests
        mark: line
        type: quantitative
        zeroBasedOrigin: true`}
  codeLanguage="yaml"
/>

## Scatter Plot

Scatter plots visualize the relationship between two measures, with each point representing a data value. Points can be colored by a dimension and optionally sized by a measure. Scatter plots support interactive zooming and panning.

**Interactive Controls:**
- **Shift + Drag**: Pan the plot
- **Scroll Wheel**: Zoom in/out
- **Double-click**: Reset zoom and pan to default view

<ImageCodeToggle
  image="/img/build/dashboard/canvas/components/scatter-plot.png"
  imageAlt="Scatter plot showing relationship between two measures"
  code={`- scatter_plot:
      metrics_view: bids_metrics
      x:
        field: total_bids
        type: quantitative
        zeroBasedOrigin: false
      y:
        field: total_clicks
        type: quantitative
        zeroBasedOrigin: false
      dimension:
        field: advertiser_name
        limit: 10
        type: nominal
      size:
        field: total_impressions
        type: quantitative
      color:
        field: device_os
        limit: 5
        type: nominal
        legendOrientation: top`}
  codeLanguage="yaml"
/>

## Legends

A chart that splits a measure by a dimension, or draws several measures, shows a legend. Set `legendOrientation` on the `color` field to `top`, `bottom`, `left`, `right` or `none` to place or hide it; charts put it at the top by default, and donut charts and heat maps at the right.

The legend is laid out to fit the widget, and follows it as the widget is resized:

- Above or below the chart, the entries wrap to the chart's width and take up to about a third of its height, or six entries where a narrow chart holds fewer than that. Labels are shown in full where every entry fits, and are cut at 140px where they don't.
- Beside the chart, the entries are listed in one column as tall as the chart, with labels cut so that the legend takes up to about a third of the chart's width, and at 140px at most.
- When the entries don't all fit, the legend ends with the number left out, such as `…12 entries`. Enlarge the widget, or lower the `limit` on the `color` field, to see them all.

The legend of a measure, such as a heat map's colors, shows its values in the measure's format.

## Data Labels

Data labels print each value on the chart, so readers do not have to hover to see it. Turn on **Data labels** in the chart's settings, or set `show_data_labels: true`:

```yaml
- bar_chart:
    metrics_view: bids_metrics
    show_data_labels: true
    color: primary
    x:
      field: advertiser_name
      limit: 20
      type: nominal
      sort: -y
    y:
      field: total_bids
      type: quantitative
      zeroBasedOrigin: true
```

Labels use the measure's own format (`format_preset` or `format_d3`), the same as the axis and the tooltip. Where they are drawn depends on the chart:

| Chart | Label | Placement |
| --- | --- | --- |
| `bar_chart` | Measure value | Above each bar, or below it for a negative value. On a horizontal bar chart, to the right of each bar, or to its left for a negative value. A bar that reaches the edge of the chart has its label inside its end |
| `stacked_bar` | Segment value | Inside each segment |
| `stacked_bar_normalized` | Segment share, such as `42%` | Inside each segment |
| `line_chart` | Point value | Next to each point, in the line's color when the chart has several lines |
| `area_chart` | Point value | Inside each series' band, or above the line when there is one series |
| `combo_chart` | Value of each measure | Above the bars and next to the line's points |
| `heatmap` | Cell value | Inside each cell |

A label is only drawn where it fits. Labels do not cover each other or a line, a label above a bar does not cover another bar, and a label inside a segment or band needs it to be large enough to hold the text. On a dense chart some values therefore have no label: categories keep the labels of their largest values, and time series keep the most recent ones. Every value is still available in the tooltip.

On a combo chart the line runs across the bars, so its labels are outlined to stay readable on top of them. When a comparison period is shown, only the current period is labeled.

Data labels are off unless a chart asks for them: a chart without `show_data_labels` in its YAML has none, and new charts start without it. To turn the labels off again, switch **Data labels** off in the chart's settings or remove the key.

Donut charts have their own `labels` setting with options for slices:

```yaml
- donut_chart:
    metrics_view: rill_commits_metrics
    labels:
      show: true
      format: percent # or value
      threshold: 5 # hide labels of slices below 5% of the total
    color:
      field: username
      limit: 20
      type: nominal
    innerRadius: 50
    measure:
      field: number_of_commits
      type: quantitative
```
