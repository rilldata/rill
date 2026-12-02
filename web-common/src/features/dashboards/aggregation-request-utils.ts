import {
  ephemeralMeasureNameSet,
  mapEphemeralMeasuresForRequest,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import { getAggregationDimensionFromFieldName } from "@rilldata/web-common/features/dashboards/aggregation-request/dimension-utils.ts";
import { getComparisonRequestMeasures } from "@rilldata/web-common/features/dashboards/dashboard-utils.ts";
import { MeasureModifierSuffixRegex } from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry.ts";
import { ComparisonModifierSuffixRegex } from "@rilldata/web-common/features/dashboards/pivot/types.ts";
import {
  convertTimeManagerComparisonRangeToV1TimeRange,
  convertTimeManagerRangeToV1TimeRange,
} from "@rilldata/web-common/features/dashboards/time-controls/time-range-mappers.ts";
import type {
  V1ExploreSpec,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationRequest,
  V1MetricsViewAggregationSort,
} from "@rilldata/web-common/runtime-client";
import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";

export type AggregationRequestUpdater = (
  aggregationRequest: V1MetricsViewAggregationRequest,
) => V1MetricsViewAggregationRequest;

export function buildAggregationRequest(
  baseAggregationRequest: V1MetricsViewAggregationRequest,
  updaters: AggregationRequestUpdater[],
) {
  let aggregationRequest = baseAggregationRequest;
  for (const updater of updaters) {
    aggregationRequest = updater(aggregationRequest);
  }
  return aggregationRequest;
}

export const aggregationRequestWithTimeRange = (
  timeFilterManager: TimeFilterManager,
) => {
  return (aggregationRequest: V1MetricsViewAggregationRequest) => {
    const timeRange = convertTimeManagerRangeToV1TimeRange(timeFilterManager);
    const comparisonTimeRange = convertTimeManagerComparisonRangeToV1TimeRange(
      timeFilterManager,
      timeRange,
    );
    return {
      ...aggregationRequest,
      timeRange,
      comparisonTimeRange,
    };
  };
};

export const aggregationRequestWithRowsAndColumns = ({
  exploreSpec,
  rows,
  columns,
  showTimeComparison,
  selectedTimezone,
  ephemeralMeasures,
}: {
  exploreSpec: V1ExploreSpec;
  rows: string[];
  columns: string[];
  showTimeComparison: boolean;
  selectedTimezone: string;
  ephemeralMeasures?: EphemeralMeasureDef[];
}) => {
  return (aggregationRequest: V1MetricsViewAggregationRequest) => {
    const isFlat = rows.length === 0;
    const ephemeralMeasureNames = ephemeralMeasureNameSet(ephemeralMeasures);
    const isMeasure = (field: string) =>
      exploreSpec.measures?.includes(field) || ephemeralMeasureNames.has(field);

    // The measures sit in the columns, or in the rows when measures are on rows.
    // Measures are one axis, so a measure in the rows puts them all on rows,
    // and rows that start with a dimension put the measures after the row
    // dimensions (see placePivotRows).
    const measuresOnRows = !isFlat && rows.some(isMeasure);
    const measuresLast = measuresOnRows && !isMeasure(rows[0]);
    const measures = mapEphemeralMeasuresForRequest(
      [...rows, ...columns].filter(isMeasure).flatMap((measureName) => {
        const group: V1MetricsViewAggregationMeasure[] = [
          { name: measureName },
        ];

        if (showTimeComparison && aggregationRequest.comparisonTimeRange) {
          group.push(...getComparisonRequestMeasures(measureName));
        }

        return group;
      }),
      ephemeralMeasures,
    );

    // Get dimensions defined as rows
    const dimensionsFromRows: V1MetricsViewAggregationDimension[] = rows
      .filter((row) => !isMeasure(row))
      .map((row) =>
        getAggregationDimensionFromFieldName(row, selectedTimezone),
      );

    // Get dimensions defined as columns
    const dimensionsFromColumns: V1MetricsViewAggregationDimension[] = columns
      .filter((col) => !isMeasure(col))
      .map((col) =>
        getAggregationDimensionFromFieldName(col, selectedTimezone),
      );

    // only add column dimensions as pivot if it is a non-flat view
    const pivotOn = !isFlat
      ? dimensionsFromColumns.map((d) => d.alias ?? d.name!)
      : [];

    // Get the full list of dimensions
    const dimensions = [...dimensionsFromRows, ...dimensionsFromColumns];

    // Get the updated sort based on the new measures and dimensions
    const updatedAggregationSort = getUpdatedAggregationSort({
      aggregationRequest,
      measures,
      dimensions,
      pivotOn,
      measuresOnRows,
      selectedTimezone,
    });

    return {
      ...aggregationRequest,
      measures,
      dimensions,
      pivotOn: !pivotOn.length ? undefined : pivotOn,
      pivotMeasuresOnRows: measuresOnRows || undefined,
      pivotMeasuresLast: measuresLast || undefined,
      sort: updatedAggregationSort,
    };
  };
};

/**
 * Splits dimensions and measures from a {@link V1MetricsViewAggregationRequest} into
 * logical rows and columns based on the request's pivot configuration.
 *
 * @returns An object containing:
 *   - `rows`: Dimensions that are not part of the pivot (specified by `pivotedOn` field in the request)
 *   - `dimensionColumns`: Dimensions that are part of the pivot (specified by `pivotedOn` field in the request)
 *   - `measures`: Measure fields that represent the values in the table, includes just the base measures.
 *   - `measuresOnRows`: Whether the measures are rows of the table (`pivotMeasuresOnRows` in the request) rather than columns.
 *   - `measuresLast`: Whether measures on rows come after the row dimensions (`pivotMeasuresLast` in the request) rather than before them.
 */
export function splitDimensionsAndMeasuresAsRowsAndColumns(
  aggregationRequest: V1MetricsViewAggregationRequest,
) {
  const pivotedOn = new Set<string>(aggregationRequest.pivotOn ?? []);
  const measuresOnRows = !!aggregationRequest.pivotMeasuresOnRows;
  const isFlat = aggregationRequest.pivotOn === undefined && !measuresOnRows;

  const rows =
    aggregationRequest.dimensions?.filter(
      (dimension) =>
        !isFlat &&
        !pivotedOn.has(dimension.alias!) &&
        !pivotedOn.has(dimension.name!),
    ) ?? [];

  const dimensionColumns =
    aggregationRequest.dimensions?.filter(
      (dimension) =>
        isFlat ||
        pivotedOn.has(dimension.alias!) ||
        pivotedOn.has(dimension.name!),
    ) ?? [];

  const measures =
    aggregationRequest.measures?.filter(
      (measure) =>
        !MeasureModifierSuffixRegex.test(measure.name!) &&
        !ComparisonModifierSuffixRegex.test(measure.name!),
    ) ?? [];

  return {
    rows,
    dimensionColumns,
    measures,
    measuresOnRows,
    measuresLast: measuresOnRows && !!aggregationRequest.pivotMeasuresLast,
  };
}

function getUpdatedAggregationSort({
  aggregationRequest,
  measures,
  dimensions,
  pivotOn,
  measuresOnRows,
  selectedTimezone,
}: {
  aggregationRequest: V1MetricsViewAggregationRequest;
  measures: V1MetricsViewAggregationMeasure[];
  dimensions: V1MetricsViewAggregationDimension[];
  pivotOn: string[];
  measuresOnRows: boolean;
  selectedTimezone: string;
}) {
  // Measures on rows is a pivot even without pivoted dimensions: the measures are rows, so they cannot be sorted on.
  const hasPivot = pivotOn.length > 0 || measuresOnRows;
  const sort: V1MetricsViewAggregationSort[] =
    (aggregationRequest.sort
      ?.map((s) => {
        const isMeasure = measures.find((m) => m.name === s.name);
        // We cannot sort by measure when pivoting.
        if (isMeasure) return hasPivot ? undefined : s;

        const dim = getAggregationDimensionFromFieldName(
          s.name!,
          selectedTimezone,
        );
        const field = dim.alias ?? dim.name!;
        const isDimension = dimensions.find(
          (d) => (!!d.alias && d.alias === dim.alias) || d.name === dim.name,
        );
        return isDimension && !pivotOn.includes(field)
          ? {
              ...s,
              name: field,
            }
          : undefined;
      })
      .filter(Boolean) as V1MetricsViewAggregationSort[]) ?? [];

  // Old sort is still valid. So retain it
  if (sort.length > 0) {
    return sort;
  }

  // Get the sort from the 1st measure
  let sortField: string | undefined = measures?.[0]?.name;
  let sortFieldIsMeasure = !!sortField;
  // If there is no measure or if we are pivoting the get the 1st non-pivoted dimension
  if (!sortField || hasPivot) {
    const nonPivotedDimension = dimensions.find(
      (d) => !pivotOn.includes(d.alias ?? d.name!),
    );
    sortField = nonPivotedDimension?.alias || nonPivotedDimension?.name;
    sortFieldIsMeasure = false;
  }

  if (!sortField) {
    return [];
  }

  return [
    {
      desc: sortFieldIsMeasure,
      name: sortField,
    },
  ];
}
