import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants";
import { useDimensionSearch } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-filter-values";
import { getDimensionDisplayName } from "@rilldata/web-common/features/dashboards/filters/getDisplayName";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import {
  forEachIdentifier,
  getValuesInExpression,
  isExpressionUnsupported,
  isSubqueryExpression,
  matchExpressionByName,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type {
  MetricsViewSpecDimension,
  V1Expression,
} from "@rilldata/web-common/runtime-client";
import { V1Operation } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { derived, readable } from "svelte/store";
import type { AtLeast } from "../types";
import type { DashboardDataSources } from "./types";

export const selectedDimensionValues = (
  client: RuntimeClient,
  metricsViewNames: string[],
  whereFilter: V1Expression | undefined,
  dimensionName: string,
  timeStart?: string,
  timeEnd?: string,
) => {
  // if it is a complex filter unsupported by UI then no values are selected
  if (!whereFilter || isExpressionUnsupported(whereFilter) || !dimensionName)
    return readable({
      isFetching: false,
      isLoading: false,
      // This will be replaced with an "Advanced Filter" pill.
      // So do not error here to make sure leaderboards work.
      error: null,
      data: [],
    });

  const dimExpr = whereFilter.cond?.exprs?.find(
    (e) => matchExpressionByName(e, dimensionName) && !isSubqueryExpression(e),
  );
  if (!dimExpr?.cond?.op)
    return readable({
      isFetching: false,
      isLoading: false,
      error: null,
      // No filter present. So selected values are empty
      data: [],
    });

  if (
    dimExpr.cond.op === V1Operation.OPERATION_IN ||
    dimExpr.cond.op === V1Operation.OPERATION_NIN
  ) {
    return readable({
      isFetching: false,
      isLoading: false,
      error: null,
      data: [...new Set(getValuesInExpression(dimExpr) as string[])],
    });
  }

  if (
    dimExpr.cond.op === V1Operation.OPERATION_LIKE ||
    dimExpr.cond.op === V1Operation.OPERATION_NLIKE
  ) {
    return useDimensionSearch(client, metricsViewNames, dimensionName, {
      mode: DimensionFilterMode.Contains,
      searchText: (dimExpr.cond?.exprs?.[1]?.val as string) ?? "",
      values: [],
      timeStart,
      timeEnd,
      enabled: true,
    });
  }

  return readable({
    isFetching: false,
    isLoading: false,
    error: new Error("Unknown dimension filter"),
    data: [],
  });
};

export const useSelectedValuesForCompareDimension = (ctx: StateManagers) => {
  return derived(
    [ctx.metricsViewName, ctx.dashboardStore],
    ([metricsViewName, exploreState], set) =>
      ctx.expressionFilterManager
        .getSelectedDimensionValuesStore(
          ctx.runtimeClient,
          metricsViewName,
          exploreState.selectedComparisonDimension ?? "",
        )
        .subscribe(set),
  ) as ReturnType<typeof selectedDimensionValues>;
};

/**
 * Selected values for `dimensionName` as they appear in `whereFilter`.
 * Returns undefined when the values cannot be read off the expression,
 * a contains filter for example, where they come from a search query instead.
 */
export function getSelectedValuesInFilter(
  whereFilter: V1Expression | undefined,
  dimensionName: string,
): string[] | undefined {
  if (!whereFilter || isExpressionUnsupported(whereFilter) || !dimensionName)
    return undefined;

  const dimExpr = whereFilter.cond?.exprs?.find(
    (e) => matchExpressionByName(e, dimensionName) && !isSubqueryExpression(e),
  );
  // No filter on the dimension, so nothing is selected.
  if (!dimExpr?.cond?.op) return [];

  if (
    dimExpr.cond.op === V1Operation.OPERATION_IN ||
    dimExpr.cond.op === V1Operation.OPERATION_NIN
  ) {
    return [...new Set(getValuesInExpression(dimExpr) as string[])];
  }

  return undefined;
}

export const getWhereFilterExpressionIndex = (
  dashData: AtLeast<DashboardDataSources, "dashboard">,
): ((name: string) => number | undefined) => {
  return (name: string) =>
    dashData.dashboard.whereFilter?.cond?.exprs?.findIndex(
      (e) => matchExpressionByName(e, name) && !isSubqueryExpression(e),
    );
};

type MetricsViewName = string;
export type DimensionFilterItem = {
  name: string;
  label: string;
  mode: DimensionFilterMode;
  dimensions: Map<MetricsViewName, MetricsViewSpecDimension>;
  selectedValues?: string[];
  inputText?: string;
  isInclude?: boolean;
  pinned?: boolean;
  required?: boolean;
  missingRequired?: boolean;
};

export function getDimensionFiltersMap(
  dimensionIdMap: Map<string, MetricsViewSpecDimension>,
  filter: V1Expression | undefined,
  dimensionsWithInlistFilter: string[],
  metricsViewName: string | undefined,
): Map<string, DimensionFilterItem> {
  if (!filter || !metricsViewName) return new Map();
  const filteredDimensions: Map<string, DimensionFilterItem> = new Map();
  const addedDimension = new Set<string>();
  forEachIdentifier(filter, (e, ident) => {
    if (addedDimension.has(ident) || !dimensionIdMap.has(ident)) return;
    const dim = dimensionIdMap.get(ident);
    if (!dim) {
      return;
    }
    addedDimension.add(ident);

    const op = e.cond?.op;
    if (op === V1Operation.OPERATION_IN || op === V1Operation.OPERATION_NIN) {
      const isInListMode = dimensionsWithInlistFilter.includes(ident);
      filteredDimensions.set(ident, {
        name: ident,
        label: getDimensionDisplayName(dim),
        mode: isInListMode
          ? DimensionFilterMode.InList
          : DimensionFilterMode.Select,
        selectedValues: getValuesInExpression(e),
        isInclude: e.cond?.op === V1Operation.OPERATION_IN,
        inputText: undefined,
        pinned: false,

        dimensions: new Map<string, MetricsViewSpecDimension>([
          [metricsViewName, dim],
        ]),
      });
    } else if (
      op === V1Operation.OPERATION_LIKE ||
      op === V1Operation.OPERATION_NLIKE
    ) {
      filteredDimensions.set(ident, {
        name: ident,
        label: getDimensionDisplayName(dim),
        mode: DimensionFilterMode.Contains,
        selectedValues: [],
        inputText: e.cond?.exprs?.[1]?.val?.toString?.() ?? "",
        isInclude: e.cond?.op === V1Operation.OPERATION_LIKE,
        dimensions: new Map<string, MetricsViewSpecDimension>([
          [metricsViewName, dim],
        ]),
        pinned: false,
      });
    }
  });

  return filteredDimensions;
}

export function getDimensionFilters(
  dimensionIdMap: Map<string, MetricsViewSpecDimension>,
  filter: V1Expression | undefined,
  dimensionsWithInlistFilter: string[],
  metricsViewName: string | undefined,
) {
  return Array.from(
    getDimensionFiltersMap(
      dimensionIdMap,
      filter,
      dimensionsWithInlistFilter,
      metricsViewName,
    ).values(),
  );
}

export const dimensionFilterSelectors = {};
