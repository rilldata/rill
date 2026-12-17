import { COMPARISON_COLORS } from "@rilldata/web-common/features/dashboards/config";
import { definedLightModeColors } from "@rilldata/web-common/features/themes/colors";
import {
  getDivergingColorsAsHex,
  getSequentialColorsAsHex,
} from "@rilldata/web-common/features/themes/palette-store";
import { themeManager } from "@rilldata/web-common/features/themes/theme-manager";
import { chartThemeVegaConfig } from "@rilldata/web-common/features/themes/chart-theme";
import { namesThemeFont } from "@rilldata/web-common/features/themes/theme-font";
import { getChroma } from "@rilldata/web-common/features/themes/theme-utils";
import type { V1ThemeChartStyle } from "@rilldata/web-common/runtime-client";
import merge from "deepmerge";
import type { Config } from "vega-lite";
import { scaleConfigText } from "./text-scale";

function resolveCSSVariable(
  cssVar: string,
  isDarkMode: boolean,
  fallback?: string,
): string {
  return themeManager.resolveCSSVariable(cssVar, isDarkMode, fallback);
}

// Light and dark mode color values for canvas compatibility
const colors = {
  light: {
    grid: definedLightModeColors.neutral[300].css(),
    axisLabel: definedLightModeColors.neutral[500].css(),
  },
  dark: {
    grid: definedLightModeColors.neutral[600].css(),
    axisLabel: definedLightModeColors.neutral[400].css(),
  },
};

/**
 * Several legends on one side of the plot stand one above the other, each with the plot's width
 * to wrap in (see `fitLegends`); side by side, the second ran off the chart.
 * Vega-Lite passes Vega's legend `layout` through without typing it, hence the cast.
 */
const stackedLegends = {
  layout: {
    top: { direction: "vertical" },
    bottom: { direction: "vertical" },
  },
} as object;

export interface RillThemeOptions {
  /**
   * Font family for axis labels and titles, legends and text marks.
   * Unset keeps Rill's Inter for the axes and Vega's default elsewhere.
   */
  fontFamily?: string;
  /**
   * The chart style of the project theme for the current mode (see `resolveChartTheme`). What it
   * sets overrides the defaults below, and its font family overrides `fontFamily`.
   */
  chart?: V1ThemeChartStyle;
  /**
   * Multiplier for every font size in the config, from a canvas text size preset.
   * Applied last, so it multiplies the sizes set here or by a theme. Defaults to 1.
   */
  textScale?: number;
}

/**
 * Rill's Vega-Lite config: the defaults, with the project theme's colors and chart style applied,
 * and `options.textScale` applied to every font size. A spec's own `config` takes precedence over it.
 */
export function getRillTheme(
  isDarkMode = false,
  theme?: Record<string, string>,
  options?: RillThemeOptions,
): Config {
  const defaults = getRillDefaults(isDarkMode, theme, {
    fontFamily: chartStyleFontFamily(options) || options?.fontFamily,
  });
  const themed = options?.chart
    ? merge(defaults, chartThemeVegaConfig(options.chart), {
        // A dash pattern replaces the default's rather than extending it.
        arrayMerge: (_, source: unknown[]) => source,
      })
    : defaults;
  return scaleConfigText(themed, options?.textScale ?? 1);
}

/**
 * The font family the chart style sets, if any. A family that names the theme's font is drawn with
 * `fontFamily`, which reaches the font's files: by its name alone it fell back for a viewer without
 * the font installed.
 */
export function chartStyleFontFamily(
  options: RillThemeOptions | undefined,
): string | undefined {
  const family = options?.chart?.fontFamily;
  if (
    family &&
    options?.fontFamily &&
    namesThemeFont(family, options.fontFamily)
  ) {
    return options.fontFamily;
  }
  return family || undefined;
}

const getRillDefaults: (
  isDarkMode: boolean,
  theme: Record<string, string> | undefined,
  options: Pick<RillThemeOptions, "fontFamily">,
) => Config = (isDarkMode, theme, options) => {
  const axisFont = options?.fontFamily ?? "Inter, sans-serif";
  const gridColor = isDarkMode ? colors.dark.grid : colors.light.grid;
  const axisLabelColor = isDarkMode
    ? colors.dark.axisLabel
    : colors.light.axisLabel;

  // Use provided theme if available, otherwise resolve from CSS variables
  let lineColor: string,
    barColor: string,
    areaGradientLight: string,
    areaGradientDark: string;

  if (theme?.primary) {
    // Use theme's primary color directly
    const primary = getChroma(theme.primary);
    lineColor = primary.darken(0.2).css();
    barColor = primary.css();
    areaGradientLight = primary.brighten(2).css();
    areaGradientDark = primary.darken(0.5).css();
  } else {
    // Fallback: resolve from CSS variables (for standalone charts without theme context)
    lineColor = resolveCSSVariable(
      "var(--color-theme-600)",
      isDarkMode,
      "var(--color-primary-600)",
    );
    barColor = resolveCSSVariable(
      "var(--color-theme-400)",
      isDarkMode,
      "var(--color-primary-400)",
    );
    areaGradientLight = resolveCSSVariable(
      "var(--color-theme-50)",
      isDarkMode,
      "var(--color-primary-50)",
    );
    areaGradientDark = resolveCSSVariable(
      "var(--color-theme-300)",
      isDarkMode,
      "var(--color-primary-300)",
    );
  }

  // The sequential and diverging palettes: the project's, else the palette store's (scoped
  // themes, hex).
  const sequentialColors =
    themePalette(theme, "sequential", 9) ?? getSequentialColorsAsHex();
  const divergingColors =
    themePalette(theme, "diverging", 11) ?? getDivergingColorsAsHex();

  return {
    autosize: {
      type: "fit-x",
    },
    background: "transparent",
    ...(options?.fontFamily && { font: options.fontFamily }),
    arc: { fill: lineColor },
    area: {
      line: { stroke: lineColor, strokeWidth: 1 },
      stroke: null,
      fillOpacity: 0.8,
      color: {
        x1: 1,
        y1: 1,
        x2: 1,
        y2: 0,
        gradient: "linear",
        stops: [
          {
            offset: 0,
            color: areaGradientLight,
          },
          {
            offset: 1,
            color: areaGradientDark,
          },
        ],
      },
    },
    bar: {
      fill: barColor,
      // Vega-Lite defaults to a fixed 1px gap between bars on binned or time-unit axes, on top
      // of the proportional gap from the marks' `width: { band }`. Once a time bucket is only a
      // couple of pixels wide (e.g. a year at day grain), that 1px consumes the whole bar and
      // the chart renders as faint hairlines or nothing at all. Let the band gap alone scale
      // with the bucket width.
      binSpacing: 0,
    },
    text: { fill: axisLabelColor },
    line: { stroke: lineColor, strokeWidth: 1.5, strokeOpacity: 1 },
    path: { stroke: lineColor },
    rect: { fill: lineColor },
    shape: { stroke: lineColor },
    symbol: { fill: lineColor },

    // Facet headers and titles, so they read in dark mode too (Vega's default is black).
    header: {
      labelColor: axisLabelColor,
      titleColor: axisLabelColor,
      labelFont: axisFont,
      titleFont: axisFont,
      labelFontSize: 11,
      labelFontWeight: 400,
      titleFontSize: 12,
      titleFontWeight: 500,
    },
    title: { color: axisLabelColor, font: axisFont },
    legend: {
      orient: "top",
      // Vega's 18px between a legend and the plot reads as a gap of its own in a small widget.
      offset: 10,
      ...stackedLegends,
      ...(options?.fontFamily && {
        labelFont: options.fontFamily,
        titleFont: options.fontFamily,
      }),
      labelFontSize: 11,
      labelColor: axisLabelColor,
      titleColor: axisLabelColor,
      labelFontWeight: 400,
      titleFontWeight: 500,
      titleFontSize: 12,
    },
    axisY: {
      orient: "left",
      gridColor: gridColor,
      gridDash: [1],
      tickColor: gridColor,
      domain: false,
      tickSize: 0,
      labelFont: axisFont,
      labelFontSize: 11,
      labelFontWeight: 400,
      labelColor: axisLabelColor,
      labelPadding: 10,
      titleColor: axisLabelColor,
      titleFont: axisFont,
      titleFontSize: 12,
      titleFontWeight: 500,
      titlePadding: 10,
      labelOverlap: false,
    },
    axisX: {
      grid: false,
      gridColor: gridColor,
      gridDash: [2],
      tickColor: gridColor,
      tickSize: 0,
      domain: false,
      labelFont: axisFont,
      labelFontSize: 11,
      labelFontWeight: 400,
      labelPadding: 12,
      labelOverlap: "parity",
      labelSeparation: 5,
      labelColor: axisLabelColor,
      titleColor: axisLabelColor,
      titleFont: axisFont,
      titleFontSize: 12,
      titleFontWeight: 500,
      titlePadding: 10,
    },
    axisXTemporal: {
      grid: false,
    },
    view: {
      strokeWidth: 0,
    },
    range: {
      category: (() => {
        const defaultColors = COMPARISON_COLORS.map((color) =>
          color.startsWith("var(")
            ? resolveCSSVariable(color, isDarkMode)
            : color,
        );

        if (!theme) return defaultColors;

        const themeColors = [
          theme["color-qualitative-1"],
          theme["color-qualitative-2"],
          theme["color-qualitative-3"],
          theme["color-qualitative-4"],
          theme["color-qualitative-5"],
          theme["color-qualitative-6"],
          theme["color-qualitative-7"],
          theme["color-qualitative-8"],
          theme["color-qualitative-9"],
          theme["color-qualitative-10"],
          theme["color-qualitative-11"],
          theme["color-qualitative-12"],
          theme["color-qualitative-13"],
          theme["color-qualitative-14"],
          theme["color-qualitative-15"],
          theme["color-qualitative-16"],
          theme["color-qualitative-17"],
          theme["color-qualitative-18"],
          theme["color-qualitative-19"],
          theme["color-qualitative-20"],
          theme["color-qualitative-21"],
          theme["color-qualitative-22"],
          theme["color-qualitative-23"],
          theme["color-qualitative-24"],
        ].filter(Boolean);

        return themeColors.length > 0 ? themeColors : defaultColors;
      })(),
      heatmap: sequentialColors,
      // Quantitative color on other marks follows the same palette.
      ramp: sequentialColors,
      // So does ordinal color, such as a time field on color. An ordinal scale takes a list's
      // colors in order, which handed a few series the palette's faintest ones; a scheme is
      // sampled evenly across the domain instead, from a quarter of the way along the palette
      // so that the first series stands out from the background too.
      ordinal: { scheme: sequentialColors, extent: [0.25, 1] },
      // Quantitative color around a midpoint (a scale with `domainMid`).
      diverging: divergingColors,
    },
    numberFormat: "s",
    tooltipFormat: {
      numberFormat: "d",
    },
    customFormatTypes: true,
  };
};

/** The project theme's `color-<palette>-<n>` colors, or undefined when it sets none. */
function themePalette(
  theme: Record<string, string> | undefined,
  palette: "sequential" | "diverging",
  count: number,
): string[] | undefined {
  const colors = Array.from(
    { length: count },
    (_, i) => theme?.[`color-${palette}-${i + 1}`],
  ).filter((color): color is string => !!color);
  return colors.length > 0 ? colors : undefined;
}
