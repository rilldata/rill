---
title: Build Canvas Dashboards
description: Create custom dashboards by assembling visualizations and components
sidebar_label: Canvas Dashboards
sidebar_position: 05
---

While Rill's signature **[Explore dashboards](/developers/build/dashboards/explore)** let you slice, dice, and interact with your data in our suggested layout, **Canvas dashboards** let you define your own visualizations and arrange them into your preferred layout.


Canvas dashboards are built using various components that can display data, create visualizations, and add rich content from independent metrics views. You can create components dynamically through the visual Canvas Dashboard interface or define them in individual YAML files.

## Available Components

Canvas dashboards support five main types of components:

- **[Data components](/developers/build/dashboards/canvas-widgets/data)** - Display structured data and key metrics (KPIs, leaderboards, tables)
- **[Chart components](/developers/build/dashboards/canvas-widgets/chart)** - Create rich visualizations (bar charts, line charts, heat maps, etc.)
- **[Map components](/developers/build/dashboards/canvas-widgets/map)** - Plot measures by location as points or shaded regions
- **[Custom viz components](/developers/build/dashboards/canvas-widgets/custom-viz)** - Reusable charts with params, built from 32 chart types or a Vega-Lite spec
- **[Miscellaneous components](/developers/build/dashboards/canvas-widgets/misc)** - Add text, images, and other content

Each component page shows both the visual result and the corresponding YAML code, making it easy to understand how to implement them in your own dashboards.

For a complete overview of all available components, see our [**Canvas components**](/developers/build/dashboards/canvas-widgets) reference.

## Creating a Canvas Dashboard
### A Visual Editing Experience 

To modify any single widget, click to select it and use the right-hand panel to change its associated properties. Click outside the widget to view global properties associated with the overall Canvas.

![Selected Widget](/img/build/dashboard/canvas/selected-widget.png)


### Filters
Optionally toggle on the **global filter bar** under Canvas properties to give dashboard viewers access to the same time and dimension filters available on Explore dashboards.

![Global Filter Bar](/img/build/dashboard/canvas/global-filter-bar.png)

**Local filters** for a single KPI, Chart, or Table can be separated from the global filters via the "Filters" tab in the properties panel, where you can set filters that are local to just that widget.

Local filters are shown as chips in the widget's header. To keep the filter but hide the chips from viewers, turn off **Show filters on component** in the same "Filters" tab (or set `hide_local_filters: true` in YAML).

To keep a filter in the global filter bar at all times, or to block the canvas until viewers select a value for it, use `filters.pinned` and `filters.required`. See [Pin and require filters](/guide/dashboards/canvas#pin-and-require-filters).


![Local Filters](/img/build/dashboard/canvas/local-filters.png)

### Tab Groups

A tab group shows several sets of rows in one place, one tab at a time. To add one, choose **Tab group** in the add menu between rows, or select **Convert row to tab group** in a component's menu. In YAML, a tab group is an entry in `rows` with `tabs` instead of `items`. See the [`rows`](/reference/project-files/canvas-dashboards#rows) reference.

A tab group is as tall as its active tab, so the content below it moves when a viewer switches to a taller or shorter tab. To keep that content in place, select the tab group and turn on **Equal tab height** in the right-hand panel, or set `equal_height: true` on the group in YAML:

```yaml
rows:
  - name: breakdowns
    equal_height: true
    tabs:
      - label: Overview
        rows: # ...
      - label: Detail
        rows: # ...
```

The group then reserves the height of its tallest tab, and shorter tabs leave blank space at the bottom of the group:

- Charts, tables, pivots, maps and images count with their row height. KPI grids, leaderboards and Markdown grow with their content, and so does a titled widget in a row too short to fit both the widget and its title. The group reserves only their row height, so it can still grow when a viewer opens their tab. A row height that fits their content avoids that.
- Tabs still load their data only when they are opened.
- On narrow screens, where a row stacks its widgets in one column, each tab keeps its own height.
- PDF and Excel exports are not affected, because they place the exported tabs one below the other.

You can move or copy a whole tab group in the visual editor:

- **Move:** Drag the grip handle at the left of the tab strip, or an empty part of the strip, and drop the group between two rows. A tab group can't be dropped inside another tab group or a container.
- **Duplicate:** Open any tab's three-dot menu and select **Duplicate tab group**, or select the tab group and click **Duplicate tab group** in the right-hand panel. The copy, with all its tabs and their rows, is added right below the original and selected.

![A tab's menu with the Duplicate tab group option](/img/build/dashboard/canvas/tab-menu-duplicate-tab-group.png)

![The tab group panel with the Duplicate tab group and Delete tab group buttons](/img/build/dashboard/canvas/tab-group-inspector.png)

The copy gets a name of its own, such as `group-2`, which is its deep-link key in the dashboard URL. You can change it in the **Tab group name** field.

### Containers

A container keeps the rows of one story together, so you can move, copy, delete, and show or hide them as one unit. By default, viewers don't see the container itself: its rows look like any other rows. In the visual editor, a frame with a **Container** label marks it: dashed by default, solid when viewers see the frame too.

In YAML, a container is an entry in `rows` with its own `rows` instead of `items`:

```yaml
rows:
  - name: revenue_story # optional; defaults to container-<index>
    rows:
      - items:
          - kpi_grid:
              metrics_view: orders
              measures: [revenue, margin]
      - items:
          - width: 8
            line_chart: # ...
          - width: 4
            table: # ...
```

Containers are top-level entries that hold plain rows: they can't be placed inside a tab group or another container, and they can't hold tab groups. See the [`rows`](/reference/project-files/canvas-dashboards#rows) reference.

You can also manage containers in the visual editor:

- **Add:** Choose **Container** in the add menu between rows, or select **Wrap row in container** in a component's menu.
- **Fill:** Drag widgets into the container, or click **Add widget to container** in an empty one. Drag them out the same way.
- **Move:** Drag the container by its header and drop it between two rows.
- **Rename:** Click the container's label and change **Container name** in the right-hand panel. Links that set the container's [viewer controls](#links-and-defaults) name it, so after a rename they open without those control values.
- **Frame:** Click the container's label and turn on **Show frame to viewers** in the right-hand panel. Viewers then see a frame around the container's rows. In YAML, set `frame: true` on the container.
- **Duplicate, ungroup or delete:** Open the three-dot menu on the label, or select the container and use the right-hand panel. **Ungroup** removes the container and keeps its rows in place. A container's [viewer controls](#viewer-controls) only apply inside it, so they are removed with it, and the editor asks before it ungroups a container that has them.

The visual editor writes a `name` for every tab group and container. A new one gets a name such as `container-2`. When you edit the layout, each unnamed one gets the name it had by default, such as `group-3`, which comes from its position. A block then keeps its name, and a tab group its deep-link key, wherever you move it.

### Text Size

A canvas draws its text at Rill's standard sizes. To make a dashboard easier to read, for example on a shared screen, choose a larger **Text size**:

- **For the whole canvas:** click outside any widget and set **Text size** in the Canvas properties, or set `text_size` at the top of the YAML.
- **For one widget:** select it and set **Text size** in its properties panel, or set `text_size` in the widget's YAML. A widget's own size takes precedence over the canvas's. Choose **Canvas default** to follow the canvas again.

The sizes are `small`, `medium` (the default), `large` and `xlarge`.

```yaml
type: canvas
text_size: large # every widget on this canvas

rows:
  - items:
      - bar_chart:
          metrics_view: orders_metrics
          text_size: xlarge # this chart only
          # ...
      - table:
          metrics_view: orders_metrics
          text_size: medium # this table keeps the standard size
          # ...
```

| Widget | Text that follows the size |
| --- | --- |
| Charts, including custom charts | Axis labels and titles, legends and data labels |
| Table and pivot | Headers and cells. Rows get taller and columns wider to fit the text. |
| Leaderboard | Headers and rows |
| Markdown | Headings, paragraphs, lists and tables |
| Every widget | Title and description |

A text size multiplies the sizes that Rill and your [theme](/developers/build/dashboards/customization#changing-themes--colors) set: `small` by 0.875, `large` by 1.25 and `xlarge` by 1.5. A chart's own `vl_config` sizes and a custom chart's font sizes are multiplied as well, so a text size works with a theme or a chart's styling instead of replacing it.

KPI cards, map legends, the filter bar and tooltips keep their size. To resize the KPI cards themselves, use the KPI grid's **Size** switcher or set [`kpi_grid.size`](/developers/build/dashboards/canvas-widgets/data#kpi-grid) in YAML. Larger text takes more room: give a row more height if a widget starts to scroll.

### Viewer Controls

:::warning Experimental
Viewer controls are behind the `canvas_controls` [feature flag](/developers/build/project-configuration#feature-flags), and their YAML may still change. With the flag off, controls are hidden and nothing they set applies, their defaults included.
:::

Viewer controls let the people viewing a dashboard change part of it: pick the measures or dimensions a widget shows, filter a dimension, or pick a time range or time grain. A control belongs to one widget, or to a container or a tab, where it applies to every widget inside. Filters and time ranges for the whole canvas stay in the [filter bar](#filters).

#### Let Viewers Pick a Widget's Fields

A field of a widget is either fixed or picked by viewers. To let viewers pick it, select the widget, open the field's menu in the right-hand panel and choose **Let viewers pick…**. The field's input then reads **Viewers pick**. Click it to add the fields to offer, choose the one the widget starts on, and give the control a **Label** if you want one. **Use a fixed field instead** turns it back into a fixed field.

In YAML, this is a `property` control on the widget. `property` names the widget property whose fields viewers can pick, and `options` lists the fields they pick from:

```yaml
rows:
  - items:
      - name: trend # a widget with controls needs a name
        controls:
          - property: y.field
            label: Metric
            options: [revenue, orders, margin]
        line_chart:
          metrics_view: sales
          x:
            field: order_date
            type: temporal
          y:
            field: revenue
            type: quantitative
```

The chart starts on `revenue`, the field it sets in `y.field`. The fields a widget sets must be among the `options`. Up to four options show as buttons, and more as a dropdown; set `display: buttons` or `display: dropdown` to choose, or use **Show as** in the editor. With only one field in `options`, the control isn't shown to viewers. A chart axis that shows several measures can't also have a field picker.

For a property that holds a list of fields, such as the measures of a KPI grid, add `multiple: true`. In the editor, tick the fields that show at the start. Viewers start from those and add or remove options in a dropdown. At least one field stays:

```yaml
rows:
  - items:
      - name: kpis
        controls:
          - property: measures
            label: KPIs
            multiple: true
            options: [revenue, orders, margin]
        kpi_grid:
          metrics_view: sales
          measures: [revenue, orders]
```

A table's or pivot's fields work the same way in YAML. In the editor their chips stay, because the chips hold each column's settings. After **Let viewers pick…**, the chips are the columns on offer, and the eye on each chip sets whether the column shows at the start. A column that viewers add later uses the default label, width and format.

#### Add Filters and Time Controls

A `filter` control lets viewers filter one dimension. A `time` control lets them pick a time range or a time grain. Both work on a widget, a container or a tab:

```yaml
rows:
  - name: by_region # a container
    frame: true
    controls:
      - filter: region
        multiple: true
      - time: range
        options: [P7D, P30D, P90D]
        default: P30D
    rows:
      - items:
          - kpi_grid:
              metrics_view: sales
              measures: [revenue, orders]
```

- A filter control uses the same picker as the filter bar, and applies to the widgets whose metrics view has the dimension. With `multiple: true`, viewers can select several values, exclude values, paste a list with **In List**, or match text with **Contains**. Without it, the control holds one value. A filter control on a dimension listed under [`filters.single_select`](/guide/dashboards/canvas#pin-and-require-filters) holds one value whatever `multiple` says, so it can't set `exclude: true`.
- `options` limits the values a filter control offers and keeps the filter within them: excluding one allowed value leaves the other allowed values. Without `options`, the control offers every value of the dimension. `default` lists the values the filter includes when the dashboard opens, or with `exclude: true` the values it leaves out.
- A time control needs `options`: time ranges for `time: range`, grains such as `day` or `week` for `time: grain`. A time range control uses the filter bar's time range picker with only its options. A range picked in it takes the filter bar's **as of** setting, so "Last 7 days" covers the same days as in the filter bar. A time grain control uses the filter bar's grain picker with only its options, leaving out grains the time range doesn't allow. Without a `default`, widgets keep the time range or grain they'd have without the control until a viewer picks one, and the picker offers **Inherit from canvas** to go back to that.
- Controls that don't fit on one line wrap onto the next.
- The controls of a container or a tab show above its rows. On a container, [`frame: true`](#containers) draws a frame around the controls and the rows, so viewers see which widgets the controls change.
- A canvas or a tab group can't declare `controls`. Use the filter bar, or declare them on each tab.

In the visual editor:

- **Container or tab:** Select **Add control** in the container's three-dot menu or in a tab's menu. A container's first control turns on its [frame](#containers). Turn it off again with **Show frame to viewers**.
- **One widget:** Select **Add control** in the widget's three-dot menu. **Applies to** offers the widget and, if it is in one, its container or tab.

Choose **Filter**, **Time range** or **Time grain** under **Viewers choose**. For a filter, choose the **Dimension to filter**, turn on **Viewers can pick several values** if you want that, and pick any **Allowed values** and **Default** from the dimension's values. **Exclude these values instead** makes the default leave those values out. For a time control, tick the ranges or grains to offer. Then click **Add control**. To edit, reorder or remove controls, select the widget, the container or the tab group and use **Viewer controls** in the right-hand panel. For a tab group, the panel lists the controls of the active tab.

For a control of a container or a tab, the dialog lists the widgets it applies to. Untick a widget to keep it out of the control. In YAML, this is `ignore_controls` on the widget: a list of control names, or `true` for every control of its container or tab. A name that matches no control has no effect.

```yaml
rows:
  - name: by_region
    controls:
      - filter: region
    rows:
      - items:
          - ignore_controls: [region] # always shows every region
            kpi_grid:
              metrics_view: sales
              measures: [revenue]
```

#### How Controls Combine

One rule decides what a widget shows when the same dimension filter, time range or time grain is set in more than one place. The nearest place to the widget that sets it wins:

1. The widget's own control.
2. The control of its container or tab.
3. The filter bar.

A control that is set replaces what the next place sets, for the widgets it applies to. A control that isn't set changes nothing, so its widgets follow the next place. A control with a `default` is set from the start.

For example, the filter bar filters Region to EMEA, and a container has a `filter: region` control. While the control is empty, the container's widgets show EMEA like the rest of the canvas. Once a viewer picks APAC in the control, the container's widgets show APAC and the rest of the canvas still shows EMEA.

A widget's [local dimension filters](#filters) still apply, as they do with the filter bar. A time control that is set also replaces a widget's local time range or grain.

Clicking a value in a widget to filter by it, as in a leaderboard or a pivot, changes the filter control in effect for that widget on the dimension, if there is one, and the filter bar otherwise.

#### Show the Choice in Titles

A widget's `title` and `description` can hold `{control_name}`, which viewers read as what that control currently shows. It works for the widget's own controls and for those of its container or tab. In YAML, quote a string that starts with a brace.

| Control | Reads as |
| --- | --- |
| A field picker | The display names of the picked fields, such as "Orders" or "Orders +1 other" |
| A filter | Its values, such as "EMEA" or "EMEA +2 others", "all except EMEA" when it excludes values, and "containing “east”" when it matches text. When it isn't set, the filter bar's filter on the dimension, or "All" |
| A time range or grain | The picked range or grain, such as "Last 7 days" or "Week". When the control isn't set, the range or grain the widget shows |

A control's name defaults to its `property` with dots replaced by underscores (`y_field`), to the dimension of its `filter`, or to `time_range` or `time_grain`. Set `name` on the control to change it.

Placeholders are filled in the browser from what the viewer picked. They aren't the `{{ }}` templates used elsewhere in Rill, such as in [visibility conditions](#show-content-to-some-viewers-only), so template functions don't work in them. Braces that don't name a control the widget uses are left as written.

This canvas has a framed container with a region filter, and a chart whose measure viewers pick. With **Orders** picked and the filter on EMEA, the chart's title reads "Orders over time" and its description "Region: EMEA":

```yaml
type: canvas
display_name: Sales overview
rows:
  - name: by_region
    frame: true
    controls:
      - filter: region
        multiple: true
    rows:
      - items:
          - name: trend
            controls:
              - property: y.field
                label: Metric
                options: [revenue, orders, margin]
            line_chart:
              metrics_view: sales
              title: "{y_field} over time"
              description: "Region: {region}"
              x:
                field: order_date
                type: temporal
              y:
                field: revenue
                type: quantitative
```

#### Links and Defaults

A control that is off its default adds a parameter to the dashboard URL, so a copied link opens with the same choices:

| Control on | URL parameter |
| --- | --- |
| A widget | `c.<widget name>.<control name>` |
| A container | `c.<container name>.<control name>` |
| A tab | `c.<tab group name>.<tab name>.<control name>` |

A field picker or a time control holds its values separated by commas, such as `c.trend.y_field=orders`. A filter control holds its filter in the filter bar's syntax, such as `c.by_region.region=region IN ('EMEA')`. A link with only control parameters opens on the canvas's defaults with those controls set.

Once a viewer changes a control of a container or a tab, **Reset controls** next to its controls brings back the defaults.

In the editor, **Save as default** also saves the current choices as the controls' defaults:

- **Field picker:** The picked fields become the fields the widget sets in the property.
- **Time control:** The picked range or grain becomes its `default`.
- **Filter control:** The included values become its `default`, and excluded values become its `default` with `exclude: true`. A filter that matches text can't be a `default`, so it isn't saved and stays in the link.

See the [`rows`](/reference/project-files/canvas-dashboards#rows) reference for every property of `controls`.

### Making changes to the YAML 
While we encourage creating Canvas dashboards via the visual editing experience described above, you can always edit the YAML file directly using the code view by toggling the switch next to the filename at the top of the page. Please see our [customization page](/developers/build/dashboards/customization) and [reference documentation](/reference/project-files/canvas-dashboards) for more information.


![Code Toggle](/img/build/dashboard/canvas/code-toggle.png)

:::tip Customize default time ranges
Set project-wide default time ranges and available options for all canvas dashboards.
[Learn more about canvas defaults →](/developers/build/project-configuration#canvas-defaults)
::: 

## Banner

Add a `banner` to show a message above the dashboard, for example to announce a data delay or to link to documentation:

```yaml
banner: "**Heads up:** the March numbers are *preliminary*. See the [release notes](https://example.com/notes)."
```

The banner supports inline markdown: bold, italics, strikethrough, inline code, and links, which open in a new tab. Quote the value so that YAML reads the markdown characters as text. A banner is a single line, so block-level markdown such as headings, lists, and images isn't rendered.

## Default Filters

Dashboard creators can configure default filters to establish a consistent starting point for viewers. Filters are defined as Metrics SQL WHERE expressions, keyed by the metrics view name they apply to.

```yaml
defaults:
  filters:
    # Key is the metrics view name; value is a Metrics SQL WHERE expression
    my_metrics_view: "country IN ('US', 'CA') AND revenue > 1000"
    another_metrics_view: "status = 'active'"
```

This lets you pre-filter data across one or more metrics views used in the canvas, ensuring users begin their analysis with the most relevant context.

For detailed YAML configurations, see the [`defaults`](/reference/project-files/canvas-dashboards#defaults) section in our reference documentation.

## Show Content to Some Viewers Only

Add an `if` condition to a row, tab group, tab, container or component to show it only to some viewers. One canvas can then serve several audiences, such as finance and sales teams, or the basic and premium tiers of an embedded dashboard.

```yaml
rows:
  # Everyone sees the KPIs
  - items:
      - kpi_grid:
          metrics_view: orders
          measures: [total_revenue, order_count]

  # Only members of the finance group see this row
  - if: '{{ has "finance" .user.groups }}'
    items:
      - width: 8
        line_chart:
          metrics_view: orders
          x: { field: order_date, type: temporal }
          y: { field: gross_margin, type: quantitative }
      # Only admins in the finance group see this table
      - width: 4
        if: '{{ .user.admin }}'
        table:
          metrics_view: costs
          columns: [cost_center, total_cost]

  - name: deep_dives
    tabs:
      - label: Pipeline
        if: '{{ has "sales" .user.groups }}'
        rows: # ...
      - label: Cohorts
        # `plan` is a custom attribute, e.g. passed by an embedding app
        if: '{{ eq .user.plan "premium" }}'
        rows: # ...
```

Conditions use the same templating and [user attributes](/developers/build/metrics-view/security#user-attributes) as security policies. A few things to know:

- An element shows only when its own condition and the conditions of the rows, tabs, tab groups and containers holding it are all true. A container's condition is the simplest way to show or hide a whole story.
- Conditions can't reference project variables (`.env`), or the full template data (`.` or `$`) that includes them, since they are evaluated for viewers and the variables commonly hold secrets. The same applies to all canvas component properties, such as Markdown content and chart SQL.
- Built-in attributes (`name`, `email`, `domain`, `groups`, `admin` and `embed`) always resolve, even for an [embedded dashboard](/developers/embed/iframe) that only passes custom attributes. A condition that references a custom attribute the viewer doesn't have is false. To treat a missing attribute as a value instead, use `get`, as in `'{{ ne (get .user "plan") "premium" }}'`.
- When components are hidden, the rest of the row widens to fill it, and rows, tabs and containers left empty disappear.
- Hidden content is removed before the dashboard reaches the viewer, including its components and the conditions themselves. In an embedded dashboard or a public URL that's restricted to the canvas, the viewer also can't query the metrics views that only hidden content uses.
- Hiding content doesn't restrict data elsewhere: a viewer with access to a metrics view can still query it, for example in an Explore dashboard. To restrict data, add a [security policy](/developers/build/metrics-view/security) to the metrics view.
- Public URLs and scheduled reports that run as their creator show what the creator can see.

### Set Conditions in the Visual Editor

To set a component's condition without editing YAML, select the component and fill in **Visible when** at the bottom of the right-hand panel. To set the condition of a tab group or a container, select it and fill in **Visible when** in its panel. Leave a field empty to show the element to everyone. Conditions on rows and tabs are set in YAML.

![The Visible when field in the component panel, set to an admin-only condition](/img/build/dashboard/canvas/visible-when-field.png)

In the editor, you always see the whole canvas. Components that are only shown to some viewers have a crossed-out eye badge in their bottom-right corner. Hover over it to see the conditions that apply, including those inherited from the component's row, tab, tab group or container. A container with a condition shows the same badge on its label.

![A crossed-out eye badge on a canvas component, with a tooltip showing its partners-only condition](/img/build/dashboard/canvas/visibility-badge.png)

### Check What Each Audience Sees

Add [mock users](/developers/build/metrics-view/view-as-user) with the attributes you want to test to `rill.yaml`:

```yaml
mock_users:
  - email: someone@rilldata.com
    name: John Doe
    admin: true
  - email: jane@partnercompany.com
    name: Jane Partner
    groups:
      - partners
```

Then open the dashboard preview, click **View as**, and pick a mock user. **View as** appears when the canvas has `if` conditions, or when a security policy applies to the canvas or its metrics views.

![The View as menu listing two mock users](/img/build/dashboard/canvas/view-as-mock-users.png)

For example, this canvas has a welcome row with `if: '{{ has "partners" .user.groups }}'` and a heatmap with `if: '{{ .user.admin }}'`. Viewing as Jane, who is in the `partners` group, shows the welcome row but not the heatmap. Her KPI grid also has no spend tile, because the metrics view's [security policy](/developers/build/metrics-view/security) hides that measure from partners.

![The canvas viewed as Jane: the partner welcome row and three KPIs, without the heatmap](/img/build/dashboard/canvas/view-as-partner.png)

Viewing as John, an admin outside the `partners` group, shows the heatmap but not the welcome row.

![The canvas viewed as John: four KPIs and the admin-only heatmap, without the partner welcome row](/img/build/dashboard/canvas/view-as-admin.png)

## Example Canvas Dashboards

Here are a few deployed examples of Canvas dashboards that you can check out!

- **[E-commerce demo dashboard](https://ui.rilldata.com/demo/ezcommerce-demo/canvas/canvas)**
- **[Programmatic advertising demo dashboard](https://ui.rilldata.com/demo/rill-openrtb-prog-ads/canvas/executive_overview)**
- **[New York City demo dashboard](https://ui.rilldata.com/demo/nyc-canvas-jam/canvas/scorecard%20canvas)**
- **[NYC party demo dashboard 🎉](https://ui.rilldata.com/demo/nyc-canvas-jam/canvas/Leaderboard)**

