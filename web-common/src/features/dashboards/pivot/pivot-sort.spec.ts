import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { describe, expect, it } from "vitest";
import {
  decodePivotSort,
  encodePivotSort,
  getPivotSorting,
  parsePivotSortTarget,
  pivotSortTargetsEqual,
} from "./pivot-sort";
import { PIVOT_ROW_HEADER_KEY } from "./pivot-constants";
import { getSortForAccessor } from "./pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotDataStoreConfig,
} from "./types";

function makeConfig(
  overrides: Partial<PivotDataStoreConfig> = {},
): PivotDataStoreConfig {
  return {
    measureNames: ["revenue"],
    rowDimensionNames: ["country"],
    colDimensionNames: ["region", "segment"],
    allMeasures: [],
    allDimensions: [],
    whereFilter: createAndExpression([]),
    pivot: {
      sorting: [],
    },
    time: {
      timeStart: undefined,
      timeEnd: undefined,
      timeZone: "UTC",
      timeDimension: "timestamp",
    },
    isFlat: false,
    ...overrides,
  } as unknown as PivotDataStoreConfig;
}

describe("pivot sort targets", () => {
  it("decodes legacy accessors and follows reordered column axes", () => {
    const config = makeConfig();
    const target = decodePivotSort(
      [{ id: "c0v1_c1v0m0", desc: true }],
      config,
      { region: ["NA", "EU"], segment: ["Consumer", "Enterprise"] },
    );

    expect(target).toEqual({
      measure: "revenue",
      column_values: [
        { dimension: "region", value: "EU" },
        { dimension: "segment", value: "Consumer" },
      ],
      desc: true,
    });
    expect(
      encodePivotSort(target, config, {
        region: ["EU", "NA"],
        segment: ["Enterprise", "Consumer"],
      }),
    ).toEqual([{ id: "c0v0_c1v1m0", desc: true }]);
  });

  it("follows the saved values when the column dimensions are reordered", () => {
    const target = parsePivotSortTarget({
      measure: "revenue",
      column_values: [
        { dimension: "region", value: "EU" },
        { dimension: "segment", value: "Consumer" },
      ],
      desc: true,
    });
    const config = makeConfig({ colDimensionNames: ["segment", "region"] });
    const axes = { segment: ["Enterprise", "Consumer"], region: ["EU", "NA"] };

    const sorting = encodePivotSort(target, config, axes);
    expect(sorting).toEqual([{ id: "c0v1_c1v0m0", desc: true }]);
    expect(
      pivotSortTargetsEqual(target, decodePivotSort(sorting, config, axes)),
    ).toBe(true);
  });

  it.each([null, 1, true, "null", "1"])(
    "round-trips the scalar pivot column value %j",
    (value) => {
      const config = makeConfig({ colDimensionNames: ["region"] });
      const axes = { region: [null, 1, true, "null", "1"] };
      const sorting = [
        { id: `c0v${axes.region.indexOf(value)}m0`, desc: true },
      ];
      const target = decodePivotSort(sorting, config, axes);

      expect(target).toEqual({
        measure: "revenue",
        column_values: [{ dimension: "region", value }],
        desc: true,
      });
      expect(parsePivotSortTarget(target)).toEqual(target);
      expect(encodePivotSort(target, config, axes)).toEqual(sorting);
    },
  );

  it.each([
    { measure: "revenue", desc: true },
    { measure: "revenue", column_values: null, desc: true },
    { measure: "revenue", column_values: [null], desc: true },
    {
      measure: "revenue",
      column_values: [{ dimension: "region" }],
      desc: true,
    },
    {
      measure: "revenue",
      column_values: [{ dimension: "region", value: {} }],
      desc: true,
    },
    { field: "revenue", desc: "true" },
  ])("ignores a malformed default sort %j", (raw) => {
    expect(parsePivotSortTarget(raw)).toBeUndefined();
  });

  it("saves the real row dimension for the measures-on-rows header", () => {
    const config = makeConfig({ measuresOnRows: true });
    const sorting = [{ id: PIVOT_ROW_HEADER_KEY, desc: false }];
    const target = decodePivotSort(sorting, config);
    expect(target).toEqual({ field: "country", desc: false });
    expect(encodePivotSort(target, config)).toEqual(sorting);
    expect(
      getSortForAccessor("country", { ...config, defaultSort: target })
        .sortPivotBy,
    ).toEqual([{ name: "country", desc: false }]);
  });

  it("saves the measure field for a pivot without column dimensions", () => {
    const config = makeConfig({
      colDimensionNames: [],
      measureNames: ["orders", "revenue"],
    });
    const sorting = [{ id: "m1", desc: false }];
    const target = decodePivotSort(sorting, config);
    expect(target).toEqual({ field: "revenue", desc: false });
    expect(encodePivotSort(target, config)).toEqual(sorting);
    expect(
      getSortForAccessor("country", { ...config, defaultSort: target })
        .sortPivotBy,
    ).toEqual([{ name: "revenue", desc: false }]);
  });

  it("builds nested query sorting from a semantic default", () => {
    const config = makeConfig({
      colDimensionNames: ["region"],
      defaultSort: {
        measure: "revenue",
        column_values: [{ dimension: "region", value: "EU" }],
        desc: true,
      },
    });

    const result = getSortForAccessor("country", config, {
      region: ["NA", "EU"],
    });

    expect(result.sortPivotBy).toEqual([{ name: "revenue", desc: true }]);
    expect(result.where?.cond?.exprs?.[0]?.cond?.exprs?.[0]?.ident).toBe(
      "region",
    );
    expect(result.where?.cond?.exprs?.[0]?.cond?.exprs?.[1]?.val).toBe("EU");
  });

  it("prefers interactive sorting, then a saved target, then sort_by", () => {
    const config = makeConfig({
      colDimensionNames: ["region"],
      defaultSort: {
        measure: "revenue",
        column_values: [{ dimension: "region", value: "EU" }],
        desc: true,
      },
      initialSorting: [{ id: "country", desc: false }],
    });

    expect(getPivotSorting(config, { region: ["NA", "EU"] })).toEqual([
      { id: "c0v1m0", desc: true },
    ]);
    expect(getPivotSorting(config, { region: ["NA"] })).toEqual([
      { id: "country", desc: false },
    ]);
    expect(
      getPivotSorting(
        {
          ...config,
          pivot: { ...config.pivot, sorting: [{ id: "revenue", desc: false }] },
        },
        { region: ["NA", "EU"] },
      ),
    ).toEqual([{ id: "revenue", desc: false }]);
  });

  it.each([COMPARISON_DELTA, COMPARISON_PERCENT])(
    "falls back to the same measure when a saved %s comparison sort disappears",
    (suffix) => {
      const comparison = `revenue${suffix}`;
      const config = makeConfig({
        isFlat: true,
        colDimensionNames: [],
        measureNames: ["spend", "revenue", comparison],
        defaultSort: { field: comparison, desc: false },
      });
      expect(getPivotSorting(config)).toEqual([
        { id: comparison, desc: false },
      ]);
      expect(
        getPivotSorting({ ...config, measureNames: ["spend", "revenue"] }),
      ).toEqual([{ id: "revenue", desc: false }]);
    },
  );

  it("keeps the selected pivot column value when its comparison is switched off", () => {
    const config = makeConfig({
      colDimensionNames: ["region"],
      measureNames: ["spend", "revenue"],
      defaultSort: {
        measure: `revenue${COMPARISON_DELTA}`,
        column_values: [{ dimension: "region", value: "EU" }],
        desc: true,
      },
    });
    const axes = { region: ["NA", "EU"] };
    expect(getPivotSorting(config, axes)).toEqual([
      { id: "c0v1m1", desc: true },
    ]);
    expect(getSortForAccessor("country", config, axes)).toMatchObject({
      sortPivotBy: [{ name: "revenue", desc: true }],
      sortsByColumnValue: true,
    });
  });

  it("does not fall back from a missing comparison field to a dimension", () => {
    const config = makeConfig({
      isFlat: true,
      rowDimensionNames: ["country"],
      defaultSort: { field: `country${COMPARISON_DELTA}`, desc: true },
    });
    expect(getPivotSorting(config)).toEqual([]);
  });

  it("ignores a stale legacy accessor without falling back to the default", () => {
    const config = makeConfig({
      colDimensionNames: ["region"],
      pivot: { sorting: [{ id: "c0v99m0", desc: true }] },
      defaultSort: { field: "revenue", desc: true },
    } as Partial<PivotDataStoreConfig>);

    expect(
      getSortForAccessor("country", config, { region: ["NA", "EU"] }),
    ).toMatchObject({ sortPivotBy: [] });
  });
});
