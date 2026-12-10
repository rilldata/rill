import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { describe, expect, it } from "vitest";
import { createPivotBaseQueryPlan } from "./pivot-query-plan";
import type { PivotDataStoreConfig } from "./types";

const MONTH = "timestamp_rill_TIME_GRAIN_MONTH";
const fullRange = {
  start: "2022-01-01T00:00:00.000Z",
  end: "2022-04-01T00:00:00.000Z",
};
const january = {
  start: "2022-01-01T00:00:00.000Z",
  end: "2022-02-01T00:00:00.000Z",
};
const domainFilter = createAndExpression([
  createInExpression("domain", ["a.com"]),
]);

function getPlan(colDimensionNames: string[], sortId: string) {
  const config: PivotDataStoreConfig = {
    measureNames: ["impressions"],
    rowDimensionNames: ["publisher"],
    colDimensionNames,
    allMeasures: [],
    allDimensions: [],
    whereFilter: createAndExpression([]),
    pivot: {
      activeCell: null,
      columnPage: 1,
      columns: [],
      enableComparison: false,
      expanded: {},
      rowPage: 1,
      rows: [],
      sorting: [{ id: sortId, desc: true }],
      tableMode: "nest",
      showTotalsColumn: true,
      showTotalsRow: true,
    },
    time: {
      timeStart: fullRange.start,
      timeEnd: fullRange.end,
      timeZone: "UTC",
      timeDimension: "timestamp",
    },
    comparisonTime: undefined,
    enableComparison: false,
    searchText: undefined,
    isFlat: false,
  };
  return createPivotBaseQueryPlan(config, {
    [MONTH]: [january.start],
    domain: ["a.com"],
  });
}

describe("createPivotBaseQueryPlan", () => {
  // The row axis query of a sort under a column value only covers that
  // column, so the rows' totals need a query of their own.
  it.each([
    {
      column: "month",
      columns: [MONTH],
      sortId: "c0v0m0",
      filter: undefined,
      timeRange: january,
    },
    {
      column: "domain",
      columns: ["domain"],
      sortId: "c0v0m0",
      filter: domainFilter,
      timeRange: fullRange,
    },
    {
      column: "month and domain",
      columns: [MONTH, "domain"],
      sortId: "c0v0_c1v0m0",
      filter: domainFilter,
      timeRange: january,
    },
  ])(
    "queries the totals apart from a sort under a $column column",
    ({ columns, sortId, filter, timeRange }) => {
      expect(getPlan(columns, sortId)).toMatchObject({
        isMeasureSortAccessor: true,
        sortFilteredMeasureBody: [{ name: "impressions", filter }],
        timeRange,
      });
    },
  );

  it("takes the totals from the row axis query of a sort by the Total column", () => {
    expect(getPlan([MONTH], "impressions")).toMatchObject({
      isMeasureSortAccessor: false,
      sortFilteredMeasureBody: [{ name: "impressions" }],
      timeRange: fullRange,
    });
  });
});
