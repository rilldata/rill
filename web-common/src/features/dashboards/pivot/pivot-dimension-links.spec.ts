import type { CellContext } from "tanstack-table-8-svelte-5";
import { describe, expect, it } from "vitest";
import { URI_DIMENSION_SUFFIX } from "../dashboard-utils";
import { getColumnDefForPivot } from "./pivot-column-definition";
import {
  PivotChipType,
  type PivotDataRow,
  type PivotDataStoreConfig,
} from "./types";

/**
 * Builds the pivot's column definitions for a single URI dimension
 * and returns the link its cell renders for a row whose resolved URI is `uri`.
 */
function dimensionCellHref(isFlat: boolean, uri: string) {
  const config = {
    measureNames: [],
    rowDimensionNames: ["site"],
    colDimensionNames: [],
    allMeasures: [],
    allDimensions: [{ name: "site", displayName: "Site" }],
    pivot: {
      columns: [{ id: "site", title: "Site", type: PivotChipType.Dimension }],
    },
    time: { timeDimension: "ts", timeZone: "UTC" },
    isFlat,
  } as unknown as PivotDataStoreConfig;

  const columnDef = getColumnDefForPivot(config, undefined, {}).find(
    (column) => column.id === "site",
  )!;
  const cell = columnDef.cell as (
    context: CellContext<PivotDataRow, unknown>,
  ) => unknown;
  const rendered = cell({
    row: {
      original: { site: "Example", [`site${URI_DIMENSION_SUFFIX}`]: uri },
      depth: 0,
    },
    getValue: () => "Example",
  } as unknown as CellContext<PivotDataRow, unknown>);
  return (rendered as { props?: { href?: string } })?.props?.href;
}

describe.each([
  ["flat", true],
  ["nested", false],
])("%s pivot dimension links", (_, isFlat) => {
  it.each([
    ["https://example.com/a?b=1&c=2", "https://example.com/a?b=1&c=2"],
    ["mailto:team@example.com", "mailto:team@example.com"],
    ["example.com/a", "https://example.com/a"],
  ])("links the URI %s", (uri, expected) => {
    expect(dimensionCellHref(isFlat, uri)).toBe(expected);
  });

  it.each([
    "javascript:alert(document.domain)",
    "JavaScript:alert(document.domain)",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
  ])("does not link the URI %s", (uri) => {
    expect(dimensionCellHref(isFlat, uri)).toBeUndefined();
  });
});
