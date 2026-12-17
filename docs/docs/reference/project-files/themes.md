---
note: GENERATED. DO NOT EDIT.
title: Theme YAML
sidebar_position: 40
---

In your Rill project directory, create a `<theme_name>.yaml` file in any directory containing `type: theme`. Rill will automatically ingest the theme next time you run `rill start` or deploy to Rill Cloud.

To apply that theme to a dashboard, add `theme: <name of theme>` to the YAML file for that dashboard.


## Properties

### `type`

_[string]_ - Refers to the resource type and must be `theme` _(required)_

### `colors`

_[object]_ - Color palette for the theme

  - **`primary`** - _[string]_ - Primary color

  - **`secondary`** - _[string]_ - Secondary color

### `light`

_[object]_ - Light theme color configuration

  - **`primary`** - _[string]_ - Primary color for light theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`secondary`** - _[string]_ - Secondary color for light theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`kpi-positive`** - _[string]_ - Color for positive KPI delta values in light theme. Defaults to fg-secondary (gray).

  - **`kpi-negative`** - _[string]_ - Color for negative KPI delta values in light theme. Defaults to red.

  - **`variables`** - _[object]_ - CSS variables for the light theme, as a map from variable name to value. See [Variables](/reference/project-files/themes#variables) for the supported names. A variable can also be set directly in `light`, next to `primary`; if it is set in both places, the value under `variables` is used.

### `dark`

_[object]_ - Dark theme color configuration

  - **`primary`** - _[string]_ - Primary color for dark theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`secondary`** - _[string]_ - Secondary color for dark theme. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`kpi-positive`** - _[string]_ - Color for positive KPI delta values in dark theme. Defaults to fg-secondary (gray).

  - **`kpi-negative`** - _[string]_ - Color for negative KPI delta values in dark theme. Defaults to red.

  - **`variables`** - _[object]_ - CSS variables for the dark theme, as a map from variable name to value. See [Variables](/reference/project-files/themes#variables) for the supported names. A variable can also be set directly in `dark`, next to `primary`; if it is set in both places, the value under `variables` is used.

### `font`

_[object]_ - Font for the text of the dashboard, including its charts, filter bar and AI panel. Rill Cloud's own navigation outside the dashboard keeps Rill's font.

  - **`family`** - _[string]_ - A single font family name such as `Brand Sans`, or a generic family such as `system-ui`. Rill falls back to its default font while the font loads or if it is unavailable. _(required)_

  - **`files`** - _[array of object]_ - Font files that provide the family. Without files, the font must be installed on the viewer's device.

    - **`path`** - _[string]_ - Path of a `.woff2`, `.woff`, `.ttf` or `.otf` file, relative to the project root. It must be inside the project's `public` folder (or another of the `public_paths` in `rill.yaml`). _(required)_

    - **`weight`** - _[string, integer]_ - Font weight the file provides, from 1 to 1000. Use a range such as `100 900` for a variable font. Defaults to `400`.

    - **`style`** - _[string]_ - Font style the file provides. Defaults to `normal`.

### `chrome`

_[object]_ - Border and font tokens for the dashboard's chrome, which is the navigation bar of an embedded dashboard, the filter bar, the filter pills and the AI panel. Their colors are set in `light` and `dark`.

  - **`border_width`** - _[string, integer]_ - Width of the chrome's borders, from `0px` to `8px`. Defaults to `1px`.

  - **`font_size`** - _[string, integer]_ - Font size of the chrome's labels, from `10px` to `20px`. Defaults to each label's own size.

  - **`font_weight`** - _[string, integer]_ - Font weight of the chrome's labels, from 100 to 900. Defaults to each label's own weight.

### `chart`

_[object]_ - Styling for charts. It applies to built-in canvas charts, to Vega-Lite charts and to custom charts. Properties set directly under `chart` apply in light and dark mode; `light` and `dark` override them for one mode. Anything left unset keeps Rill's default. A chart's own settings, such as a Vega-Lite spec's `config`, take precedence.

  - **`extends`** - _[string]_ - Name of a theme preset that ships with Flint, the compiler behind custom charts, to start from (for example `economist`, `nyt`, `swiss`, `material`). Only custom charts have presets; built-in and Vega-Lite charts ignore this property. The other `chart` properties override the preset.

  - **`font_family`** - _[string]_ - CSS font family for all chart text, for example `"IBM Plex Sans, sans-serif"`. Defaults to the theme's `font`; another family must be available in the viewer's browser.

  - **`text`** - _[object]_ - Size, weight and color of chart text, by the role the text plays.

    - **`title`** - _[object]_ - Titles drawn inside a chart, such as the `title` of a Vega-Lite spec. A canvas widget's own title is not part of the chart.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

    - **`axis_label`** - _[object]_ - Axis tick labels and facet labels.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

    - **`axis_title`** - _[object]_ - Axis titles and facet titles.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

    - **`legend_label`** - _[object]_ - Legend entries.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

    - **`legend_title`** - _[object]_ - Legend titles.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

    - **`value_label`** - _[object]_ - Values printed on or beside marks.

      - **`size`** - _[number]_ - Font size in pixels.

      - **`weight`** - _[integer, string]_ - Font weight, as a multiple of 100 from 100 to 900 or a name (`thin`, `extralight`, `light`, `regular`, `medium`, `semibold`, `bold`, `extrabold`, `black`).

      - **`color`** - _[string]_ - Text color. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`grid`** - _[object]_ - Gridlines.

    - **`measure`** - _[boolean]_ - Whether to draw the gridlines that values are read off, which run across the measure axis.

    - **`category`** - _[boolean]_ - Whether to draw the gridlines across the category or time axis.

    - **`style`** - _[string]_ - Line style, one of `solid`, `dashed` or `dotted`.

    - **`dash`** - _[array of number]_ - Alternating dash and gap lengths in pixels, for example `[4, 2]`. Overrides the dash pattern of `style`.

    - **`width`** - _[number]_ - Stroke width in pixels.

    - **`color`** - _[string]_ - Color of the gridlines. Can have any hex, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or hsl() formats.

  - **`axis`** - _[object]_ - Axis lines and tick marks. Axis text is styled under `text`.

    - **`line`** - _[boolean]_ - Whether to draw the axis line.

    - **`line_width`** - _[number]_ - Stroke width of the axis line in pixels.

    - **`ticks`** - _[boolean]_ - Whether to draw tick marks.

    - **`color`** - _[string]_ - Color of the axis line and tick marks.

  - **`line`** - _[object]_ - Line marks.

    - **`width`** - _[number]_ - Stroke width in pixels.

  - **`area`** - _[object]_ - Area marks.

    - **`fill_opacity`** - _[number]_ - Opacity of the fill, from 0 to 1.

    - **`line_width`** - _[number]_ - Stroke width of the line along the top of an area, in pixels.

  - **`bar`** - _[object]_ - Bar marks.

    - **`opacity`** - _[number]_ - Opacity of the bars, from 0 to 1.

    - **`corner_radius`** - _[number]_ - Radius of the corners at the value end of a bar, in pixels. The stacked bars of built-in charts stay square.

  - **`point`** - _[object]_ - Point marks, such as the dots of a scatter plot.

    - **`size`** - _[number]_ - Area of a point in square pixels.

    - **`opacity`** - _[number]_ - Opacity of the points, from 0 to 1.

  - **`legend`** - _[object]_ - Legends. Legend text is styled under `text`.

    - **`position`** - _[string]_ - Default legend position, one of `top`, `bottom`, `left` or `right`. A chart that sets its own legend position keeps it.

    - **`symbol`** - _[string]_ - Symbol drawn beside each legend entry, one of `circle`, `square` or `line`.

  - **`light`** - _[object]_ - Overrides for light mode. Takes the same properties as `chart`, except `light` and `dark`.

  - **`dark`** - _[object]_ - Overrides for dark mode. Takes the same properties as `chart`, except `light` and `dark`.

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

## Variables

The variables below can be set in `light`, `dark` or both. Each one can be set under `variables` or directly in the block, next to `primary`. The two forms are equivalent and can be mixed; if a variable is set in both places, the value under `variables` is used.

Colors can be hex values, [named colors](https://www.w3.org/TR/css-color-4/#named-colors) or `hsl()` values. A variable that a theme does not set keeps the default listed here, and a variable set only in `light` keeps its default in dark mode.

### Brand colors

The two colors most themes start with. Rill generates a palette of shades from each, and uses those shades for hover and selected states, links, chips and other accents. They are usually set directly in the block, but are also accepted under `variables`.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `primary` | Primary buttons, links, hover and selected states, dimension chips, and the lines, bars and areas of charts that show a single series. | `#5655ff` | `#5b5ef3` |
| `secondary` | Measure chips and, together with `primary`, the loading spinner. | `#04b8ff` | `#00a9eb` |

### Surfaces

Background colors, from the page to the elements layered on top of it.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `surface-background` | Background of the dashboard itself: the canvas behind its components, the explore page and pivot table cells. | `#ffffff` | `#1e2125` |
| `surface-card` | Background of canvas components, including their header and hover toolbar. | `#ffffff` | `#1e2125` |
| `surface-subtle` | Background of the filter bar and of filter pills. | `#f9fafb` | `#17191c` |
| `surface-base` | Background of table rows in the pivot table and the time dimension detail table. | `#ffffff` | `#0d0e0e` |
| `surface-muted` | Background of pivot table header cells and neutral buttons. | `#f5f5f5` | `#2b3037` |
| `surface-overlay` | Background of dialogs and the time range picker. | `#ffffff` | `#24282e` |
| `surface-hover` | Background of buttons, menu items and table rows while hovered. | Shade 50 of `primary` | `#3e4651` |
| `surface-active` | Background of buttons while pressed, and of the excluded part of leaderboard bars. | Shade 100 of `primary` | `#2b3037` |

### Text

Text colors. If a theme sets `fg-primary` but not the others, Rill derives `fg-secondary`, `fg-tertiary`, `fg-muted` and `fg-disabled` from it by lowering its opacity, and uses it unchanged for `fg-accent`. `fg-inverse` keeps its default unless set, because tooltips and primary buttons keep their own background.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `fg-primary` | Main text: KPI values, leaderboard rows, pivot table cells, inputs and menu items. | `#0a0a0a` | `#e5e5e5` |
| `fg-secondary` | Supporting text: labels, component descriptions, filter text and the time axis of explore charts. | `#364153` | `#d1d5dc` |
| `fg-tertiary` | Labels of form fields. | `#6a7282` | `#99a1af` |
| `fg-muted` | Low-emphasis text: leaderboard headers, KPI comparison values, placeholders and the value axis of explore charts. | `#737373` | `#a1a1a1` |
| `fg-disabled` | Text of excluded leaderboard rows and disabled options. | `#a1a1a1` | `#525252` |
| `fg-inverse` | Text on tooltips and primary buttons. | `#fafafa` | `#fafafa` |
| `fg-accent` | Text of the selected item in menus and dropdowns. Follows `primary` unless set. | Shade 900 of `primary` | Shade 100 of `primary` |

### Accents and icons

Brand-colored emphasis and icon colors. The accents follow `primary` unless set.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `accent-primary` | Fill of primary buttons. | Shade 500 of `primary` | Shade 600 of `primary` |
| `accent-primary-action` | Links, and the text of secondary and link-style buttons. | Shade 500 of `primary` | Shade 400 of `primary` |
| `icon-default` | Drag handles in the dimension and measure selectors. | `#404040` | `#fafafa` |
| `icon-muted` | Low-emphasis icons, such as those in pivot table chips and the settings button. | `#6a7282` | `#6a7282` |

### Borders, inputs and corners

Lines around and between elements, form fields and corner rounding.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `border` | Borders and dividers: the outline of canvas components and KPI tiles, table borders and separators. | `#e5e5e5` | `#ffffff` at 8% opacity |
| `input` | Background of text inputs and search fields. | `#ffffff` at 5% opacity | `#31373f` at 50% opacity |
| `radius` | Corner radius, as a length in `px`, `rem` or `em` (`0` for square corners). Dialogs use the value as given; menus, popovers, tooltips and canvas tab groups use 2px less; canvas components, menu items, measure chips and the pivot table use 4px less. Buttons, inputs and dimension chips have a fixed shape. | `0.5rem` | `0.5rem` |

### KPIs

Colors of the change shown next to a value when a comparison period is on: in KPIs, big numbers, leaderboards and pivot tables.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `kpi-positive` | Positive change. | `#364153` | `#d1d5dc` |
| `kpi-negative` | Negative change. | `#fb2c36` | `#ec2933` |

### Menus and tooltips

Elements that open on top of the dashboard.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `popover` | Background of menus, dropdowns and popovers. | `#ffffff` | `#24282e` |
| `popover-foreground` | Text in menus, dropdowns and popovers. | `#0a0a0a` | `#fafafa` |
| `popover-accent` | Background of the highlighted item in a menu, and of leaderboard rows while hovered. Follows `surface-hover` unless set. | Shade 50 of `primary` | `#3e4651` |
| `popover-footer` | Background of the footer row of a menu, such as the one in the dimension filter. | `#fafafa` | `#24282e` |
| `tooltip` | Background of tooltips, including chart tooltips. | `#2b3037` | `#2b3037` |

### Errors and destructive actions

Colors of error states and of actions that delete or discard something.

| Variable | What it styles | Light default | Dark default |
| --- | --- | --- | --- |
| `destructive` | Error text, the outline of a canvas component that failed to load, and the fill of destructive buttons. | `#e7000a` | `#ff6467` at 90% opacity |
| `destructive-foreground` | Text on destructive buttons. | `#fef2f2` | `#fef2f2` |

### Sequential palette

Nine colors for values that run from low (`color-sequential-1`) to high (`color-sequential-9`). Used by heatmaps, map color scales and conditional formatting in pivot tables.

| Variable | Light default | Dark default |
| --- | --- | --- |
| `color-sequential-1` | `#e4effc` | `#33404d` |
| `color-sequential-2` | `#c5dbf2` | `#394d60` |
| `color-sequential-3` | `#98c3f0` | `#3e5974` |
| `color-sequential-4` | `#60a3e6` | `#42668a` |
| `color-sequential-5` | `#2388e1` | `#4573a1` |
| `color-sequential-6` | `#006edb` | `#4680b9` |
| `color-sequential-7` | `#0056b8` | `#538cc6` |
| `color-sequential-8` | `#004094` | `#6199d1` |
| `color-sequential-9` | `#002b70` | `#70a6db` |

### Diverging palette

Eleven colors for values that spread out from a midpoint (`color-diverging-6`) towards two extremes (`color-diverging-1` and `color-diverging-11`). Used in the same places as the sequential palette when a diverging color scheme is selected.

| Variable | Light default | Dark default |
| --- | --- | --- |
| `color-diverging-1` | `#e51029` | `#4d2e6b` |
| `color-diverging-2` | `#ff643d` | `#4c3181` |
| `color-diverging-3` | `#ffab66` | `#443399` |
| `color-diverging-4` | `#fde0a5` | `#3f3fa6` |
| `color-diverging-5` | `#f7f7e8` | `#4d5db3` |
| `color-diverging-6` | `#b8eeff` | `#647fb4` |
| `color-diverging-7` | `#7bd1f9` | `#88b34d` |
| `color-diverging-8` | `#36aaec` | `#a69e3f` |
| `color-diverging-9` | `#007be0` | `#996e33` |
| `color-diverging-10` | `#004cc7` | `#815331` |
| `color-diverging-11` | `#1b2193` | `#6b3d2e` |

### Qualitative palette

Twenty-four colors for categories. Used for chart series split by a dimension, the measures of a combo chart, and dimension comparisons in explores. Colors are assigned in order, so the first few matter most.

| Variable | Light default | Dark default |
| --- | --- | --- |
| `color-qualitative-1` | `#40c992` | `#39ac8c` |
| `color-qualitative-2` | `#ff9d4d` | `#ccb233` |
| `color-qualitative-3` | `#00b0eb` | `#3449b2` |
| `color-qualitative-4` | `#d99ce7` | `#bf4095` |
| `color-qualitative-5` | `#83d770` | `#39c668` |
| `color-qualitative-6` | `#f2c86e` | `#96c653` |
| `color-qualitative-7` | `#ed7d91` | `#b24934` |
| `color-qualitative-8` | `#6b90cc` | `#6039ac` |
| `color-qualitative-9` | `#00b88a` | `#34b29d` |
| `color-qualitative-10` | `#fb916a` | `#c69739` |
| `color-qualitative-11` | `#9297e8` | `#9540bf` |
| `color-qualitative-12` | `#bbce83` | `#59c059` |
| `color-qualitative-13` | `#e05299` | `#d14775` |
| `color-qualitative-14` | `#efe039` | `#cfdd3c` |
| `color-qualitative-15` | `#10c6c6` | `#26bbd9` |
| `color-qualitative-16` | `#a675d7` | `#b561d1` |
| `color-qualitative-17` | `#33cc66` | `#47d18c` |
| `color-qualitative-18` | `#f59e47` | `#e4a144` |
| `color-qualitative-19` | `#ed5e6a` | `#e05d52` |
| `color-qualitative-20` | `#478cd1` | `#5c85d6` |
| `color-qualitative-21` | `#22c3a8` | `#2dd2c5` |
| `color-qualitative-22` | `#e6bf4c` | `#d7ca42` |
| `color-qualitative-23` | `#8d7cde` | `#9e75d7` |
| `color-qualitative-24` | `#8bc95e` | `#74d161` |

### Names without an effect

These names are accepted, but no dashboard element reads them at present, so setting them changes nothing visible. Dimension and measure chips take their colors from `primary` and `secondary`.

`accent-secondary`, `accent-secondary-action`, `icon-accent`, `icon-disabled`, `ring-focus`, `ring-offset`, `dimension`, `dimension-foreground`, `dimension-border`, `measure`, `measure-foreground`, `measure-border`

### Deprecated names

Names from earlier versions of the theme format. They are still accepted: Rill sets the current variable instead, unless the theme also sets that variable itself.

| Deprecated name | Sets instead |
| --- | --- |
| `background` | `surface-subtle` |
| `surface` | `surface-background`, `surface-base` |
| `card` | `surface-card` |
| `muted` | `surface-muted` |
| `accent` | `popover-accent` |
| `foreground` | `fg-primary` |
| `card-foreground` | `fg-secondary` |
| `muted-foreground` | `fg-muted` |
| `accent-foreground` | `fg-accent` |
| `ring` | `ring-focus` |
| `primary-foreground` | Nothing: it no longer has an effect |
| `secondary-foreground` | Nothing: it no longer has an effect |

## Examples

```yaml
# Example: Basic theme with light and dark mode colors
type: theme
light:
    primary: "#4F46E5" # Indigo-600
    secondary: "#8B5CF6" # Purple-500
dark:
    primary: "#818CF8" # Indigo-400
    secondary: "#A78BFA" # Purple-400
```

```yaml
# Example: Branded surfaces, text, borders and corners
type: theme
light:
    primary: "#0F766E" # Teal-700
    secondary: "#F59E0B" # Amber-500
    variables:
        surface-background: "#F8FAFC" # Page behind the components
        surface-card: "#FFFFFF" # Canvas components
        fg-primary: "#0F172A" # Main text
        border: "#CBD5E1"
        radius: 1rem # Rounder corners; use 0 for square ones
dark:
    primary: "#2DD4BF" # Teal-400
    secondary: "#FBBF24" # Amber-400
    variables:
        surface-background: "#0B1120"
        surface-card: "#111827"
        fg-primary: "#F1F5F9"
        border: "#334155"
        radius: 1rem
```

```yaml
# Example: Custom chart color palettes
type: theme
light:
    primary: "#14B8A6" # Teal
    secondary: "#10B981" # Emerald
    variables:
        color-sequential-1: "hsl(180deg 80% 95%)"
        color-sequential-5: "hsl(180deg 80% 50%)"
        color-sequential-9: "hsl(180deg 80% 25%)"
        color-qualitative-1: "hsl(156deg 56% 52%)"
        color-qualitative-2: "hsl(27deg 100% 65%)"
dark:
    primary: "2DD4BF"
    secondary: "34D399"
    variables:
        color-sequential-1: "hsl(180deg 40% 30%)"
        color-sequential-5: "hsl(180deg 50% 50%)"
        color-sequential-9: "hsl(180deg 60% 70%)"
```

```yaml
# Example: KPI delta colors, with the variables set directly in the block instead of under `variables`
type: theme
light:
    primary: "#6366f1"
    secondary: "#8b5cf6"
    kpi-positive: "#16a34a" # Green for positive deltas (default: gray)
    kpi-negative: "#dc2626" # Red for negative deltas (default: red)
dark:
    primary: "#818cf8"
    secondary: "#a78bfa"
    kpi-positive: "#4ade80" # Brighter green for dark mode
    kpi-negative: "#f87171" # Brighter red for dark mode
```

```yaml
# Example: Theme with a brand font loaded from the project's public folder
type: theme
font:
    family: Brand Sans
    files:
        - path: public/BrandSans-Regular.woff2
          weight: 400
        - path: public/BrandSans-Bold.woff2
          weight: 700
chrome:
    border_width: 2px
    font_weight: 600
light:
    primary: "#4F46E5"
    secondary: "#8B5CF6"
```

```yaml
# Example: Theme with chart styling
type: theme
light:
    primary: "#0f62fe"
    secondary: "#8a3ffc"
    color-qualitative-1: "#0f62fe"
    color-qualitative-2: "#ee5396"
    color-qualitative-3: "#08bdba"
    color-qualitative-4: "#f1c21b"
dark:
    primary: "#78a9ff"
    secondary: "#be95ff"
    color-qualitative-1: "#78a9ff"
    color-qualitative-2: "#ff7eb6"
    color-qualitative-3: "#3ddbd9"
    color-qualitative-4: "#fddc69"
chart:
    font_family: "IBM Plex Sans, sans-serif"
    text:
        axis_label:
            size: 12
            weight: medium
        axis_title:
            size: 12
            weight: semibold
        legend_label:
            size: 12
    grid:
        style: dashed
        dash: [4, 4]
        width: 1
    axis:
        line: true
        ticks: true
    line:
        width: 2.5
    area:
        fill_opacity: 0.25
        line_width: 2
    bar:
        corner_radius: 2
    legend:
        position: bottom
        symbol: line
    light: # Colors for light mode
        text:
            axis_label:
                color: "#525252"
            axis_title:
                color: "#161616"
        grid:
            color: "#e0e0e0"
        axis:
            color: "#8d8d8d"
    dark: # Colors for dark mode
        text:
            axis_label:
                color: "#c6c6c6"
            axis_title:
                color: "#f4f4f4"
        grid:
            color: "#393939"
        axis:
            color: "#6f6f6f"
```
