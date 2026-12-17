import type { VirtualizedTableColumns } from "@rilldata/web-common/components/virtualized-table/types";
import type {
  MetricsViewSpecDimension,
  V1MetricsViewAggregationResponse,
} from "@rilldata/web-common/runtime-client";
import type { ConnectError } from "@connectrpc/connect";
import type { QueryObserverResult } from "@tanstack/svelte-query";
import type { DimensionTableRow } from "../../dimension-table/dimension-table-types";
import {
  prepareDimensionTableRows,
  prepareVirtualizedDimTableColumns,
} from "../../dimension-table/dimension-table-utils";
import { activeMeasureName, isValidPercentOfTotal } from "./active-measure";
import { allMeasures, visibleMeasures } from "./measures";
import type { DashboardDataSources } from "./types";

export const primaryDimension = (
  dashData: DashboardDataSources,
): MetricsViewSpecDimension | undefined => {
  const dimName = dashData.dashboard.selectedDimensionName;
  return dashData.validMetricsView?.dimensions?.find(
    (dim) => dim.name === dimName,
  );
};

export const virtualizedTableColumns =
  (
    dashData: DashboardDataSources,
  ): ((
    tableRows: Record<string, any>[],
    // Not ideal to take this as a param (same applies to prepareDimTableRows).
    // The other option was to thread through TimeFilterManager.getTimeControlStore(). Hopefully this improves a lot
    isTimeComparisonActive: boolean,
    activeMeasures?: string[],
  ) => VirtualizedTableColumns[]) =>
  (tableRows, isTimeComparisonActive, activeMeasures) => {
    const dimension = primaryDimension(dashData);

    if (!dimension) return [];

    // temporary filter for advanced measures
    const measures = visibleMeasures(dashData).filter(
      (m) => !m.window && !m.requiredDimensions?.length,
    );

    // We always use the max value as total for bar values
    const maxValues: { [key: string]: number } = {};
    measures.map((m) => {
      if (!m.name) return;

      const numericValues = tableRows
        .map((row) => {
          const value = row[m.name!];
          return typeof value === "number" && isFinite(value)
            ? Math.abs(value)
            : null;
        })
        .filter(Boolean) as number[];
      maxValues[m.name] = Math.max(...numericValues);
    });

    return prepareVirtualizedDimTableColumns(
      dashData.dashboard,
      measures,
      maxValues,
      dimension,
      isTimeComparisonActive,
      isValidPercentOfTotal(dashData),
      activeMeasures,
    );
  };

export const prepareDimTableRows =
  (
    dashData: DashboardDataSources,
  ): ((
    sortedQuery: QueryObserverResult<
      V1MetricsViewAggregationResponse,
      ConnectError
    >,
    unfilteredTotal: number | { [key: string]: number },
    isTimeComparisonActive: boolean,
  ) => DimensionTableRow[]) =>
  (sortedQuery, unfilteredTotal, isTimeComparisonActive) => {
    const dimension = primaryDimension(dashData);

    if (!dimension) return [];

    const dimensionColumn = dimension.name ?? "";
    const leaderboardSortByMeasureName = activeMeasureName(dashData);

    // FIXME: should this really be all measures, or just visible measures?
    const measures = allMeasures(dashData);

    return prepareDimensionTableRows(
      sortedQuery?.data?.data ?? [],
      measures,
      leaderboardSortByMeasureName,
      dimensionColumn,
      isTimeComparisonActive,
      isValidPercentOfTotal(dashData),
      unfilteredTotal,
    );
  };

export const dimensionTableSelectors = {
  /**
   * gets the VirtualizedTableColumns array for the dimension table.
   */
  virtualizedTableColumns,

  /**
   * gets the MetricsViewSpecDimension for the dimension table's
   * primary dimension.
   */
  primaryDimension,

  /**
   * A readable containaing a function that will prepare
   * the dimension table rows for given a sorted query
   * and unfiltered total.
   */
  prepareDimTableRows,
};
