import type { EphemeralMeasureSpec } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import {
  ChartSortType,
  type ChartDataQuery,
  type ChartFieldsMap,
  type ChartSortDirection,
  type FieldConfig,
} from "@rilldata/web-common/features/components/charts/types";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type {
  V1Expression,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationSort,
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
} from "../query-util";
import { withEphemeralMeasures } from "../ephemeral-measures";
import { NewestQuery } from "../newest-query";

export type FunnelMode = "width" | "order";
export type FunnelColorMode = "stage" | "measure" | "name" | "value";
export type FunnelBreakdownMode = "dimension" | "measures";
export type FunnelPercentMode = "top" | "previous";

export type FunnelChartSpec = {
  metrics_view: string;
  // Ad-hoc measures derived from existing measures via an arithmetic
  // expression; measure fields may name them.
  adhoc_measures?: EphemeralMeasureSpec[];
  breakdownMode?: FunnelBreakdownMode;
  measure?: FieldConfig<"quantitative">;
  stage?: FieldConfig<"nominal">;
  mode?: FunnelMode;
  color?: FunnelColorMode;
  percentMode?: FunnelPercentMode;
};

export type FunnelChartDefaultOptions = {
  stageLimit?: number;
  sort?: ChartSortDirection;
};

const DEFAULT_STAGE_LIMIT = 15;
const DEFAULT_SORT = ChartSortType.Y_DESC as ChartSortDirection;

export class FunnelChartProvider {
  private spec: Readable<FunnelChartSpec>;
  defaultStageLimit = DEFAULT_STAGE_LIMIT;
  defaultSort = DEFAULT_SORT;

  customSortStageItems: string[] = [];

  combinedWhere: Writable<V1Expression | undefined> = writable(undefined);
  private readonly newestQuery = new NewestQuery();

  constructor(
    spec: Readable<FunnelChartSpec>,
    defaultOptions?: FunnelChartDefaultOptions,
  ) {
    this.spec = spec;
    if (defaultOptions) {
      this.defaultStageLimit = defaultOptions.stageLimit || DEFAULT_STAGE_LIMIT;
      this.defaultSort = defaultOptions.sort || DEFAULT_SORT;
    }
  }

  private getMultiMeasures(measure: FieldConfig | undefined): string[] {
    if (measure?.fields?.length) {
      return measure.fields;
    } else if (measure?.field) {
      return [measure.field];
    }
    return [];
  }

  createChartDataQuery(
    client: RuntimeClient,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
    visible?: Readable<boolean>,
  ): ChartDataQuery {
    const visibleStore = visible ?? readable(true);
    const config = get(this.spec);
    const isNewest = this.newestQuery.next();
    const isMultiMeasure = config.breakdownMode === "measures";

    let measures: V1MetricsViewAggregationMeasure[] = [];
    let dimensions: V1MetricsViewAggregationDimension[] = [];

    if (isMultiMeasure) {
      const measuresSet = new Set(config.measure?.fields);
      if (config.measure?.type === "quantitative" && config.measure?.field) {
        measuresSet.add(config.measure.field);
      }
      measures = Array.from(measuresSet).map((name) => ({ name }));
    } else {
      if (config.measure?.field) {
        measures = [{ name: config.measure.field }];
      }
    }
    measures = withEphemeralMeasures(config, measures);

    let stageSort: V1MetricsViewAggregationSort | undefined;
    let limit: number | undefined;
    const stageDimensionName = isMultiMeasure ? undefined : config.stage?.field;

    if (!isMultiMeasure && config.stage?.field) {
      limit = config.stage.limit ?? this.defaultStageLimit;
      dimensions = [{ name: config.stage.field }];

      let sort = config.stage.sort;
      if (!sort || Array.isArray(sort)) {
        sort = this.defaultSort;
      }

      if (typeof sort === "string" && config.measure?.field) {
        stageSort = {
          name: config.measure.field,
          desc: sort !== ChartSortType.Y_ASC,
        };
      }
    }

    // Create topN query for stage dimension
    const topNStageQueryOptionsStore = derived(
      [timeAndFilterStore, visibleStore],
      ([$timeAndFilterStore, $visible]) => {
        const { timeRange, where, hasTimeSeries } = $timeAndFilterStore;
        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange) &&
          !!stageDimensionName &&
          !isMultiMeasure &&
          !Array.isArray(config.stage?.sort);

        const topNWhere = getFilterWithNullHandling(where, config.stage);

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions: [{ name: stageDimensionName }],
            sort: stageSort ? [stageSort] : undefined,
            where: topNWhere,
            timeRange,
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

    const topNStageQuery = createQuery(topNStageQueryOptionsStore);

    const queryOptionsStore = derived(
      [timeAndFilterStore, topNStageQuery, visibleStore],
      ([$timeAndFilterStore, $topNStageQuery, $visible]) => {
        const { timeRange, where, hasTimeSeries } = $timeAndFilterStore;
        const topNStageData = $topNStageQuery?.data?.data;
        const enabled =
          $visible &&
          canQueryWithTimeRange(hasTimeSeries, timeRange) &&
          !!measures?.length &&
          (isMultiMeasure || !!dimensions?.length) &&
          (!isMultiMeasure &&
          !Array.isArray(config.stage?.sort) &&
          stageDimensionName
            ? topNStageData !== undefined
            : true);

        let combinedWhere: V1Expression | undefined = getFilterWithNullHandling(
          where,
          isMultiMeasure ? undefined : config.stage,
        );

        let includedStageValues: string[] = [];

        // Apply topN filter for stage dimension (only in dimension mode)
        if (!isMultiMeasure) {
          if (Array.isArray(config.stage?.sort)) {
            includedStageValues = config.stage.sort;
          } else if (topNStageData?.length && stageDimensionName) {
            includedStageValues = topNStageData.map(
              (d) => d[stageDimensionName] as string,
            );
          }

          if (stageDimensionName) {
            if (isNewest()) this.customSortStageItems = includedStageValues;
          }
          // No stage values means the top-N query found none, so there is
          // nothing to narrow to, and an `IN` with no values is rejected by the
          // runtime. The base filter above already matches what that query matched.
          if (stageDimensionName && includedStageValues.length > 0) {
            const filterForTopStageValues = createInExpression(
              stageDimensionName,
              includedStageValues,
            );
            combinedWhere = mergeFilters(
              combinedWhere,
              filterForTopStageValues,
            );
          }
        }

        // Store combinedWhere for use in BaseChart
        if (isNewest()) this.combinedWhere.set(combinedWhere);

        const queryOptions = getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions,
            where: combinedWhere,
            sort: stageSort ? [stageSort] : undefined,
            timeRange,
            limit: limit?.toString(),
          },
          {
            query: {
              enabled,
              placeholderData: keepPreviousData,
            },
          },
        );

        return queryOptions;
      },
    );

    const query = createQuery(queryOptionsStore);
    return combineChartDataQuery(query, [topNStageQuery], visibleStore);
  }

  getChartDomainValues() {
    return {}; // no-op
  }

  chartTitle(fields: ChartFieldsMap): string {
    const config = get(this.spec);
    const isMultiMeasure = config.breakdownMode === "measures";

    if (isMultiMeasure) {
      const measuresLabel = this.getMultiMeasures(config.measure)
        .map((m) => fields[m]?.displayName || m)
        .join(", ");
      return `${measuresLabel} funnel`;
    } else {
      const { measure, stage } = config;
      const measureLabel = measure?.field
        ? fields[measure.field]?.displayName || measure.field
        : "";
      const stageLabel = stage?.field
        ? fields[stage.field]?.displayName || stage.field
        : "";

      return stageLabel
        ? `${measureLabel} funnel by ${stageLabel}`
        : measureLabel;
    }
  }
}
