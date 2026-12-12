import type { EphemeralMeasureSpec } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import {
  ChartSortType,
  type ChartDataQuery,
  type ChartDomainValues,
  type ChartFieldsMap,
  type ChartSortDirection,
  type FieldConfig,
} from "@rilldata/web-common/features/components/charts/types";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type {
  MetricsViewSpecMeasure,
  V1Expression,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
} from "@rilldata/web-common/runtime-client";
import { getQueryServiceMetricsViewAggregationQueryOptions } from "@rilldata/web-common/runtime-client";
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
  vegaSortToAggregationSort,
} from "../query-util";
import { withEphemeralMeasures } from "../ephemeral-measures";
import { NewestQuery } from "../newest-query";

export type MarkType = "bar" | "line";

export type ComboChartSpec = {
  metrics_view: string;
  // Ad-hoc measures derived from existing measures via an arithmetic
  // expression; measure fields may name them.
  adhoc_measures?: EphemeralMeasureSpec[];
  x?: FieldConfig<"nominal" | "time">;
  y1?: FieldConfig<"quantitative" | "mark">;
  y2?: FieldConfig<"quantitative" | "mark">;
  color?: FieldConfig<"nominal">;
  // Draws each mark's value next to it; see `data-labels.ts`. Off when unset.
  show_data_labels?: boolean;
};

export type ComboChartDefaultOptions = {
  nominalLimit?: number;
  sort?: ChartSortDirection;
};

const DEFAULT_NOMINAL_LIMIT = 20;
const DEFAULT_SORT = ChartSortType.Y_DESC as ChartSortDirection;

export class ComboChartProvider {
  private spec: Readable<ComboChartSpec>;
  defaultNominalLimit = DEFAULT_NOMINAL_LIMIT;
  defaultSort = DEFAULT_SORT;

  customSortXItems: string[] = [];

  combinedWhere: Writable<V1Expression | undefined> = writable(undefined);
  private readonly newestQuery = new NewestQuery();

  constructor(
    spec: Readable<ComboChartSpec>,
    defaultOptions?: ComboChartDefaultOptions,
  ) {
    this.spec = spec;
    if (defaultOptions) {
      this.defaultNominalLimit =
        defaultOptions.nominalLimit || DEFAULT_NOMINAL_LIMIT;
      this.defaultSort = defaultOptions.sort || DEFAULT_SORT;
    }
  }

  getMeasureLabels(measures: MetricsViewSpecMeasure[]): string[] | undefined {
    const config = get(this.spec);
    if (config.y1?.field && config.y2?.field) {
      return [config.y1.field, config.y2.field].map((fieldName) => {
        const measure = measures.find((m) => m.name === fieldName);
        return measure?.displayName || fieldName;
      });
    }
    return undefined;
  }

  createChartDataQuery(
    client: RuntimeClient,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
    visible?: Readable<boolean>,
  ): ChartDataQuery {
    const visibleStore = visible ?? readable(true);
    const config = get(this.spec);
    const isNewest = this.newestQuery.next();

    let measures: V1MetricsViewAggregationMeasure[] = [];
    let dimensions: V1MetricsViewAggregationDimension[] = [];

    // Add both y1 and y2 measures
    if (config.y1?.type === "quantitative" && config.y1?.field) {
      measures.push({ name: config.y1.field });
    }
    if (config.y2?.type === "quantitative" && config.y2?.field) {
      measures.push({ name: config.y2.field });
    }
    measures = withEphemeralMeasures(config, measures);

    const dimensionName = config.x?.field;
    const requiresTimeRange = config.x?.type === "temporal";

    const xAxisQueryOptionsStore = derived(
      [timeAndFilterStore, visibleStore],
      ([$timeAndFilterStore, $visible]) => {
        const { timeRange, where, hasTimeSeries } = $timeAndFilterStore;
        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange) &&
          !!dimensionName &&
          config?.x?.type === "nominal" &&
          !Array.isArray(config.x?.sort) &&
          !!config.y1?.field;

        const xWhere = getFilterWithNullHandling(where, config.x);

        let limit = this.defaultNominalLimit.toString();
        if (config.x?.limit) {
          limit = config.x.limit.toString();
        }

        const xAxisMeasures = config.y1?.field
          ? withEphemeralMeasures(config, [{ name: config.y1.field }])
          : [];

        const xAxisSort = vegaSortToAggregationSort(
          "x",
          config,
          this.defaultSort,
        );

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures: xAxisMeasures,
            dimensions: [{ name: dimensionName }],
            sort: xAxisSort ? [xAxisSort] : undefined,
            where: xWhere,
            timeRange,
            limit,
          },
          {
            query: {
              enabled,
            },
          },
        );
      },
    );

    const xAxisQuery = createQuery(xAxisQueryOptionsStore);

    const queryOptionsStore = derived(
      [timeAndFilterStore, xAxisQuery, visibleStore],
      ([$timeAndFilterStore, $xAxisQuery, $visible]) => {
        const { timeRange, where, timeGrain, hasTimeSeries } =
          $timeAndFilterStore;
        const xTopNData = $xAxisQuery?.data?.data;

        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange, requiresTimeRange) &&
          !!measures?.length &&
          (config.x?.type === "nominal" && !Array.isArray(config.x?.sort)
            ? xTopNData !== undefined
            : !!dimensionName);

        let combinedWhere: V1Expression | undefined = getFilterWithNullHandling(
          where,
          config.x,
        );

        let includedXValues: string[] = [];

        // The x values in the chart's order, published once known: right away for explicit values
        // or an axis without top values, and when the top values arrive, even if there are none.
        const xTopNPending =
          config.x?.type === "nominal" &&
          !Array.isArray(config.x?.sort) &&
          !!dimensionName &&
          xTopNData === undefined;

        // Handle X axis values
        if (dimensionName) {
          if (Array.isArray(config.x?.sort)) {
            includedXValues = config.x.sort;
          } else if (xTopNData?.length && config.x?.type === "nominal") {
            includedXValues = xTopNData.map((d) => d[dimensionName] as string);
          }

          if (includedXValues.length > 0) {
            const filterForTopXValues = createInExpression(
              dimensionName,
              includedXValues,
            );
            combinedWhere = mergeFilters(combinedWhere, filterForTopXValues);
          }
        }

        if (dimensionName) {
          dimensions = [{ name: dimensionName }];
        }

        // What the chart shows, from the newest query only: the x values once known, and the
        // filter BaseChart uses.
        if (isNewest()) {
          if (!xTopNPending) this.customSortXItems = includedXValues;
          this.combinedWhere.set(combinedWhere);
        }

        // Update dimensions with timeGrain if temporal
        if (config.x?.type === "temporal" && timeGrain) {
          dimensions = dimensions.map((d) =>
            d.name === dimensionName ? { ...d, timeGrain } : d,
          );
        }

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions,
            where: combinedWhere,
            timeRange,
            fillMissing: requiresTimeRange,
            sort:
              config.x?.type === "temporal"
                ? [{ name: config.x?.field, desc: false }]
                : undefined,
            limit:
              config.x?.type === "temporal"
                ? "5000"
                : config.x?.limit?.toString(),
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
    return combineChartDataQuery(query, [xAxisQuery], visibleStore);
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
    if (config.color?.field) {
      result[config.color?.field] = this.getMeasureLabels(measures);
    }
    return result;
  }

  chartTitle(fields: ChartFieldsMap): string {
    const config = get(this.spec);
    const { x, y1, y2 } = config;
    const xLabel = x?.field ? fields[x.field]?.displayName || x.field : "";
    const y1Label = y1?.field ? fields[y1.field]?.displayName || y1.field : "";
    const y2Label = y2?.field ? fields[y2.field]?.displayName || y2.field : "";

    const preposition = xLabel === "Time" ? "over" : "per";

    const measuresLabel = y2Label ? `${y1Label} & ${y2Label}` : y1Label;

    return `${measuresLabel} ${preposition} ${xLabel}`;
  }
}
