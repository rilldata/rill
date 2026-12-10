import type { PathOption } from "@rilldata/web-common/components/navigation/breadcrumbs/types";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
import { resourceKey } from "@rilldata/web-common/features/resources/overview-utils";
import {
  ComparisonDeltaAbsoluteSuffix,
  ComparisonDeltaPreviousSuffix,
  ComparisonDeltaRelativeSuffix,
} from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry";
import { sanitiseExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { DashboardState_LeaderboardSortType } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import type {
  MetricsViewSpecDimension,
  QueryServiceMetricsViewAggregationBody,
  V1Expression,
  V1MetricsViewAggregationMeasure,
  V1Resource,
} from "@rilldata/web-common/runtime-client";
import { SortType } from "./proto-state/derived-types";
import type { TimeControlState } from "./time-controls/time-control-store";

/**
 * Returns a sanitized column name appropriate for use in e.g. filters.
 *
 * Even though this is a one-liner, we externalize it as a function
 * becuase it is used in a few places and we want to make sure we
 * are consistent in how we handle this.
 */
export function getDimensionColumn(
  dimension: MetricsViewSpecDimension,
): string {
  return (dimension?.column || dimension?.name) as string;
}

export function prepareSortedQueryBody(
  dimensionName: string,
  measureNames: string[],
  timeControls: TimeControlState,
  // Note: sortMeasureName may be null if we are sorting by dimension values
  sortMeasureName: string | null,
  sortType: SortType,
  sortAscending: boolean,
  whereFilterForDimension: V1Expression,
  limit: number,
): QueryServiceMetricsViewAggregationBody {
  const measures = measureNames.map(
    (n) =>
      <V1MetricsViewAggregationMeasure>{
        name: n,
      },
  );

  let apiSortName = sortMeasureName;
  if (sortType === SortType.DIMENSION || sortMeasureName === null) {
    apiSortName = dimensionName;
  }

  if (
    timeControls.showTimeComparison &&
    !!timeControls.selectedComparisonTimeRange &&
    sortMeasureName
  ) {
    // insert beside the correct measure
    measures.splice(
      measures.findIndex((m) => m.name === sortMeasureName),
      0,
      ...getComparisonRequestMeasures(sortMeasureName),
    );
    if (apiSortName === sortMeasureName) {
      // only update if the sort was on measure
      switch (sortType) {
        case DashboardState_LeaderboardSortType.DELTA_ABSOLUTE:
          apiSortName += ComparisonDeltaAbsoluteSuffix;
          break;
        case DashboardState_LeaderboardSortType.DELTA_PERCENT:
          apiSortName += ComparisonDeltaRelativeSuffix;
          break;
      }
    }
  }

  return {
    dimensions: [
      {
        name: dimensionName,
      },
    ],
    measures,
    timeRange: {
      start: timeControls.timeStart,
      end: timeControls.timeEnd,
    },
    ...(timeControls.selectedComparisonTimeRange &&
    timeControls.showTimeComparison
      ? {
          comparisonTimeRange: {
            start: timeControls.comparisonTimeStart,
            end: timeControls.comparisonTimeEnd,
          },
        }
      : {}),
    sort: apiSortName
      ? [
          {
            desc: !sortAscending,
            name: apiSortName,
          },
        ]
      : [],
    where: sanitiseExpression(whereFilterForDimension, undefined),
    limit: limit.toString(),
    offset: "0",
  };
}

/**
 * Gets comparison based measures used in MetricsViewAggregationRequest
 */
export function getComparisonRequestMeasures(
  measureName: string,
): V1MetricsViewAggregationMeasure[] {
  return [
    {
      name: measureName + ComparisonDeltaPreviousSuffix,
      comparisonValue: {
        measure: measureName,
      },
    },
    {
      name: measureName + ComparisonDeltaAbsoluteSuffix,
      comparisonDelta: {
        measure: measureName,
      },
    },
    {
      name: measureName + ComparisonDeltaRelativeSuffix,
      comparisonRatio: {
        measure: measureName,
      },
    },
  ];
}

export const URI_DIMENSION_SUFFIX = "__rill_uri";

export function getURIRequestMeasure(
  dimensionName: string,
): V1MetricsViewAggregationMeasure {
  return {
    name: dimensionName + URI_DIMENSION_SUFFIX,
    uri: {
      dimension: dimensionName,
    },
  };
}

// URI dimension values come from data, so only these schemes become links;
// others such as `javascript:` or `data:` can run script when clicked.
const LINK_SCHEMES = new Set(["http", "https", "mailto"]);

// uri template or "true" string literal or undefined
export function makeHref(
  uriTemplateOrBoolean: string | boolean | null,
  dimensionValue: string,
) {
  if (!uriTemplateOrBoolean) {
    return undefined;
  }

  // temporary fix where uriTemplateOrBoolean is coming in as 0/1 instead of false/true
  if (typeof uriTemplateOrBoolean === "number") {
    uriTemplateOrBoolean = Boolean(uriTemplateOrBoolean);
  }

  // TODO: what should the value be if uriTemplateOrBoolean=false?
  let uri = dimensionValue;
  if (typeof uriTemplateOrBoolean === "string") {
    uri = uriTemplateOrBoolean.replace(/\s/g, "");
  }

  const scheme = /^([a-zA-Z][a-zA-Z\d+\-.]*):/.exec(uri)?.[1];
  if (!scheme) return "https://" + uri;
  return LINK_SCHEMES.has(scheme.toLowerCase()) ? uri : undefined;
}

/**
 * Resolves the external link href for a dimension cell from the row's resolved
 * URI field (requested via `getURIRequestMeasure`). Returns undefined when the
 * dimension has no URI to link to.
 */
export function makeDimensionHref(
  rowData: Record<string, unknown> | undefined,
  dimensionName: string,
  dimensionValue: string,
): string | undefined {
  const resolvedUri = rowData?.[dimensionName + URI_DIMENSION_SUFFIX] as
    | string
    | null
    | undefined;
  return makeHref(resolvedUri ?? null, dimensionValue);
}

export function getBreadcrumbOptions(
  exploreResources: V1Resource[],
  canvasResources: V1Resource[],
): Map<string, PathOption> {
  // Same order as Rill Cloud's dashboard switcher: canvases first, then explores, each by name.
  const groups = [
    {
      resources: canvasResources,
      resourceKind: ResourceKind.Canvas,
      section: "canvas",
      getDisplayName: (resource: V1Resource) =>
        resource.canvas?.spec?.displayName,
    },
    {
      resources: exploreResources,
      resourceKind: ResourceKind.Explore,
      section: "explore",
      getDisplayName: (resource: V1Resource) =>
        resource.explore?.state?.validSpec?.displayName,
    },
  ];
  const byName = (a: V1Resource, b: V1Resource) =>
    (a.meta?.name?.name ?? "").localeCompare(b.meta?.name?.name ?? "");

  // Keyed by kind as well as name: an explore and a canvas may share a name.
  const options = new Map<string, PathOption>();
  for (const { resources, resourceKind, section, getDisplayName } of groups) {
    for (const resource of [...resources].sort(byName)) {
      const name = resource.meta?.name?.name;
      if (!name) continue;

      options.set(resourceKey(resourceKind, name), {
        label: getDisplayName(resource) || name,
        section,
        depth: 0,
        param: name.toLowerCase(),
        resourceKind,
      });
    }
  }

  return options;
}
