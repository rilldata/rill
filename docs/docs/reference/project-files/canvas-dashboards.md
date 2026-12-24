---
note: GENERATED. DO NOT EDIT.
title: Canvas Dashboard YAML
sidebar_position: 35
---

Canvas dashboards provide a flexible way to create custom dashboards with drag-and-drop components.

## Properties

### `type`

_[string]_ - Refers to the resource type and must be `canvas` _(required)_

### `display_name`

_[string]_ - Refers to the display name for the canvas

### `title`

_[string]_ - Deprecated: use display_name instead. Refers to the display name for the canvas

### `banner`

_[string]_ - Refers to the custom banner displayed in the header of a Canvas dashboard. Supports inline markdown (bold, italics, strikethrough, inline code and links).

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

### `rows`

_[array of object]_ - Refers to all of the rows displayed on the Canvas. Each entry is a plain row (with `items`), a tab group (with `tabs`) or a container (with `rows`), and sets only one of them.

  - **`equal_height`** - _[boolean]_ - If `true`, the tab group reserves the height of its tallest tab, so the content below it stays in place when a viewer switches tabs. Widgets that grow with their content (KPI grids, leaderboards and Markdown) count with their row height only, so the group can still grow when their tab is opened. Has no effect on narrow screens, where rows stack in one column, or in PDF and Excel exports. Defaults to `false`. Only used for tab-group entries.

  - **`height`** - _[string]_ - Height of the row in px, such as `240px`. Without it, each component takes its default height (300px for a table, 224px for a pivot). A row height below a component's minimum has no effect on it; a table or pivot can go down to 114px, plus the height of its title, description and local filter chips (174px with only a title).

  - **`if`** - _[string, boolean]_ - Condition that decides who sees this element, for example `'{{ has "finance" .user.groups }}'`. It uses the same templating and expression syntax as a security policy's `access`.
  The element is only shown to viewers for whom it evaluates to true. Built-in attributes (`name`, `email`, `domain`, `groups`, `admin`, `embed`) always resolve; a condition that references a custom attribute the viewer doesn't have is false.


  - **`items`** - _[array of object]_ - List of components to display in the row

    - **`component`** - _[string]_ - Name of a component defined in its own file (`type: component`), such as a [custom viz](/developers/build/dashboards/canvas-widgets/custom-viz). Bind its declared params with `params`.
    Each resource file is limited to 512 KB, so keeping a large chart in a component file also keeps the canvas file small; see [Move a Large Chart Out of the Canvas File](/developers/build/dashboards/canvas-widgets/custom-viz#move-a-large-chart-out-of-the-canvas-file).
    To define a widget inline instead, leave out `component` and add a key named after the component type, with the widget's properties as its value. Each component type has its own set of properties.
    Available component types:
    
        - **markdown** - Text component, uses markdown formatting
        - **kpi_grid** - KPI component, similar to TDD in Rill Explore, display quick KPI charts
        - **stacked_bar_normalized** - Bar chart normalized to 100% values
        - **line_chart** - Normal Line chart
        - **bar_chart** - Normal Bar chart
        - **stacked_bar** - Stacked Bar chart
        - **area_chart** - Line chart with area
        - **image** - Provide a URL to embed into the canvas dashboard
        - **table** - Similar to Pivot table, add dimensions and measures to visualize your data
        - **heatmap** - Heat Map chart to visualize distribution of data
        - **donut_chart** - Donut or Pie chart to display sums of total
        - **map** - Map of points or regions, colored and sized by measures


    - **`params`** - _[object]_ - Values bound to the referenced component's declared params. Only valid together with `component`. Values must be scalars.

    - **`width`** - _[string, integer]_ - Width of the component (can be a number or string with unit)

    - **`if`** - _[string, boolean]_ - Condition that decides who sees this element, for example `'{{ has "finance" .user.groups }}'`. It uses the same templating and expression syntax as a security policy's `access`.
    The element is only shown to viewers for whom it evaluates to true. Built-in attributes (`name`, `email`, `domain`, `groups`, `admin`, `embed`) always resolve; a condition that references a custom attribute the viewer doesn't have is false.


    - **`name`** - _[string]_ - Stable identifier of the item, used in the URL keys of its controls. Required when the item declares `controls`. Must be unique among the items, tab groups and containers of the canvas.

    - **`controls`** - _[array of object]_ - Viewer controls: settings that viewers can change. A control applies to the item it is declared on,
    or to every item in the container or tab it is declared on.
    When the same thing is set at several levels, the nearest level wins. An item's own control replaces a control of its container or tab that changes the same thing,
    and a control that is set replaces what the filter bar sets for the same dimension, time range or time grain. A control that isn't set changes nothing.
    A level can declare only one control per target, e.g. one `time: range` control.
    Controls cannot be declared on the canvas itself (use the filter bar), on a tab group (declare them on its tabs) or on a plain row.


      - **`property`** - _[string]_ - A property of the item's component whose field (or fields, with `multiple`) viewers choose, such as `measures` or `y.field`. Only valid on an item. Viewers start from the fields the item sets there, which must be among the `options`.

      - **`filter`** - _[string]_ - A dimension that viewers can filter, with the same picker as the filter bar. Applies to items whose metrics view has the dimension. With `multiple`, viewers can also exclude values, paste a list of values or match text.

      - **`time`** - _[string]_ - Lets viewers pick the time range or the time grain of the affected items. Without a `default`, the items keep the time range or grain they would have without the control until a viewer picks one.

      - **`name`** - _[string]_ - Identifier of the control, used in its URL key. Defaults to the target (the dimension name, or the property with `.` replaced by `_`), `time_range` or `time_grain`.

      - **`label`** - _[string]_ - Label shown next to the control.

      - **`display`** - _[string]_ - How viewers pick the field of a `property` control without `multiple`. By default, up to four options show as buttons and more as a dropdown.

      - **`options`** - _[array of string]_ - Values viewers can choose from. Required for `property` (measure or dimension names of the item's metrics view) and `time` (time ranges or time grains). For `filter`, an optional list that limits the values on offer and keeps the filter within them; by default every value of the dimension is offered.

      - **`default`** - _[oneOf]_ - Default value or values. Only for `filter` (the values to include, or to exclude with `exclude`) and `time`; the default of a `property` control is what the item sets in the property. Several values need `multiple`.

        - **option 1** - _[string]_ - (no description)

        - **option 2** - _[array of string]_ - (no description)

      - **`exclude`** - _[boolean]_ - Makes the `default` of a `filter` control the values to exclude instead of the values to include. Needs `default` and `multiple`.

      - **`multiple`** - _[boolean]_ - Lets viewers select several values. Only for `filter` and `property`. A `filter` control without it holds one value. A `property` control needs it when the property holds a list of fields, such as `measures`, and cannot set it when the property holds a single field.

    - **`ignore_controls`** - _[oneOf]_ - Set to `true` to keep this item unaffected by every control declared on its container or tab, or list the names of the controls to ignore. The item's own controls always apply. A name that matches no control of the container or tab has no effect.

      - **option 1** - _[boolean]_ - (no description)

      - **option 2** - _[array of string]_ - (no description)

  - **`controls`** - _[array of object]_ - Viewer controls: settings that viewers can change. A control applies to the item it is declared on,
  or to every item in the container or tab it is declared on.
  When the same thing is set at several levels, the nearest level wins. An item's own control replaces a control of its container or tab that changes the same thing,
  and a control that is set replaces what the filter bar sets for the same dimension, time range or time grain. A control that isn't set changes nothing.
  A level can declare only one control per target, e.g. one `time: range` control.
  Controls cannot be declared on the canvas itself (use the filter bar), on a tab group (declare them on its tabs) or on a plain row.


    - **`property`** - _[string]_ - A property of the item's component whose field (or fields, with `multiple`) viewers choose, such as `measures` or `y.field`. Only valid on an item. Viewers start from the fields the item sets there, which must be among the `options`.

    - **`filter`** - _[string]_ - A dimension that viewers can filter, with the same picker as the filter bar. Applies to items whose metrics view has the dimension. With `multiple`, viewers can also exclude values, paste a list of values or match text.

    - **`time`** - _[string]_ - Lets viewers pick the time range or the time grain of the affected items. Without a `default`, the items keep the time range or grain they would have without the control until a viewer picks one.

    - **`name`** - _[string]_ - Identifier of the control, used in its URL key. Defaults to the target (the dimension name, or the property with `.` replaced by `_`), `time_range` or `time_grain`.

    - **`label`** - _[string]_ - Label shown next to the control.

    - **`display`** - _[string]_ - How viewers pick the field of a `property` control without `multiple`. By default, up to four options show as buttons and more as a dropdown.

    - **`options`** - _[array of string]_ - Values viewers can choose from. Required for `property` (measure or dimension names of the item's metrics view) and `time` (time ranges or time grains). For `filter`, an optional list that limits the values on offer and keeps the filter within them; by default every value of the dimension is offered.

    - **`default`** - _[oneOf]_ - Default value or values. Only for `filter` (the values to include, or to exclude with `exclude`) and `time`; the default of a `property` control is what the item sets in the property. Several values need `multiple`.

      - **option 1** - _[string]_ - (no description)

      - **option 2** - _[array of string]_ - (no description)

    - **`exclude`** - _[boolean]_ - Makes the `default` of a `filter` control the values to exclude instead of the values to include. Needs `default` and `multiple`.

    - **`multiple`** - _[boolean]_ - Lets viewers select several values. Only for `filter` and `property`. A `filter` control without it holds one value. A `property` control needs it when the property holds a list of fields, such as `measures`, and cannot set it when the property holds a single field.

  - **`frame`** - _[boolean]_ - Shows viewers a frame around the container's controls and rows, so they can see what the controls apply to. Defaults to `false`. Only valid for a container entry.

  - **`name`** - _[string]_ - Stable identifier for a tab group or a container; a tab group also uses it as its deep-link URL key. Defaults to `group-<index>` for a tab group and `container-<index>` for a container if omitted. Names must be unique among the tab groups and containers of the canvas. Only used for tab-group and container entries.

  - **`tabs`** - _[array of object]_ - Makes this entry a tab group instead of a plain row. Only the active tab's rows render; tabs cannot be nested.

    - **`label`** - _[string]_ - User-facing tab label shown on the tab.

    - **`name`** - _[string]_ - Stable identifier used as the tab's deep-link URL key. Defaults to a slug of the label if omitted.

    - **`if`** - _[string, boolean]_ - Condition that decides who sees this element, for example `'{{ has "finance" .user.groups }}'`. It uses the same templating and expression syntax as a security policy's `access`.
    The element is only shown to viewers for whom it evaluates to true. Built-in attributes (`name`, `email`, `domain`, `groups`, `admin`, `embed`) always resolve; a condition that references a custom attribute the viewer doesn't have is false.


    - **`controls`** - _[array of object]_ - Viewer controls: settings that viewers can change. A control applies to the item it is declared on,
    or to every item in the container or tab it is declared on.
    When the same thing is set at several levels, the nearest level wins. An item's own control replaces a control of its container or tab that changes the same thing,
    and a control that is set replaces what the filter bar sets for the same dimension, time range or time grain. A control that isn't set changes nothing.
    A level can declare only one control per target, e.g. one `time: range` control.
    Controls cannot be declared on the canvas itself (use the filter bar), on a tab group (declare them on its tabs) or on a plain row.


      - **`property`** - _[string]_ - A property of the item's component whose field (or fields, with `multiple`) viewers choose, such as `measures` or `y.field`. Only valid on an item. Viewers start from the fields the item sets there, which must be among the `options`.

      - **`filter`** - _[string]_ - A dimension that viewers can filter, with the same picker as the filter bar. Applies to items whose metrics view has the dimension. With `multiple`, viewers can also exclude values, paste a list of values or match text.

      - **`time`** - _[string]_ - Lets viewers pick the time range or the time grain of the affected items. Without a `default`, the items keep the time range or grain they would have without the control until a viewer picks one.

      - **`name`** - _[string]_ - Identifier of the control, used in its URL key. Defaults to the target (the dimension name, or the property with `.` replaced by `_`), `time_range` or `time_grain`.

      - **`label`** - _[string]_ - Label shown next to the control.

      - **`display`** - _[string]_ - How viewers pick the field of a `property` control without `multiple`. By default, up to four options show as buttons and more as a dropdown.

      - **`options`** - _[array of string]_ - Values viewers can choose from. Required for `property` (measure or dimension names of the item's metrics view) and `time` (time ranges or time grains). For `filter`, an optional list that limits the values on offer and keeps the filter within them; by default every value of the dimension is offered.

      - **`default`** - _[oneOf]_ - Default value or values. Only for `filter` (the values to include, or to exclude with `exclude`) and `time`; the default of a `property` control is what the item sets in the property. Several values need `multiple`.

        - **option 1** - _[string]_ - (no description)

        - **option 2** - _[array of string]_ - (no description)

      - **`exclude`** - _[boolean]_ - Makes the `default` of a `filter` control the values to exclude instead of the values to include. Needs `default` and `multiple`.

      - **`multiple`** - _[boolean]_ - Lets viewers select several values. Only for `filter` and `property`. A `filter` control without it holds one value. A `property` control needs it when the property holds a list of fields, such as `measures`, and cannot set it when the property holds a single field.

    - **`rows`** - _[array of object]_ - Plain rows (with `items`) shown when this tab is active. Tab rows cannot themselves contain `tabs` or `rows`.

      - **`height`** - _[string]_ - Height of the row in px, such as `240px`. Without it, each component takes its default height (300px for a table, 224px for a pivot). A row height below a component's minimum has no effect on it; a table or pivot can go down to 114px, plus the height of its title, description and local filter chips (174px with only a title).

      - **`if`** - _[string, boolean]_ - Condition that decides who sees this element, for example `'{{ has "finance" .user.groups }}'`. It uses the same templating and expression syntax as a security policy's `access`.
      The element is only shown to viewers for whom it evaluates to true. Built-in attributes (`name`, `email`, `domain`, `groups`, `admin`, `embed`) always resolve; a condition that references a custom attribute the viewer doesn't have is false.


      - **`items`** - _[array]_ - List of components to display in the row

  - **`rows`** - _[array of object]_ - Makes this entry a container of rows instead of a plain row. A container keeps related rows together; viewers see its rows as plain rows, unless `frame` is set. The container's `if` and `controls` apply to everything inside it. Containers hold plain rows (with `items`) and cannot be nested inside a tab or another container.

    - **`height`** - _[string]_ - Height of the row in px, such as `240px`. Without it, each component takes its default height (300px for a table, 224px for a pivot). A row height below a component's minimum has no effect on it; a table or pivot can go down to 114px, plus the height of its title, description and local filter chips (174px with only a title).

    - **`if`** - _[string, boolean]_ - Condition that decides who sees this element, for example `'{{ has "finance" .user.groups }}'`. It uses the same templating and expression syntax as a security policy's `access`.
    The element is only shown to viewers for whom it evaluates to true. Built-in attributes (`name`, `email`, `domain`, `groups`, `admin`, `embed`) always resolve; a condition that references a custom attribute the viewer doesn't have is false.


    - **`items`** - _[array]_ - List of components to display in the row

### `max_width`

_[integer]_ - Max width in pixels of the canvas

### `gap_x`

_[integer]_ - Horizontal gap in pixels of the canvas

### `gap_y`

_[integer]_ - Vertical gap in pixels of the canvas

### `text_size`

_[string]_ - Size of the text in the canvas's components: chart axes, legends and data labels, table and pivot cells, leaderboards, markdown, and component titles. One of `small`, `medium`, `large` or `xlarge`. Defaults to `medium`.
Each size multiplies the sizes that Rill and the theme set, so it works with a theme's fonts. A component's own `text_size` takes precedence. KPI cards, map legends, the filter bar and tooltips keep their size.


### `filters`

_[object]_ - Indicates if filters should be enabled for the canvas.

  - **`enable`** - _[boolean]_ - Toggles filtering functionality for the canvas dashboard.

  - **`pinned`** - _[array of string]_ - Dimension or measure names to pin in the filter bar. Pinned filters stay visible even when they have no value, and viewers cannot remove them. The filter bar shows them in the order listed.

  - **`required`** - _[array of string]_ - Dimension or measure names that must have a value before the canvas renders. Required filters are implicitly pinned, and come before the pinned filters in the order listed; to place a required filter among the pinned ones, list it under `pinned` as well. Each name must be a dimension or measure on a metrics view referenced by the canvas.

  - **`single_select`** - _[array of string]_ - Dimension names whose filter holds one value at a time. Picking a value replaces the current one, and viewers cannot exclude values or match on text. Combine with `required` and a default value in `defaults.filters` so a value is always set. Each name must be a dimension on a metrics view referenced by the canvas.

### `allow_custom_time_range`

_[boolean]_ - Defaults to true. When set to false, hides the ability to set a custom time range for the user.

### `allow_filter_add`

_[boolean]_ - Whether users can add new filters to the canvas dashboard.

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

When `defaults.comparison_mode` is `time`, the canvas opens with the first `comparison_offsets` entry declared for the default time range, or for the first entry in this list when `defaults.time_range` is not set. Only comparison aliases such as `rill-PW`, `rill-PM` and `rill-PY` are used for this default; other offsets are skipped. If none is declared, the default comparison is derived from the default time range. The comparison menu still lists every option.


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

### `defaults`

_[object]_ - Defines the defaults YAML struct.
  ```yaml
  defaults:
    time_range: P1M
    comparison_mode: dimension # time, none
    comparison_dimension: filename
    filters:
      metrics_view_name: "dimension_name = 'value' AND measure_name > 1000"
  ```


  - **`time_range`** - _[string]_ - Refers to the default time range shown when a user initially loads the dashboard. Any [time range syntax](/reference/time-syntax) expression, including legacy ISO 8601 durations and `rill-` keywords.

  - **`comparison_mode`** - _[string]_ - Controls how to compare current data with historical or categorical baselines. Options: `none` (no comparison), `time` (compares with past based on default_time_range), `dimension` (compares based on comparison_dimension values)

  - **`comparison_dimension`** - _[string]_ - For dimension mode, specify the comparison dimension by name.

  - **`filters`** - _[object]_ - Default filter expressions keyed by metrics view name. Each value is a Metrics SQL WHERE expression.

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

### `security`

_[object]_ - Defines [security rules and access control policies](/developers/build/metrics-view/security) for dashboards (without row filtering)

  - **`access`** - _[oneOf]_ - Expression indicating if the user should be granted access to the dashboard. If not defined, it will resolve to false and the dashboard won't be accessible to anyone. Needs to be a valid SQL expression that evaluates to a boolean.

    - **option 1** - _[string]_ - SQL expression that evaluates to a boolean to determine access

    - **option 2** - _[boolean]_ - Direct boolean value to allow or deny access

### `variables`

_[array of object]_ - Variables that can be used in the canvas

  - **`name`** - _[string]_ - Unique identifier for the variable _(required)_

  - **`type`** - _[string]_ - Data type of the variable (e.g., string, number, boolean) _(required)_

  - **`value`** - _[string, number, boolean, object, array]_ - Default value for the variable. Can be any valid JSON value type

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
