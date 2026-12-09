import { describe, expect, it } from "vitest";
import { LOADING_CELL } from "./pivot-constants";
import { buildExpandKey } from "./pivot-expand-keys";
import {
  getExpandLevelRowLimit,
  getRowExpansion,
  isExpandedByLevel,
  MAX_EXPAND_LEVELS,
  toExpandedOverrides,
} from "./pivot-expand-level";
import type { PivotDataRow } from "./types";

describe("getRowExpansion", () => {
  const dims = ["country", "city", "channel"];
  const key = (...values: string[]) =>
    buildExpandKey(dims.slice(0, values.length), values);
  // Nested rows keep every depth's value under the first row dimension.
  const unloaded = (value: string): PivotDataRow => ({
    country: value,
    subRows: [{ country: LOADING_CELL }],
  });
  const loaded = (value: string, children: string[]): PivotDataRow => ({
    country: value,
    subRows: children.map(unloaded),
  });
  // Opens rows down to channel, 2 children per row: an unloaded country
  // takes 3 rows for its cities and "Show more", and 3 for each city's.
  const pivot = { expandLevel: 2, rowLimit: 2, expanded: {} };

  it("opens rows in table order while the rows they add fit", () => {
    const data = [unloaded("US"), unloaded("IN"), unloaded("CA")];
    const { keys, levelKeys, closedByBudget } = getRowExpansion(
      pivot,
      dims,
      data,
      { budget: 20 },
    );
    expect(keys).toEqual([key("US"), key("IN")]);
    expect([...levelKeys]).toEqual([key("US"), key("IN")]);
    expect(closedByBudget).toBe(true);
    expect(
      getRowExpansion(pivot, dims, data, { budget: 27 }).closedByBudget,
    ).toBe(false);
  });

  it("opens a row partway when only its first rows fit", () => {
    const data = [
      unloaded("US"),
      loaded("IN", ["Mumbai", "Delhi"]),
      unloaded("CA"),
    ];
    // US takes 9 rows; IN takes 2 for its cities and 3 for Mumbai's channels.
    expect(getRowExpansion(pivot, dims, data, { budget: 14 }).keys).toEqual([
      key("US"),
      key("IN"),
      key("IN", "Mumbai"),
    ]);
  });

  it("opens later rows once a row's children load with fewer rows", () => {
    const before = [unloaded("US"), unloaded("IN"), unloaded("CA")];
    expect(getRowExpansion(pivot, dims, before, { budget: 18 }).keys).toEqual([
      key("US"),
      key("IN"),
    ]);

    const after = [loaded("US", ["Chicago"]), unloaded("IN"), unloaded("CA")];
    expect(getRowExpansion(pivot, dims, after, { budget: 18 }).keys).toEqual([
      key("US"),
      key("US", "Chicago"),
      key("IN"),
      key("CA"),
    ]);
  });

  it("counts the measure rows of the last row dimension", () => {
    // With 2 measures on rows each channel row takes 3 rows,
    // so an unloaded city takes 2 * 3 + 1 = 7 and an unloaded country 3 + 2 * 7 = 17.
    // US takes 17, IN 1 and Mumbai 7, which leaves 2: too few for CA's 3 cities.
    const data = [unloaded("US"), loaded("IN", ["Mumbai"]), unloaded("CA")];
    expect(
      getRowExpansion(pivot, dims, data, { measureRows: 2, budget: 27 }).keys,
    ).toEqual([key("US"), key("IN"), key("IN", "Mumbai")]);
    // Without measure rows the same budget also opens CA.
    expect(getRowExpansion(pivot, dims, data, { budget: 27 }).keys).toEqual([
      key("US"),
      key("IN"),
      key("IN", "Mumbai"),
      key("CA"),
    ]);
  });

  it("lists fewer children when a full set would not fit in the budget", () => {
    // With 20 measures on rows each device takes 21 rows,
    // so 100 devices and "Show more" (2,101 rows) would never fit in 2,000.
    expect(getExpandLevelRowLimit({ rowLimit: 100 }, 21)).toBe(95);
    const data = [unloaded("US"), unloaded("IN")];
    expect(
      getRowExpansion(
        { expandLevel: 1, rowLimit: 100, expanded: {} },
        ["country", "device"],
        data,
        { measureRows: 20 },
      ).keys,
    ).toEqual([key("US")]);
  });

  it("keeps a row open when Show more lists more children than the level's", () => {
    // Show more raised US to 4 cities. US still takes 2 rows, and Chicago and Austin 3 each;
    // Boston and Denver take no room and stay closed, so CA's 9 rows still fit.
    const data = [
      loaded("US", ["Chicago", "Austin", "Boston", "Denver"]),
      unloaded("CA"),
    ];
    expect(getRowExpansion(pivot, dims, data, { budget: 17 }).keys).toEqual([
      key("US"),
      key("US", "Chicago"),
      key("US", "Austin"),
      key("CA"),
    ]);
  });

  it("applies hand toggles on top, without moving the budget", () => {
    const data = [unloaded("US"), loaded("IN", ["Mumbai"]), unloaded("CA")];
    const { keys, levelKeys } = getRowExpansion(
      // US closed by hand still holds its rows, so CA stays closed;
      // IN, past the budget, is opened by hand and its city stays closed.
      { ...pivot, expanded: { [key("US")]: false, [key("IN")]: true } },
      dims,
      data,
      { budget: 9 },
    );
    expect(keys).toEqual([key("IN")]);
    expect([...levelKeys]).toEqual([key("US")]);
  });
});

describe("MAX_EXPAND_LEVELS", () => {
  // Two row dimensions past the cap, one loaded row each.
  const dims = Array.from({ length: MAX_EXPAND_LEVELS + 2 }, (_, i) => `d${i}`);
  const row = (depth: number): PivotDataRow =>
    depth === dims.length - 1
      ? { d0: "v" }
      : { d0: "v", subRows: [row(depth + 1)] };
  const key = (depth: number) =>
    buildExpandKey(dims.slice(0, depth), Array(depth).fill("v"));
  const pivot = { expandLevel: dims.length - 1, expanded: {} };

  it("opens rows down to the last row dimension under the cap", () => {
    const { keys } = getRowExpansion(pivot, dims, [row(0)]);
    expect(keys).toEqual(
      Array.from({ length: MAX_EXPAND_LEVELS - 1 }, (_, i) => key(i + 1)),
    );
    expect(isExpandedByLevel(pivot, key(MAX_EXPAND_LEVELS - 1))).toBe(true);
    expect(isExpandedByLevel(pivot, key(MAX_EXPAND_LEVELS))).toBe(false);
  });
});

describe("toExpandedOverrides", () => {
  const us = buildExpandKey(["country"], ["US"]);
  const usCa = buildExpandKey(["country", "state"], ["US", "CA"]);

  it("stores a toggle only where it differs from the expand level", () => {
    const pivot = { expanded: {} };
    const levelKeys = new Set([us]);
    // Closing a row the level opened is stored as a hand toggle.
    const closed = toExpandedOverrides(pivot, levelKeys, { [us]: true }, {});
    expect(closed).toEqual({ [us]: false });

    // Reopening it hands it back to the level.
    expect(
      toExpandedOverrides({ expanded: closed }, levelKeys, {}, { [us]: true }),
    ).toEqual({});

    // Opening a row the level leaves closed is stored as a hand toggle.
    expect(
      toExpandedOverrides(
        pivot,
        levelKeys,
        { [us]: true },
        { [us]: true, [usCa]: true },
      ),
    ).toEqual({ [usCa]: true });
  });

  it("keeps the other open rows when closing one while every row is open", () => {
    const india = buildExpandKey(["country"], ["IN"]);
    expect(
      toExpandedOverrides(
        { expanded: true },
        new Set(),
        { [us]: true, [india]: true },
        { [india]: true },
      ),
    ).toEqual({ [india]: true });
  });
});
