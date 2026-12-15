import { toEphemeralMeasuresParam } from "@rilldata/web-common/features/dashboards/ephemeral-measures/url-param";
import { referencedEphemeralMeasures } from "@rilldata/web-common/features/dashboards/ephemeral-measures/url-state";
import { toPivotFormattingParam } from "@rilldata/web-common/features/dashboards/pivot/pivot-formatting-param";
import {
  type PivotChipData,
  PivotChipType,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { SortDirection } from "@rilldata/web-common/features/dashboards/proto-state/derived-types";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import type { TimeControlState } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { cleanUrlParams } from "@rilldata/web-common/features/dashboards/url-state/clean-url-params";
import {
  compressUrlParams,
  shouldCompressParams,
} from "@rilldata/web-common/features/dashboards/url-state/compression";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters";
import { FromLegacySortTypeMap } from "@rilldata/web-common/features/dashboards/url-state/legacyMappers";
import {
  ExploreUrlWebView,
  FromActivePageMap,
  ToURLParamSortTypeMap,
  ToURLParamTDDChartMap,
  ToURLParamTimeDimensionMap,
  ToURLParamViewMap,
} from "@rilldata/web-common/features/dashboards/url-state/mappers";
import {
  ExploreStateKeyToURLParamMap,
  ExploreStateURLParams,
} from "@rilldata/web-common/features/dashboards/url-state/url-params";
import { arrayOrderedEquals } from "@rilldata/web-common/lib/arrayUtils";
import { V1TimeGrainToToken } from "@rilldata/web-common/lib/time/new-grains";
import {
  TimeComparisonOption,
  type TimeRange,
  TimeRangePreset,
} from "@rilldata/web-common/lib/time/types";
import { copyParamsToTarget } from "@rilldata/web-common/lib/url-utils";
import { DashboardState_ActivePage } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import {
  type V1ExploreSpec,
  type V1MetricsViewSpec,
} from "@rilldata/web-common/runtime-client";

// The time params `toTimeRangesUrl` writes before the comparison dimension.
const LeadingTimeParams = [
  ExploreStateURLParams.TimeRange,
  ExploreStateURLParams.TimeDimension,
  ExploreStateURLParams.TimeZone,
  ExploreStateURLParams.ComparisonTimeRange,
  ExploreStateURLParams.TimeGrain,
];

/**
 * getCleanedUrlParamsForGoto returns url params with defaults removed.
 * If the params size is greater than a threshold it is compressed as well.
 */
export function getCleanedUrlParamsForGoto(
  exploreSpec: V1ExploreSpec,
  metricsViewSpec: V1MetricsViewSpec,
  partialExploreState: Partial<ExploreState>,
  timeControlsState: TimeControlState | undefined,
  defaultExploreUrlParams: URLSearchParams,
  urlForCompressionCheck?: URL,
  // See `convertPartialExploreStateToUrlParams`.
  filterAndTimeParams?: URLSearchParams,
) {
  // Create params from the explore state
  const stateParams = convertPartialExploreStateToUrlParams(
    exploreSpec,
    metricsViewSpec,
    partialExploreState,
    timeControlsState,
    filterAndTimeParams,
  );

  // Clean the url params of any default or empty values.
  const cleanedUrlParams = cleanUrlParams(stateParams, defaultExploreUrlParams);

  if (!urlForCompressionCheck) return cleanedUrlParams;
  return maybeCompressUrlParams(cleanedUrlParams, urlForCompressionCheck);
}

/**
 * Replaces the params with a single compressed param when they make `url` too long.
 */
export function maybeCompressUrlParams(urlParams: URLSearchParams, url: URL) {
  const urlCopy = new URL(url);
  urlCopy.search = urlParams.toString();
  if (!shouldCompressParams(urlCopy)) return urlParams;

  const compressedUrlParams = new URLSearchParams();
  compressedUrlParams.set(
    ExploreStateURLParams.GzippedParams,
    compressUrlParams(urlParams.toString()),
  );
  return compressedUrlParams;
}

export function convertPartialExploreStateToUrlParams(
  exploreSpec: V1ExploreSpec,
  metricsViewSpec: V1MetricsViewSpec,
  partialExploreState: Partial<ExploreState>,
  // Checked time selections, e.g. a grain not allowed for the range is replaced.
  // Without it the time params are written from `partialExploreState`.
  // TODO: remove once the remaining callers use the time filter manager.
  timeControlsState: TimeControlState | undefined = undefined,
  // The filter and time params written by `ExpressionFilterManager` and `TimeFilterManager`.
  // When set, they replace the ones written from `partialExploreState` and `timeControlsState`.
  filterAndTimeParams?: URLSearchParams,
) {
  const searchParams = new URLSearchParams();

  maybeSetParam(
    searchParams,
    partialExploreState,
    "activePage",
    (ap) =>
      ToURLParamViewMap[
        FromActivePageMap[ap ?? DashboardState_ActivePage.DEFAULT]
      ] ?? ExploreUrlWebView.Explore,
  );

  if (filterAndTimeParams) {
    // In the order `toTimeRangesUrl` writes them, so that a url written from the state keeps its order.
    LeadingTimeParams.forEach((key) => {
      const value = filterAndTimeParams.get(key);
      if (value !== null) searchParams.set(key, value);
    });
    // Written along with the time params below, so dashboards without timeseries leave it out here as well.
    if (metricsViewSpec.timeDimension) {
      maybeSetParam(
        searchParams,
        partialExploreState,
        "selectedComparisonDimension",
      );
    }
    copyParamsToTarget(filterAndTimeParams, searchParams);
  } else if (timeControlsState?.selectedTimeRange) {
    copyParamsToTarget(
      toTimeRangesUrl(partialExploreState, timeControlsState),
      searchParams,
    );
  } else if (!timeControlsState && metricsViewSpec.timeDimension) {
    // Without time controls the ranges and grain are written as the state holds them.
    // The time filter manager corrects them once the range resolves, e.g. a grain not allowed for the range.
    copyParamsToTarget(
      toTimeRangesUrl(partialExploreState, partialExploreState),
      searchParams,
    );
  }

  if (!filterAndTimeParams && "whereFilter" in partialExploreState) {
    let filterParam = "";
    if (partialExploreState.whereFilter?.cond?.exprs?.length) {
      filterParam = convertExpressionToFilterParam(
        partialExploreState.whereFilter,
        partialExploreState.dimensionsWithInlistFilter,
      );
    }

    searchParams.set(ExploreStateURLParams.Filters, filterParam);
  }

  if ("ephemeralMeasures" in partialExploreState) {
    // Only definitions the state references go into the URL; unused ones live
    // in the per-metrics-view library. Always set so deleting or hiding the
    // last one removes it from the URL; cleanUrlParams strips the empty value.
    searchParams.set(
      ExploreStateURLParams.EphemeralMeasures,
      toEphemeralMeasuresParam(
        referencedEphemeralMeasures(partialExploreState),
      ),
    );
  }

  switch (partialExploreState.activePage) {
    case DashboardState_ActivePage.UNSPECIFIED:
    case DashboardState_ActivePage.DEFAULT:
    case DashboardState_ActivePage.DIMENSION_TABLE:
    case undefined:
      copyParamsToTarget(
        toExploreUrlParams(partialExploreState, exploreSpec, metricsViewSpec),
        searchParams,
      );
      break;

    case DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL:
      copyParamsToTarget(
        toTimeDimensionUrlParams(partialExploreState),
        searchParams,
      );
      break;

    case DashboardState_ActivePage.PIVOT:
      copyParamsToTarget(toPivotUrlParams(partialExploreState), searchParams);
      // Since we do a shallow merge, we cannot remove time grain from the state for pivot as it is a deeper key.
      // So this is a patch to remove it from the final url.
      searchParams.delete(ExploreStateURLParams.TimeGrain);
      // TODO: fix the need for this once we move out of V1ExplorePreset in converting url to explore state
      searchParams.delete(ExploreStateURLParams.ComparisonDimension);
      break;
  }

  return searchParams;
}

/**
 * `timeState` holds the ranges and grain to write: the time controls state, or the explore state itself.
 * The range is only written when `timeState` has one.
 */
function toTimeRangesUrl(
  partialExploreState: Partial<ExploreState>,
  timeState: Pick<
    Partial<ExploreState>,
    "selectedTimeRange" | "selectedComparisonTimeRange"
  >,
) {
  const searchParams = new URLSearchParams();

  if (timeState.selectedTimeRange) {
    searchParams.set(
      ExploreStateURLParams.TimeRange,
      toTimeRangeParam(timeState.selectedTimeRange),
    );
  }

  const timeDimension = partialExploreState.selectedTimeDimension;

  if (timeDimension) {
    searchParams.set(ExploreStateURLParams.TimeDimension, timeDimension);
  }

  maybeSetParam(searchParams, partialExploreState, "selectedTimezone");

  if ("selectedComparisonTimeRange" in partialExploreState) {
    const compareTimeRangeParam = partialExploreState.showTimeComparison
      ? toTimeRangeParam(timeState.selectedComparisonTimeRange)
      : undefined;
    searchParams.set(
      ExploreStateURLParams.ComparisonTimeRange,
      compareTimeRangeParam ?? "",
    );
  }

  // Only a fixed grain goes in the URL. In adaptive mode, the default, the grain is derived
  // from the time range on load, so a partial state without the flag also writes no grain.
  if (
    partialExploreState.adaptiveTimeGrain === false &&
    timeState.selectedTimeRange &&
    "interval" in timeState.selectedTimeRange
  ) {
    const mappedTimeGrain =
      V1TimeGrainToToken[timeState.selectedTimeRange.interval ?? ""] ?? "";
    searchParams.set(ExploreStateURLParams.TimeGrain, mappedTimeGrain);
  }

  maybeSetParam(
    searchParams,
    partialExploreState,
    "selectedComparisonDimension",
  );

  if (
    partialExploreState.selectedScrubRange &&
    !partialExploreState.selectedScrubRange.isScrubbing
  ) {
    const scrubbingTimeRange = toTimeRangeParam(
      partialExploreState.selectedScrubRange,
    );
    searchParams.set(
      ExploreStateURLParams.HighlightedTimeRange,
      scrubbingTimeRange,
    );
  }

  return searchParams;
}

export function toTimeRangeParam(timeRange: TimeRange | undefined) {
  if (!timeRange) return "";
  if (
    timeRange.name &&
    timeRange.name !== TimeRangePreset.CUSTOM &&
    timeRange.name !== TimeComparisonOption.CUSTOM
  ) {
    return timeRange.name;
  }

  if (!timeRange.start || !timeRange.end) return "";

  return `${timeRange.start.toISOString()},${timeRange.end.toISOString()}`;
}

function toExploreUrlParams(
  partialExploreState: Partial<ExploreState>,
  exploreSpec: V1ExploreSpec,
  metricsViewSpec: V1MetricsViewSpec,
) {
  const searchParams = new URLSearchParams();

  const visibleMeasuresParam = toVisibleMeasuresUrlParam(
    partialExploreState,
    exploreSpec,
  );
  if (visibleMeasuresParam) {
    searchParams.set(
      ExploreStateURLParams.VisibleMeasures,
      visibleMeasuresParam,
    );
  }

  const visibleDimensionsParam = toVisibleDimensionsUrlParam(
    partialExploreState,
    exploreSpec,
    metricsViewSpec,
  );
  if (visibleDimensionsParam) {
    searchParams.set(
      ExploreStateURLParams.VisibleDimensions,
      visibleDimensionsParam,
    );
  }

  maybeSetParam(searchParams, partialExploreState, "selectedDimensionName");

  maybeSetParam(
    searchParams,
    partialExploreState,
    "leaderboardSortByMeasureName",
  );

  maybeSetParam(
    searchParams,
    partialExploreState,
    "dashboardSortType",
    // TODO: update mappers
    (st) => ToURLParamSortTypeMap[FromLegacySortTypeMap[st ?? ""]],
  );

  maybeSetParam(searchParams, partialExploreState, "sortDirection", (sd) =>
    sd === SortDirection.ASCENDING ? "ASC" : "DESC",
  );

  maybeSetParam(
    searchParams,
    partialExploreState,
    "leaderboardMeasureNames",
    (names) => names?.join(","),
  );

  maybeSetParam(
    searchParams,
    partialExploreState,
    "leaderboardShowContextForAllMeasures",
    (value) => (value ? "true" : "false"),
  );

  maybeSetParam(
    searchParams,
    partialExploreState,
    "dynamicYAxisScale",
    (value) => (value ? "true" : "false"),
  );

  if (partialExploreState.tdd?.chartType) {
    const chartType = ToURLParamTDDChartMap[partialExploreState.tdd.chartType];
    searchParams.set(ExploreStateURLParams.ChartType, chartType ?? "");
  }

  return searchParams;
}

function toVisibleMeasuresUrlParam(
  partialExploreState: Partial<ExploreState>,
  exploreSpec: V1ExploreSpec,
) {
  if (!partialExploreState.visibleMeasures) return undefined;

  if (
    // if the measures are exactly equal to measures from explore then show "*"
    // else the measures are re-ordered, so retain them in url param
    arrayOrderedEquals(
      partialExploreState.visibleMeasures,
      exploreSpec.measures ?? [],
    )
  ) {
    return "*";
  }

  return partialExploreState.visibleMeasures.join(",");
}

function toVisibleDimensionsUrlParam(
  partialExploreState: Partial<ExploreState>,
  exploreSpec: V1ExploreSpec,
  metricsViewSpec: V1MetricsViewSpec,
) {
  if (!partialExploreState.visibleDimensions) return undefined;

  // Filter out time dimensions since they are not rendered in leaderboards
  const timeDimensionNames = new Set(
    metricsViewSpec.dimensions
      ?.filter((d) => d.type === "DIMENSION_TYPE_TIME")
      .map((d) => d.name) ?? [],
  );
  const nonTimeDimensions =
    exploreSpec.dimensions?.filter((d) => !timeDimensionNames.has(d)) ?? [];

  // Also filter time dimensions from visible dimensions for comparison
  const visibleNonTimeDimensions = partialExploreState.visibleDimensions.filter(
    (d) => !timeDimensionNames.has(d),
  );

  if (
    // if the dimensions are exactly equal to non-time dimensions from explore then show "*"
    // else the dimensions are re-ordered, so retain them in url param
    arrayOrderedEquals(visibleNonTimeDimensions, nonTimeDimensions)
  ) {
    return "*";
  }

  return visibleNonTimeDimensions.join(",");
}

function toTimeDimensionUrlParams(partialExploreState: Partial<ExploreState>) {
  const searchParams = new URLSearchParams();
  if (!partialExploreState.tdd) return searchParams;

  searchParams.set(
    ExploreStateURLParams.ExpandedMeasure,
    partialExploreState.tdd.expandedMeasureName ?? "",
  );

  const chartType = ToURLParamTDDChartMap[partialExploreState.tdd.chartType];
  searchParams.set(ExploreStateURLParams.ChartType, chartType ?? "");

  // TODO: pin
  // TODO: what should be done when chartType is set but expandedMeasureName is not

  maybeSetParam(
    searchParams,
    partialExploreState,
    "dynamicYAxisScale",
    (value) => (value ? "true" : "false"),
  );

  return searchParams;
}

function toPivotUrlParams(partialExploreState: Partial<ExploreState>) {
  const searchParams = new URLSearchParams();
  if (
    !partialExploreState.pivot ||
    partialExploreState.activePage !== DashboardState_ActivePage.PIVOT
  ) {
    return searchParams;
  }

  // Undefined for a time chip without a known grain. Such a chip is skipped:
  // an empty name in the url is not a field.
  const mapPivotEntry = (data: PivotChipData): string | undefined => {
    if (data.type === PivotChipType.Time)
      return ToURLParamTimeDimensionMap[data.id] as string | undefined;
    return data.id;
  };

  const rows = partialExploreState.pivot.rows
    .map(mapPivotEntry)
    .filter((entry) => !!entry);
  const rowsParams = rows.join(",");
  searchParams.set(ExploreStateURLParams.PivotRows, rowsParams);

  const cols = partialExploreState.pivot.columns
    .map(mapPivotEntry)
    .filter((entry) => !!entry);
  const colsParams = cols.join(",");

  searchParams.set(ExploreStateURLParams.PivotColumns, colsParams);

  const sort = partialExploreState.pivot.sorting?.[0];
  let sortId = sort?.id;
  if (sortId) {
    if (sortId in ToURLParamTimeDimensionMap) {
      sortId = ToURLParamTimeDimensionMap[sortId];
    } else if (sortId.includes("_rill_")) {
      // Handle TanStack Table time dimension format: {timeDimension}_rill_{grain}
      const grain = sortId.split("_rill_")[1];
      if (grain in ToURLParamTimeDimensionMap) {
        sortId = ToURLParamTimeDimensionMap[grain];
      }
    }
  }

  searchParams.set(ExploreStateURLParams.SortBy, sortId ?? "");

  if (sort) {
    const sortDirParam = sort.desc ? "DESC" : "ASC";
    searchParams.set(ExploreStateURLParams.SortDirection, sortDirParam);
  }

  const tableModeParam = partialExploreState.pivot?.tableMode ?? "nest";
  searchParams.set(ExploreStateURLParams.PivotTableMode, tableModeParam);

  // Only encode rowLimit if it's defined
  if (partialExploreState.pivot?.rowLimit !== undefined) {
    searchParams.set(
      ExploreStateURLParams.PivotRowLimit,
      partialExploreState.pivot.rowLimit.toString(),
    );
  }

  if (partialExploreState.pivot.showTotalsColumn === false) {
    searchParams.set(ExploreStateURLParams.PivotShowTotalsColumn, "false");
  }

  if (partialExploreState.pivot.showTotalsRow === false) {
    searchParams.set(ExploreStateURLParams.PivotShowTotalsRow, "false");
  }

  // "top" is the default, so only "bottom" needs to be in the URL.
  if (partialExploreState.pivot.totalsRowPosition === "bottom") {
    searchParams.set(ExploreStateURLParams.PivotTotalsRowPosition, "bottom");
  }

  // Oldest first is the default, so only newest first needs to be in the URL.
  if (partialExploreState.pivot.timeColumnOrder === "desc") {
    searchParams.set(ExploreStateURLParams.PivotTimeColumnOrder, "desc");
  }

  // Always set so clearing formatting removes it from the URL; cleanUrlParams
  // strips the empty value.
  searchParams.set(
    ExploreStateURLParams.PivotFormatting,
    toPivotFormattingParam(partialExploreState.pivot.measureFormatting),
  );

  // TODO: other fields like expanded state and pin are not supported right now
  return searchParams;
}

function maybeSetParam<K extends keyof ExploreState>(
  searchParams: URLSearchParams,
  partialExploreState: Partial<ExploreState>,
  key: K,
  mapper: (value: Partial<ExploreState>[K]) => string | undefined = (x) =>
    x?.toString(),
) {
  const param = ExploreStateKeyToURLParamMap[key];
  if (
    // Do not set param if the key was not in explore state. This allows for sparse state conversion.
    !(key in partialExploreState) ||
    !param
  ) {
    return;
  }

  const mappedValue = mapper(partialExploreState[key]);
  searchParams.set(param, mappedValue ?? "");
}
