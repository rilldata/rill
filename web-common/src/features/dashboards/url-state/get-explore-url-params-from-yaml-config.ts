import { getMetricsViewTimeRangeFromExploreQueryOptions } from "@rilldata/web-common/features/dashboards/selectors.ts";
import { getExploreFieldNames } from "@rilldata/web-common/features/dashboards/stores/validate-and-clean-explore-state";
import { getValidComparisonOption } from "@rilldata/web-common/features/dashboards/time-controls/time-range-store";
import {
  toVisibleDimensionsUrlParam,
  toVisibleMeasuresUrlParam,
} from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters";
import { getExploreDefaultFilter } from "@rilldata/web-common/features/dashboards/url-state/getDefaultExplorePreset";
import {
  ExploreUrlWebView,
  ToURLParamSortTypeMap,
} from "@rilldata/web-common/features/dashboards/url-state/mappers";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params";
import { getExploreValidSpecQueryOptions } from "@rilldata/web-common/features/explores/selectors";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { ISODurationToTimePreset } from "@rilldata/web-common/lib/time/ranges";
import { isoDurationToFullTimeRange } from "@rilldata/web-common/lib/time/ranges/iso-ranges";
import {
  TokenToV1TimeGrain,
  V1TimeGrainToToken,
} from "@rilldata/web-common/lib/time/new-grains";
import { TimeRangePreset } from "@rilldata/web-common/lib/time/types";
import {
  V1ExploreComparisonMode,
  type V1ExploreSpec,
  type V1MetricsViewSpec,
  type V1TimeRangeSummary,
} from "@rilldata/web-common/runtime-client";
import { createQuery } from "@tanstack/svelte-query";
import { derived, type Readable } from "svelte/store";

/**
 * Url params for the fields the yaml config sets, used to fill in params other sources leave out.
 * Params are left out when the defaults name no field that still exists,
 * so that the cascading merge fills them from the next source.
 */
export function getExploreUrlParamsFromYAMLConfig(
  metricsViewSpec: V1MetricsViewSpec,
  exploreSpec: V1ExploreSpec,
  timeRangeSummary: V1TimeRangeSummary | undefined,
) {
  const urlParams = new URLSearchParams();
  // Expanding a dimension stays on the explore view.
  urlParams.set(ExploreStateURLParams.WebView, ExploreUrlWebView.Explore);

  const defaultPreset = exploreSpec.defaultPreset;
  if (!defaultPreset) return urlParams;

  // Only fields the metrics view still defines can be queried. See getExploreFieldNames.
  const exploreFields = getExploreFieldNames(metricsViewSpec, exploreSpec);
  const measures = new Set(exploreFields.measures);
  const dimensions = new Set(exploreFields.dimensions);

  if (metricsViewSpec.timeDimension && timeRangeSummary) {
    if (defaultPreset.timeRange) {
      urlParams.set(ExploreStateURLParams.TimeRange, defaultPreset.timeRange);
    }

    if (defaultPreset.timezone) {
      urlParams.set(ExploreStateURLParams.TimeZone, defaultPreset.timezone);
    }

    switch (defaultPreset.comparisonMode) {
      case V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_TIME:
        urlParams.set(
          ExploreStateURLParams.ComparisonTimeRange,
          defaultPreset.compareTimeRange ||
            (getDefaultComparisonTimeRangeName(
              exploreSpec,
              defaultPreset.timeRange ?? TimeRangePreset.LAST_12_MONTHS,
              defaultPreset.timezone,
              timeRangeSummary,
            ) ??
              ""),
        );
        break;

      case V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_DIMENSION:
        urlParams.set(
          ExploreStateURLParams.ComparisonDimension,
          (defaultPreset.comparisonDimension &&
          dimensions.has(defaultPreset.comparisonDimension)
            ? defaultPreset.comparisonDimension
            : exploreFields.dimensions[0]) ?? "",
        );
        break;
    }

    // Without a fixed grain the url leaves it out, and `TimeFilterManager` derives it from the range.
    if (defaultPreset.timeRange && defaultPreset.timeGrain) {
      urlParams.set(
        ExploreStateURLParams.TimeGrain,
        V1TimeGrainToToken[TokenToV1TimeGrain[defaultPreset.timeGrain]] ?? "",
      );
    }
  }

  const whereFilter = getExploreDefaultFilter(
    metricsViewSpec,
    exploreSpec,
    exploreFields,
  );
  if (whereFilter?.cond?.exprs?.length) {
    urlParams.set(
      ExploreStateURLParams.Filters,
      convertExpressionToFilterParam(whereFilter, []),
    );
  }

  const visibleMeasures = defaultPreset.measures?.filter((m) =>
    measures.has(m),
  );
  if (visibleMeasures?.length) {
    urlParams.set(
      ExploreStateURLParams.VisibleMeasures,
      toVisibleMeasuresUrlParam(visibleMeasures, exploreSpec)!,
    );
  }

  const visibleDimensions = defaultPreset.dimensions?.filter((d) =>
    dimensions.has(d),
  );
  if (visibleDimensions?.length) {
    urlParams.set(
      ExploreStateURLParams.VisibleDimensions,
      toVisibleDimensionsUrlParam(
        visibleDimensions,
        exploreSpec,
        metricsViewSpec,
      )!,
    );
  }

  if (
    defaultPreset.exploreExpandedDimension &&
    dimensions.has(defaultPreset.exploreExpandedDimension)
  ) {
    urlParams.set(
      ExploreStateURLParams.ExpandedDimension,
      defaultPreset.exploreExpandedDimension,
    );
  }

  const sortBy =
    defaultPreset.exploreSortBy && measures.has(defaultPreset.exploreSortBy)
      ? defaultPreset.exploreSortBy
      : visibleMeasures?.[0];
  if (sortBy) {
    urlParams.set(ExploreStateURLParams.SortBy, sortBy);
  }

  if (defaultPreset.exploreSortType) {
    urlParams.set(
      ExploreStateURLParams.SortType,
      ToURLParamSortTypeMap[defaultPreset.exploreSortType] ?? "",
    );
  }

  if ("exploreSortAsc" in defaultPreset) {
    urlParams.set(
      ExploreStateURLParams.SortDirection,
      defaultPreset.exploreSortAsc ? "ASC" : "DESC",
    );
  }

  const leaderboardMeasures = defaultPreset.exploreLeaderboardMeasures?.filter(
    (m) => measures.has(m),
  );
  if (leaderboardMeasures?.length) {
    urlParams.set(
      ExploreStateURLParams.LeaderboardMeasures,
      leaderboardMeasures.join(","),
    );
  } else if (sortBy) {
    urlParams.set(ExploreStateURLParams.LeaderboardMeasures, sortBy);
  }

  if (defaultPreset.exploreLeaderboardShowContextForAllMeasures !== undefined) {
    urlParams.set(
      ExploreStateURLParams.LeaderboardShowContextForAllMeasures,
      defaultPreset.exploreLeaderboardShowContextForAllMeasures
        ? "true"
        : "false",
    );
  }

  return urlParams;
}

export function createUrlForExploreYAMLDefaultState(
  client: RuntimeClient,
  exploreNameStore: Readable<string>,
) {
  const validSpecQuery = createQuery(
    getExploreValidSpecQueryOptions(client, exploreNameStore),
  );
  const timeRangeQuery = createQuery(
    getMetricsViewTimeRangeFromExploreQueryOptions(client, exploreNameStore),
  );

  return derived(
    [validSpecQuery, timeRangeQuery],
    ([validSpecResp, timeRangeResp]) => {
      const urlParams = getExploreUrlParamsFromYAMLConfig(
        validSpecResp.data?.metricsViewSpec ?? {},
        validSpecResp.data?.exploreSpec ?? {},
        timeRangeResp.data?.timeRangeSummary,
      );
      return `?${urlParams.toString()}`;
    },
  );
}

function getDefaultComparisonTimeRangeName(
  exploreSpec: V1ExploreSpec,
  timeRangeName: string,
  timezone: string | undefined,
  timeRangeSummary: V1TimeRangeSummary,
) {
  const timePreset = ISODurationToTimePreset(timeRangeName, true);
  if (!timePreset) return undefined;

  const allTimeRange = {
    name: TimeRangePreset.ALL_TIME,
    start: new Date(timeRangeSummary.min!),
    end: new Date(timeRangeSummary.max!),
  };

  const timeRange = isoDurationToFullTimeRange(
    timePreset,
    allTimeRange.start,
    allTimeRange.end,
    timezone,
  );

  const comparisonTimeRangeName = getValidComparisonOption(
    exploreSpec.timeRanges,
    timeRange,
    undefined,
    allTimeRange,
    timezone,
  );

  return comparisonTimeRangeName;
}
