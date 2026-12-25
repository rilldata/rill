import {
  getAvailableChartTypes,
  getMissingRequiredChannels,
  transitionDimensionEncodings,
  transitionMeasureEncodings,
  type SupportedDimensionEncoding,
  type SupportedMeasureEncoding,
} from "@visactor/vbi";
import type { VbiChartCategory, VbiChartTypeOption } from "./types";

const CHART_METADATA: Record<string, Omit<VbiChartTypeOption, "chartType">> = {
  // Tabular & Pivot (VTable Canvas)
  pivotTable: {
    label: "Pivot Table",
    category: "tabular",
    rendererKind: "pivotTable",
    featured: true,
  },
  table: {
    label: "Flat Table",
    category: "tabular",
    rendererKind: "table",
    featured: true,
  },

  // Cartesian (VChart Canvas)
  column: {
    label: "Stacked Column",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  columnParallel: {
    label: "Grouped Column",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  columnPercent: {
    label: "100% Stacked Column",
    category: "cartesian",
    rendererKind: "chart",
  },
  bar: {
    label: "Stacked Bar",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  barParallel: {
    label: "Grouped Bar",
    category: "cartesian",
    rendererKind: "chart",
  },
  barPercent: {
    label: "100% Stacked Bar",
    category: "cartesian",
    rendererKind: "chart",
  },
  line: {
    label: "Line",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  area: {
    label: "Area",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  areaPercent: {
    label: "100% Stacked Area",
    category: "cartesian",
    rendererKind: "chart",
  },
  dualAxis: {
    label: "Dual Axis",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },
  waterfall: {
    label: "Waterfall",
    category: "cartesian",
    rendererKind: "chart",
  },
  scatter: {
    label: "Scatter",
    category: "cartesian",
    rendererKind: "chart",
    featured: true,
  },

  // Polar
  pie: {
    label: "Pie",
    category: "polar",
    rendererKind: "chart",
  },
  donut: {
    label: "Donut",
    category: "polar",
    rendererKind: "chart",
    featured: true,
  },
  rose: {
    label: "Rose",
    category: "polar",
    rendererKind: "chart",
  },
  roseParallel: {
    label: "Grouped Rose",
    category: "polar",
    rendererKind: "chart",
  },
  radar: {
    label: "Radar",
    category: "polar",
    rendererKind: "chart",
  },
  gauge: {
    label: "Gauge",
    category: "polar",
    rendererKind: "chart",
  },
  gaugeSegment: {
    label: "Segmented Gauge",
    category: "polar",
    rendererKind: "chart",
  },

  // Statistical & Matrix
  heatmap: {
    label: "Heatmap",
    category: "statistical",
    rendererKind: "chart",
    featured: true,
  },
  boxplot: {
    label: "Box Plot",
    category: "statistical",
    rendererKind: "chart",
  },
  histogram: {
    label: "Histogram",
    category: "statistical",
    rendererKind: "chart",
  },

  // Hierarchy
  treeMap: {
    label: "Treemap",
    category: "hierarchy",
    rendererKind: "chart",
    featured: true,
  },
  sunburst: {
    label: "Sunburst",
    category: "hierarchy",
    rendererKind: "chart",
  },
  circlePacking: {
    label: "Circle Packing",
    category: "hierarchy",
    rendererKind: "chart",
  },

  // Flow & Conversion
  funnel: {
    label: "Funnel",
    category: "flow",
    rendererKind: "chart",
    featured: true,
  },
  sankey: {
    label: "Sankey",
    category: "flow",
    rendererKind: "chart",
  },
  hierarchySankey: {
    label: "Hierarchy Sankey",
    category: "flow",
    rendererKind: "chart",
  },

  // Animated Race
  raceBar: {
    label: "Race Bar",
    category: "race",
    rendererKind: "chart",
  },
  raceColumn: {
    label: "Race Column",
    category: "race",
    rendererKind: "chart",
  },
  raceLine: {
    label: "Race Line",
    category: "race",
    rendererKind: "chart",
  },
  raceScatter: {
    label: "Race Scatter",
    category: "race",
    rendererKind: "chart",
  },
  racePie: {
    label: "Race Pie",
    category: "race",
    rendererKind: "chart",
  },
  raceDonut: {
    label: "Race Donut",
    category: "race",
    rendererKind: "chart",
  },
};

export const VBI_CATEGORY_LABELS: Record<VbiChartCategory, string> = {
  tabular: "Tables & Pivot",
  cartesian: "Cartesian",
  polar: "Polar & Radial",
  statistical: "Statistical",
  hierarchy: "Hierarchy",
  flow: "Flow & Funnel",
  race: "Animated Race",
};

/** Full catalog of all chart types registered in @visactor/vbi. */
export function getVbiChartCatalog(): VbiChartTypeOption[] {
  return getAvailableChartTypes().map((chartType) => {
    const meta = CHART_METADATA[chartType];
    if (meta) {
      return { chartType, ...meta };
    }
    return {
      chartType,
      label: chartType,
      category: "cartesian" as const,
      rendererKind: "chart" as const,
    };
  });
}

/** Curated subset of high-signal chart types for quick switching in toolbars. */
export function getFeaturedVbiChartTypes(): VbiChartTypeOption[] {
  return getVbiChartCatalog().filter((item) => item.featured);
}

/** Look up display metadata for a specific VBI chartType string. */
export function getVbiChartTypeMeta(chartType: string): VbiChartTypeOption {
  const meta = CHART_METADATA[chartType];
  if (meta) {
    return { chartType, ...meta };
  }
  return {
    chartType,
    label: chartType,
    category: "cartesian",
    rendererKind: "chart",
  };
}

/**
 * Evaluates whether switching from the current chartType to `targetChartType`
 * satisfies all required dimension and measure channels after VBI encoding transitions.
 */
export function isChartTypeCompatibleWithFields(args: {
  fromChartType: string;
  targetChartType: string;
  dimensions: ReadonlyArray<{ id: string; encoding?: string }>;
  measures: ReadonlyArray<{ id: string; encoding?: string }>;
}): {
  compatible: boolean;
  missingDimensions: string[];
  missingMeasures: string[];
} {
  const nextDimEncodings = transitionDimensionEncodings(
    args.fromChartType,
    args.targetChartType,
    args.dimensions.map((d) => ({
      id: d.id,
      encoding: d.encoding as SupportedDimensionEncoding | undefined,
    })),
  );
  const nextMeasureEncodings = transitionMeasureEncodings(
    args.fromChartType,
    args.targetChartType,
    args.measures.map((m) => ({
      id: m.id,
      encoding: m.encoding as SupportedMeasureEncoding | undefined,
    })),
  );

  const missing = getMissingRequiredChannels(args.targetChartType, {
    dimensions: nextDimEncodings.map((encoding) => ({ encoding })),
    measures: nextMeasureEncodings.map((encoding) => ({ encoding })),
  });

  return {
    compatible:
      missing.dimensions.length === 0 && missing.measures.length === 0,
    missingDimensions: missing.dimensions,
    missingMeasures: missing.measures,
  };
}
