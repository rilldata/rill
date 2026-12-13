import { render, waitFor } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import { FormatPreset } from "@rilldata/web-common/lib/number-formatting/humanizer-types";
import { SortType } from "../proto-state/derived-types";
import TDDTable from "./TDDTable.svelte";
import type { TableData } from "./types";

// The real `regular-table` sizes its virtual viewport from layout measurements,
// which jsdom does not provide, so it never draws body rows.
// This stand-in draws every cell and then runs the style listeners,
// which is where `RegularTable` writes the renderers' HTML into the cells.
vi.mock("regular-table", () => ({}));

type DataListener = (
  x0: number,
  y0: number,
  x1: number,
  y1: number,
) => Promise<{
  data: unknown[][];
  row_headers: unknown[][];
  column_headers: unknown[][];
}>;

class FakeRegularTable extends HTMLElement {
  private dataListener: DataListener | undefined;
  private styleListeners: (() => void)[] = [];
  private meta = new WeakMap<Element, Record<string, unknown>>();

  setDataListener(listener: DataListener) {
    this.dataListener = listener;
  }

  addStyleListener(listener: () => void) {
    this.styleListeners.push(listener);
  }

  getMeta(element: Element) {
    return this.meta.get(element);
  }

  invalidate() {}

  scrollToCell() {}

  async draw() {
    if (!this.dataListener) return;
    const { data, row_headers, column_headers } = await this.dataListener(
      0,
      0,
      100,
      100,
    );

    const table = document.createElement("table");
    const headerRow = table.createTHead().insertRow();
    row_headers[0]?.forEach((_, x) => {
      this.addCell(headerRow, "th", {
        row_header_x: x,
        column_header_y: 0,
      }).classList.add("rt-group-corner");
    });
    column_headers.forEach((column, x) =>
      this.addCell(headerRow, "th", {
        x,
        column_header_y: 0,
        value: column[0],
      }),
    );

    const body = table.createTBody();
    row_headers.forEach((rowHeader, y) => {
      const row = body.insertRow();
      rowHeader.forEach((value, x) =>
        this.addCell(row, "th", {
          row_header: rowHeader,
          row_header_x: x,
          y,
          value,
        }),
      );
      data.forEach((column, x) =>
        this.addCell(row, "td", { x, y, value: column[y] }),
      );
    });

    this.replaceChildren(table);
    this.styleListeners.forEach((listener) => listener());
  }

  private addCell(
    row: HTMLTableRowElement,
    tag: "th" | "td",
    meta: Record<string, unknown>,
  ) {
    const cell = document.createElement(tag);
    this.meta.set(cell, meta);
    row.appendChild(cell);
    return cell;
  }
}
customElements.define("regular-table", FakeRegularTable);

const MARKUP = `<img src="x" onerror="window.tddInjected = true">`;

function makeTableData(
  rows: { value: string | null; uri?: string | null }[],
  body: TableData["body"] = [rows.map((_, i) => i + 1).concat(rows.length + 1)],
): TableData {
  return {
    rowCount: rows.length + 1,
    fixedColCount: 2,
    columnCount: 1,
    rowHeaderData: [
      [{ value: "Total" }, { value: "100", spark: "" }],
      ...rows.map((row) => [row, { value: "50", spark: "" }]),
    ],
    columnHeaderData: [[{ value: new Date("2024-01-01T00:00:00Z") }]],
    body,
    selectedValues: [],
  };
}

const baseProps = {
  dimensionLabel: "Publisher",
  measureLabel: "Impressions",
  excludeMode: false,
  sortDirection: false,
  sortType: SortType.DIMENSION,
  measure: { name: "impressions", formatPreset: FormatPreset.HUMANIZE },
  highlightedRow: undefined,
  highlightedColStart: undefined,
  highlightedColEnd: undefined,
  pinIndex: -1,
  comparing: "dimension" as const,
  onHighlight: () => {},
  timeFormatter: (date: Date) => date.toISOString().slice(0, 10),
};

async function renderTable(
  props: Partial<typeof baseProps> & {
    tableData: TableData;
  },
) {
  const { container } = render(TDDTable, {
    props: { ...baseProps, ...props },
  });
  await waitFor(() =>
    expect(container.querySelectorAll("regular-table tbody tr")).toHaveLength(
      props.tableData.rowCount,
    ),
  );
  const table = container.querySelector("regular-table")!;
  return {
    table,
    // The first header cell of a row holds the dimension value.
    dimensionCell: (y: number) =>
      table.querySelector(`tbody tr:nth-child(${y + 1}) th`)!,
    cornerCell: (x: number) =>
      table.querySelectorAll("thead th.rt-group-corner")[x],
  };
}

describe("TDDTable", () => {
  it("renders dimension values as text, not markup", async () => {
    const { table, dimensionCell } = await renderTable({
      tableData: makeTableData([{ value: MARKUP }]),
    });

    expect(table.querySelector("img")).toBeNull();
    expect(dimensionCell(1).textContent).toContain(MARKUP);
  });

  it("renders the dimension and measure labels as text, not markup", async () => {
    const { table, cornerCell } = await renderTable({
      dimensionLabel: `Publisher ${MARKUP}`,
      measureLabel: `Impressions ${MARKUP}`,
      tableData: makeTableData([{ value: "Google" }]),
    });

    expect(table.querySelector("img")).toBeNull();
    expect(cornerCell(0).textContent).toContain(`Publisher ${MARKUP}`);
    expect(cornerCell(1).textContent).toContain(`Impressions ${MARKUP}`);
  });

  it("renders time column headers and body values as text, not markup", async () => {
    const { table } = await renderTable({
      timeFormatter: () => MARKUP,
      tableData: makeTableData([{ value: "Google" }], [[MARKUP, "50"]]),
    });

    expect(table.querySelector("img")).toBeNull();
    expect(
      table.querySelector("thead th:not(.rt-group-corner)")!.textContent,
    ).toBe(MARKUP);
    expect(table.querySelector("tbody td")!.textContent).toBe(MARKUP);
  });

  it("keeps the styling, icons and links of ordinary values", async () => {
    const uri = "https://example.com/?publisher=Ben&Jerry's";
    const { table, dimensionCell, cornerCell } = await renderTable({
      tableData: {
        ...makeTableData([
          { value: `Ben & Jerry's "Scoop"`, uri },
          { value: null },
        ]),
        selectedValues: [`Ben & Jerry's "Scoop"`],
      },
    });

    // Totals row is bold.
    expect(dimensionCell(0).querySelector(".font-semibold")?.textContent).toBe(
      "Total",
    );

    // Characters that are special in HTML display literally,
    // the selected value keeps its checkmark icon,
    // and the link keeps its exact URL.
    const value = dimensionCell(1);
    expect(value.querySelector(".truncate")?.textContent).toBe(
      `Ben & Jerry's "Scoop"`,
    );
    expect(value.querySelector("svg")).not.toBeNull();
    const link = value.querySelector("a.tdd-uri-link")!;
    expect(link.getAttribute("href")).toBe(uri);
    expect(link.querySelector("svg")).not.toBeNull();

    // Null values are shown as an italic "null".
    const nullValue = dimensionCell(2).querySelector(".truncate")!;
    expect(nullValue.textContent).toBe("null");
    expect(nullValue.classList).toContain("italic");

    // The header keeps its sort arrow.
    expect(cornerCell(0).textContent).toContain("Publisher");
    expect(cornerCell(0).querySelector("svg")).not.toBeNull();
    expect(table.querySelector("img")).toBeNull();
  });

  it("links only URIs with an http, https or mailto scheme", async () => {
    const uris = [
      "https://example.com/a",
      "mailto:team@example.com",
      "example.com/b",
      "javascript:alert(document.domain)",
      "JavaScript:alert(document.domain)",
      "data:text/html,<script>alert(1)</script>",
      "vbscript:msgbox(1)",
    ];
    const { dimensionCell } = await renderTable({
      tableData: makeTableData(
        uris.map((uri, i) => ({ value: `Value ${i}`, uri })),
      ),
    });

    const hrefs = uris.map(
      (_, i) =>
        dimensionCell(i + 1)
          .querySelector("a.tdd-uri-link")
          ?.getAttribute("href") ?? null,
    );
    expect(hrefs).toEqual([
      "https://example.com/a",
      "mailto:team@example.com",
      "https://example.com/b",
      null,
      null,
      null,
      null,
    ]);
  });
});
