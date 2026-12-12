import type { EphemeralMeasureSpec } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import {
  ChartSortType,
  type ChartDataQuery,
  type ChartDomainValues,
  type ChartFieldsMap,
  type ChartSortDirection,
  type FieldConfig,
} from "@rilldata/web-common/features/components/charts/types";
import {
  isFieldConfig,
  isMultiFieldConfig,
} from "@rilldata/web-common/features/components/charts/util";
import {
  ComparisonDeltaAbsoluteSuffix,
  ComparisonDeltaPreviousSuffix,
} from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type {
  MetricsViewSpecMeasure,
  V1Expression,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
  V1TimeRange,
} from "@rilldata/web-common/runtime-client";
import { getQueryServiceMetricsViewAggregationQueryOptions } from "@rilldata/web-common/runtime-client";
import {
  chartEphemeralMeasureNames,
  withEphemeralMeasures,
} from "../ephemeral-measures";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { createQuery, keepPreviousData } from "@tanstack/svelte-query";
import {
  derived,
  get,
  readable,
  writable,
  type Readable,
  type Writable,
} from "svelte/store";
import {
  canQueryWithTimeRange,
  combineChartDataQuery,
  getFilterWithNullHandling,
  isSortByDelta,
  vegaSortToAggregationSort,
} from "../query-util";
import { NewestQuery } from "../newest-query";
import { toVerticalSpec } from "./orientation";

export type CartesianChartSpec = {
  metrics_view: string;
  // Ad-hoc measures derived from existing measures via an arithmetic
  // expression; measure fields may name them.
  adhoc_measures?: EphemeralMeasureSpec[];
  // `x` and `y` name the field drawn on that axis. Line and area charts and
  // vertical bar charts put the dimension on `x` and the measure on `y`; a
  // horizontal bar chart (bar_chart, stacked_bar, stacked_bar_normalized) puts
  // the quantitative field on `x` and the dimension on `y`. Sort values such
  // as "-y" refer to channels, so a horizontal chart sorts its categories by
  // the measure with "-x". See `orientation.ts`.
  x?: FieldConfig<"nominal" | "quantitative" | "time">;
  y?: FieldConfig<"nominal" | "quantitative" | "time">;
  color?: FieldConfig<"nominal"> | string;
  // Draws each mark's value next to it; see `data-labels.ts`. Off when unset.
  show_data_labels?: boolean;
  isInteractive?: boolean;
};

export type CartesianChartDefaultOptions = {
  nominalLimit?: number;
  splitLimit?: number;
  sort?: ChartSortDirection;
};

// The values a new chart's dimension axis shows.
export const DEFAULT_NOMINAL_LIMIT = 20;
const DEFAULT_SPLIT_LIMIT = 10;
const DEFAULT_SORT = ChartSortType.Y_DESC as ChartSortDirection;

export class CartesianChartProvider {
  private spec: Readable<CartesianChartSpec>;
  defaultNominalLimit = DEFAULT_NOMINAL_LIMIT;
  defaultSplitLimit = DEFAULT_SPLIT_LIMIT;
  defaultSort = DEFAULT_SORT;

  customSortXItems: string[] = [];
  customColorValues: string[] = [];

  combinedWhere: Writable<V1Expression | undefined> = writable(undefined);
  private readonly newestQuery = new NewestQuery();

  constructor(
    spec: Readable<CartesianChartSpec>,
    defaultOptions?: CartesianChartDefaultOptions,
  ) {
    // Queries, sorting and titles are written against the vertical layout
    // (dimension on x, measure on y); a horizontal spec is normalized once here.
    this.spec = derived(spec, toVerticalSpec);
    if (defaultOptions) {
      this.defaultNominalLimit =
        defaultOptions.nominalLimit || DEFAULT_NOMINAL_LIMIT;
      this.defaultSplitLimit = defaultOptions.splitLimit || DEFAULT_SPLIT_LIMIT;
      this.defaultSort = defaultOptions.sort || DEFAULT_SORT;
    }
  }

  getMeasureLabels(measures: MetricsViewSpecMeasure[]): string[] | undefined {
    const config = get(this.spec);

    if (isMultiFieldConfig(config.y)) {
      return config.y.fields?.map((fieldName) => {
        const measure = measures.find((m) => m.name === fieldName);
        return measure?.displayName || fieldName;
      });
    }
    return undefined;
  }

  /**
   * Resolves the x-axis sort for the aggregation query.
   * For multi-measure charts, uses the first measure for y-based sorts.
   * Delegates to vegaSortToAggregationSort which handles y_delta -> y
   * fallback when comparison is not active.
   */
  private resolveXAxisSort(
    config: CartesianChartSpec,
    isMultiMeasure: boolean,
    isComparisonActive: boolean,
  ) {
    if (config.x?.type !== "nominal" || !config.x?.field) {
      return undefined;
    }

    if (isMultiMeasure) {
      const sort = config.x?.sort;
      const sortIsDelta = isSortByDelta(sort);
      if (
        sort === ChartSortType.Y_ASC ||
        sort === ChartSortType.Y_DESC ||
        sortIsDelta
      ) {
        // Use first measure for y-based sorts
        const firstMeasure = config.y?.fields?.[0];
        if (!firstMeasure) return undefined;

        const isDesc =
          sort === ChartSortType.Y_DESC || sort === ChartSortType.Y_DELTA_DESC;
        return {
          name:
            sortIsDelta && isComparisonActive
              ? firstMeasure + ComparisonDeltaAbsoluteSuffix
              : firstMeasure,
          desc: isDesc,
        };
      } else if (
        sort === ChartSortType.X_ASC ||
        sort === ChartSortType.X_DESC
      ) {
        return {
          name: config.x.field,
          desc: sort === ChartSortType.X_DESC,
        };
      }
      return undefined;
    }

    return vegaSortToAggregationSort(
      "x",
      config,
      this.defaultSort,
      isComparisonActive,
    );
  }

  createChartDataQuery(
    client: RuntimeClient,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
    visible?: Readable<boolean>,
  ): ChartDataQuery {
    const visibleStore = visible ?? readable(true);
    const config = get(this.spec);
    const isNewest = this.newestQuery.next();

    const isMultiMeasure = isMultiFieldConfig(config.y);

    let measures: V1MetricsViewAggregationMeasure[] = [];
    let dimensions: V1MetricsViewAggregationDimension[] = [];

    let measuresSet = new Set<string>();
    if (isMultiMeasure) {
      measuresSet = new Set(config.y?.fields);
      if (config.y?.type === "quantitative" && config.y?.field) {
        measuresSet.add(config.y.field);
      }
      measures = Array.from(measuresSet).map((name) => ({ name }));
    } else {
      if (config.y?.type === "quantitative" && config.y?.field) {
        measuresSet = new Set([config.y.field]);
        measures = [{ name: config.y.field }];
      }
    }
    measures = withEphemeralMeasures(config, measures);
    const ephemeralNames = chartEphemeralMeasureNames(config);

    let limit: number | undefined;
    let hasColorDimension = false;
    let colorDimensionName = "";
    let colorLimit: number | undefined;

    const dimensionName = config.x?.field;
    const rawSort = config.x?.sort;
    const sortIsDelta = isSortByDelta(rawSort);
    const requiresTimeRange = config.x?.type === "temporal";

    if (config.x?.type === "nominal" && dimensionName) {
      limit = config.x.limit ?? 100;
      dimensions = [{ name: dimensionName }];
    } else if (config.x?.type === "temporal" && dimensionName) {
      dimensions = [{ name: dimensionName }];
    }

    // When explicit values are provided, use them directly instead of topN
    const hasExplicitColorValues =
      isFieldConfig(config.color) && !!config.color.values?.length;

    if (isFieldConfig(config.color) && !isMultiMeasure) {
      colorDimensionName = config.color.field;
      colorLimit = config.color.limit ?? this.defaultSplitLimit;
      dimensions = [...dimensions, { name: colorDimensionName }];
      hasColorDimension = true;
    }

    // Create topN query for x dimension
    const topNXQueryOptionsStore = derived(
      [timeAndFilterStore, visibleStore],
      ([$timeAndFilterStore, $visible]) => {
        const {
          timeRange,
          where,
          hasTimeSeries,
          comparisonTimeRange,
          showTimeComparison,
        } = $timeAndFilterStore;
        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange) &&
          config.x?.type === "nominal" &&
          !Array.isArray(config.x?.sort) &&
          !!dimensionName;

        const topNWhere = getFilterWithNullHandling(where, config.x);

        const isComparisonActive =
          showTimeComparison &&
          !!comparisonTimeRange?.start &&
          !!comparisonTimeRange?.end;

        let xAxisSort = this.resolveXAxisSort(
          config,
          isMultiMeasure,
          isComparisonActive,
        );

        // For delta sort with active comparison, add delta computed measure
        let topNMeasures = measures;
        let topNComparisonTimeRange: V1TimeRange | undefined = undefined;

        if (sortIsDelta && isComparisonActive) {
          const sortMeasureName = isMultiMeasure
            ? config.y?.fields?.[0]
            : config.y?.field;

          if (sortMeasureName && ephemeralNames.has(sortMeasureName)) {
            // Comparison deltas cannot be computed for ephemeral measures;
            // fall back to sorting by the measure itself.
            xAxisSort = {
              name: sortMeasureName,
              desc: xAxisSort?.desc ?? true,
            };
          } else if (sortMeasureName) {
            const deltaFieldName =
              sortMeasureName + ComparisonDeltaAbsoluteSuffix;
            topNMeasures = [
              ...measures,
              {
                name: deltaFieldName,
                comparisonDelta: {
                  measure: sortMeasureName,
                },
              },
            ];
            topNComparisonTimeRange = comparisonTimeRange;
          }
        }

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures: topNMeasures,
            dimensions: [{ name: dimensionName }],
            sort: xAxisSort ? [xAxisSort] : undefined,
            where: topNWhere,
            timeRange: hasTimeSeries ? timeRange : undefined,
            comparisonTimeRange: topNComparisonTimeRange,
            limit: limit?.toString(),
          },
          {
            query: {
              enabled,
            },
          },
        );
      },
    );

    const topNXQuery = createQuery(topNXQueryOptionsStore);

    // Create topN query for color dimension (skipped when explicit values are provided)
    const topNColorQueryOptionsStore = derived(
      [timeAndFilterStore, visibleStore],
      ([$timeAndFilterStore, $visible]) => {
        const { timeRange, where, hasTimeSeries } = $timeAndFilterStore;
        const enabled =
          $visible &&
          !hasExplicitColorValues &&
          canQueryWithTimeRange(hasTimeSeries, timeRange, requiresTimeRange) &&
          hasColorDimension &&
          !!colorDimensionName &&
          !!colorLimit;

        const topNWhere = getFilterWithNullHandling(
          where,
          typeof config.color === "object" ? config.color : undefined,
        );

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions: [{ name: colorDimensionName }],
            sort: config?.y?.field
              ? [{ name: config.y.field, desc: true }]
              : undefined,
            where: topNWhere,
            timeRange,
            limit: colorLimit?.toString(),
          },
          {
            query: {
              enabled,
            },
          },
        );
      },
    );

    const topNColorQuery = createQuery(topNColorQueryOptionsStore);

    const queryOptionsStore = derived(
      [timeAndFilterStore, topNXQuery, topNColorQuery, visibleStore],
      ([$timeAndFilterStore, $topNXQuery, $topNColorQuery, $visible]) => {
        const {
          timeRange,
          where,
          timeGrain,
          comparisonTimeRange,
          showTimeComparison,
          hasTimeSeries,
        } = $timeAndFilterStore;
        const topNXData = $topNXQuery?.data?.data;

        const topNColorData = $topNColorQuery?.data?.data;
        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange, requiresTimeRange) &&
          !!measures?.length &&
          !!dimensions?.length &&
          (hasColorDimension &&
          config.x?.type === "nominal" &&
          !Array.isArray(config.x?.sort)
            ? topNXData !== undefined
            : true) &&
          (hasColorDimension &&
          colorDimensionName &&
          colorLimit &&
          !hasExplicitColorValues
            ? topNColorData !== undefined
            : true);

        let combinedWhere: V1Expression | undefined = getFilterWithNullHandling(
          where,
          config.x,
        );

        let includedXValues: string[] = [];

        // Apply topN filter for x dimension
        if (Array.isArray(config.x?.sort)) {
          includedXValues = config.x.sort;
        } else if (topNXData?.length && dimensionName) {
          includedXValues = topNXData.map((d) => d[dimensionName] as string);
        }

        // The x values in the chart's order, published once known: right away for explicit values
        // or an axis without top values, and when the top values arrive, even if there are none.
        const topNXPending =
          config.x?.type === "nominal" &&
          !Array.isArray(config.x?.sort) &&
          !!dimensionName &&
          topNXData === undefined;
        if (!topNXPending && isNewest())
          this.customSortXItems = includedXValues;

        if (dimensionName && includedXValues.length > 0) {
          const filterForTopXValues = createInExpression(
            dimensionName,
            includedXValues,
          );
          combinedWhere = mergeFilters(combinedWhere, filterForTopXValues);
        }

        // Apply filter for color dimension values: explicitly provided values, or the top values.
        let colorValues: string[] = [];
        if (
          hasExplicitColorValues &&
          colorDimensionName &&
          isFieldConfig(config.color)
        ) {
          colorValues = config.color.values ?? [];
        } else if (topNColorData?.length && colorDimensionName) {
          colorValues = topNColorData.map(
            (d) => d[colorDimensionName] as string,
          );
        }
        // Published once known, like the x values.
        const topNColorPending =
          hasColorDimension &&
          !hasExplicitColorValues &&
          topNColorData === undefined;
        if (!topNColorPending && isNewest()) {
          this.customColorValues = colorValues;
        }
        if (colorDimensionName && colorValues.length > 0) {
          const filterForColorValues = createInExpression(
            colorDimensionName,
            colorValues,
          );
          combinedWhere = mergeFilters(combinedWhere, filterForColorValues);
        }

        // Store combinedWhere for use in BaseChart, from the newest query only.
        if (isNewest()) this.combinedWhere.set(combinedWhere);

        // Update dimensions with timeGrain if temporal
        if (config.x?.type === "temporal" && timeGrain) {
          dimensions = dimensions.map((d) =>
            d.name === dimensionName ? { ...d, timeGrain } : d,
          );
        }

        const measuresWithComparison: V1MetricsViewAggregationMeasure[] =
          Array.from(measuresSet)
            .map((measureName) => {
              // Comparison values cannot be computed for ephemeral measures.
              if (
                showTimeComparison &&
                comparisonTimeRange?.start &&
                !ephemeralNames.has(measureName)
              ) {
                const result: V1MetricsViewAggregationMeasure[] = [
                  { name: measureName },
                  {
                    name: measureName + ComparisonDeltaPreviousSuffix,
                    comparisonValue: {
                      measure: measureName,
                    },
                  },
                ];
                return result;
              }
              return { name: measureName };
            })
            .flat();

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures: withEphemeralMeasures(config, measuresWithComparison),
            dimensions,
            where: combinedWhere,
            timeRange,
            comparisonTimeRange:
              showTimeComparison &&
              comparisonTimeRange?.start &&
              comparisonTimeRange?.end
                ? comparisonTimeRange
                : undefined,
            fillMissing: requiresTimeRange,
            limit: hasColorDimension || !limit ? "5000" : limit?.toString(),
          },
          {
            query: {
              enabled,
              placeholderData: keepPreviousData,
            },
          },
        );
      },
    );

    const query = createQuery(queryOptionsStore);
    return combineChartDataQuery(
      query,
      [topNXQuery, topNColorQuery],
      visibleStore,
    );
  }

  getChartDomainValues(measures: MetricsViewSpecMeasure[]): ChartDomainValues {
    const config = get(this.spec);
    const result: Record<string, string[] | undefined> = {};

    if (config.x?.field) {
      result[config.x.field] =
        this.customSortXItems.length > 0
          ? [...this.customSortXItems]
          : undefined;
    }

    if (isFieldConfig(config.color)) {
      if (isMultiFieldConfig(config.y)) {
        result[config.color.field] = this.getMeasureLabels(measures);
      } else {
        result[config.color.field] =
          this.customColorValues.length > 0
            ? [...this.customColorValues]
            : undefined;
      }
    }

    return result;
  }

  chartTitle(fields: ChartFieldsMap): string {
    const config = get(this.spec);
    const isMultiMeasure = isMultiFieldConfig(config.y);

    if (isMultiMeasure) {
      const xLabel = config.x?.field
        ? fields[config.x.field]?.displayName || config.x.field
        : "";
      const measuresLabel = (config.y?.fields || [])
        .map((m) => fields[m]?.displayName || m)
        .join(", ");
      const preposition = xLabel === "Time" ? "over" : "by";
      return `${measuresLabel} ${preposition} ${xLabel}`;
    } else {
      const { x, y, color } = config;
      const xLabel = x?.field ? fields[x.field]?.displayName || x.field : "";
      const yLabel = y?.field ? fields[y.field]?.displayName || y.field : "";

      const colorLabel =
        typeof color === "object" && color?.field
          ? fields[color.field]?.displayName || color.field
          : "";

      const preposition = xLabel === "Time" ? "over" : "per";

      return colorLabel
        ? `${yLabel} ${preposition} ${xLabel} split by ${colorLabel}`
        : `${yLabel} ${preposition} ${xLabel}`;
    }
  }
}
