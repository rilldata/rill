import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { describe, expect, it } from "vitest";
import {
  getColumnFiltersForPage,
  sliceColumnAxesDataForDef,
} from "./pivot-infinite-scroll";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotDataRow,
  type PivotDataStoreConfig,
} from "./types";

function getConfig(measureNames: string[]): PivotDataStoreConfig {
  return {
    measureNames,
    rowDimensionNames: ["publisher"],
    colDimensionNames: ["domain"],
    allMeasures: [],
    allDimensions: [],
    whereFilter: createAndExpression([]),
    pivot: {
      rows: [],
      columns: [],
      sorting: [],
      expanded: {},
      columnPage: 1,
      rowPage: 1,
      enableComparison: false,
      tableMode: "nest",
      activeCell: null,
      showTotalsColumn: true,
      showTotalsRow: true,
    },
    time: {
      timeStart: undefined,
      timeEnd: undefined,
      timeZone: "UTC",
      timeDimension: "timestamp",
    },
    enableComparison: false,
    comparisonTime: undefined,
    searchText: undefined,
    isFlat: false,
  };
}

// A totals row with the grand total of the first measure,
// and one leaf column per measure under each domain value.
function getTotalsRow(domainCount: number, measureCount: number) {
  const totalsRow: PivotDataRow = { publisher: "Total", impressions: 1 };
  for (let v = 0; v < domainCount; v++) {
    for (let m = 0; m < measureCount; m++) totalsRow[`c0v${v}m${m}`] = 1;
  }
  return totalsRow;
}

describe("sliceColumnAxesDataForDef", () => {
  const domains = Array.from({ length: 30 }, (_, i) => `domain-${i}`);

  it("counts the leaf columns it keeps and the ones the data has", () => {
    // 30 domains with 3 measures each make 90 leaf columns. The first page
    // holds 50 of them, which reaches into the 17th domain, and every measure
    // of that domain is rendered.
    const result = sliceColumnAxesDataForDef(
      getConfig(["impressions", "clicks", "spend"]),
      { domain: domains },
      getTotalsRow(30, 3),
    );

    expect(result.axes.domain).toEqual(domains.slice(0, 17));
    expect(result.shownColumns).toBe(51);
    expect(result.totalColumns).toBe(90);
  });

  it("keeps every column when they fit on the page", () => {
    const result = sliceColumnAxesDataForDef(
      getConfig(["impressions"]),
      { domain: domains },
      getTotalsRow(30, 1),
    );

    expect(result.axes.domain).toEqual(domains);
    expect(result.shownColumns).toBe(30);
    expect(result.totalColumns).toBe(30);
  });
});

describe("column paging with measures on rows", () => {
  const measures = ["impressions", "clicks", "spend", "ctr", "cpm"];
  const config: PivotDataStoreConfig = {
    ...getConfig(measures),
    measuresOnRows: true,
  };

  it("pages the column values, which every measure row shares", () => {
    // The totals row has a cell per measure under each of the 12 values, but
    // the measure rows share one column per value, so all 12 fit on the page.
    const months = Array.from({ length: 12 }, (_, i) => `month-${i}`);
    const totalsRow = getTotalsRow(12, measures.length);

    const result = sliceColumnAxesDataForDef(
      config,
      { domain: months },
      totalsRow,
    );
    expect(result.axes.domain).toEqual(months);
    expect(result.shownColumns).toBe(12);
    expect(result.totalColumns).toBe(12);

    // The cell query asks for the same columns
    expect(
      getColumnFiltersForPage(config, { domain: months }, totalsRow).filters,
    ).toEqual([createInExpression("domain", months)]);
  });

  it("counts a column per value slot while comparing", () => {
    const comparing: PivotDataStoreConfig = {
      ...config,
      enableComparison: true,
      measureNames: measures.flatMap((name) => [
        name,
        `${name}${COMPARISON_DELTA}`,
        `${name}${COMPARISON_PERCENT}`,
      ]),
    };
    const values = Array.from({ length: 60 }, (_, i) => `domain-${i}`);

    // A page holds 150 leaf columns while comparing: 50 values of 3 slots
    const result = sliceColumnAxesDataForDef(
      comparing,
      { domain: values },
      getTotalsRow(60, comparing.measureNames.length),
    );
    expect(result.axes.domain).toEqual(values.slice(0, 50));
    expect(result.shownColumns).toBe(150);
    expect(result.totalColumns).toBe(180);
  });

  it("pages the measure rows alone as the measures on columns do", () => {
    // Without row dimensions the measure rows come from the totals-row query,
    // and no cell query needs its columns bounded. Country × Day: the first
    // country has data for the last 10 days and the second for all 100.
    const day = "timestamp_rill_TIME_GRAIN_DAY";
    const measuresOnly: PivotDataStoreConfig = {
      ...config,
      rowDimensionNames: [],
      colDimensionNames: ["country", day],
    };
    const days = Array.from({ length: 100 }, (_, i) => `day-${i}`);
    // The single-slot totals row (see withMeasureGroup)
    const totalsRow: PivotDataRow = {};
    for (let d = 90; d < 100; d++) totalsRow[`c0v0_c1v${d}m0`] = 1;
    for (let d = 0; d < 100; d++) totalsRow[`c0v1_c1v${d}m0`] = 1;

    const result = sliceColumnAxesDataForDef(
      measuresOnly,
      { country: ["A", "B"], [day]: days },
      totalsRow,
    );
    expect(result.columnKeys).toBeUndefined();
    expect(result.shownColumns).toBe(110);
    expect(result.totalColumns).toBe(110);
  });

  it("ends a page before its query covers more combinations than a page", () => {
    // Country × Day: the first country has data for the last 10 days and the
    // second for all 100
    const day = "timestamp_rill_TIME_GRAIN_DAY";
    const days = Array.from({ length: 100 }, (_, i) =>
      new Date(Date.UTC(2024, 0, 1 + i)).toISOString(),
    );
    const countryByDay: PivotDataStoreConfig = {
      ...config,
      colDimensionNames: ["country", day],
    };
    const axes = { country: ["A", "B"], [day]: days };
    const totalsRow: PivotDataRow = {};
    const add = (country: number, d: number) =>
      measures.forEach((_, m) => {
        totalsRow[`c0v${country}_c1v${d}m${m}`] = 1;
      });
    for (let d = 90; d < 100; d++) add(0, d);
    for (let d = 0; d < 100; d++) add(1, d);
    const onPage = (columnPage: number) => ({
      ...countryByDay,
      pivot: { ...countryByDay.pivot, columnPage },
    });

    // The second country's first day would widen the query to both
    // countries over all 100 days: 110 combinations
    const first = sliceColumnAxesDataForDef(onPage(1), axes, totalsRow);
    expect(first.columnKeys).toHaveLength(10);
    expect(first.shownColumns).toBe(10);
    expect(first.totalColumns).toBe(110);
    const firstQuery = getColumnFiltersForPage(onPage(1), axes, totalsRow);
    expect(firstQuery.filters).toEqual([createInExpression("country", ["A"])]);
    expect(firstQuery.timeFilters[0]).toMatchObject({
      timeStart: days[90],
      timeEnd: days[99],
    });

    // The next pages hold 50 days of the second country each
    expect(
      sliceColumnAxesDataForDef(onPage(2), axes, totalsRow).shownColumns,
    ).toBe(60);
    const secondQuery = getColumnFiltersForPage(onPage(2), axes, totalsRow);
    expect(secondQuery.filters).toEqual([createInExpression("country", ["B"])]);
    expect(secondQuery.timeFilters[0]).toMatchObject({
      timeStart: days[0],
      timeEnd: days[49],
    });
  });
});
