import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { readable, writable } from "svelte/store";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parseDocument } from "yaml";
import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
import type { PropertyInput } from "../controls/control-edit";
import { openFieldControlOnMount } from "./field-control-open";
import FieldControlRow from "./FieldControlRow.svelte";

vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({ instanceId: "default" }),
}));
vi.mock(
  "@rilldata/web-common/features/canvas/state-managers/state-managers",
  () => ({ getCanvasStore: () => ({ canvasEntity: {} }) }),
);
vi.mock("@rilldata/web-common/features/canvas/inspector/selectors", () => ({
  useMetricFieldData: () =>
    readable({
      filteredItems: ["total_bids", "spend", "clicks"],
      displayMap: {
        total_bids: { type: "measure", label: "Total bids" },
        spend: { type: "measure", label: "Spend" },
        clicks: { type: "measure", label: "Clicks" },
      },
    }),
}));

afterEach(cleanup);

const measures: PropertyInput = {
  target: "measures",
  multiple: true,
  allowed: ["measure"],
};
const measure: PropertyInput = {
  target: "measure",
  multiple: false,
  allowed: ["measure"],
};

interface Widget {
  controls?: Record<string, unknown>[];
  kpi_grid: { measure: string; measures: string[] };
}

// A canvas with one KPI widget whose `measure` and `measures` viewers pick.
const YAML = `type: canvas
rows:
  - items:
      - name: kpis
        controls:
          - property: measure
            label: Metric
            options: [total_bids, spend, clicks]
          - property: measures
            options: [total_bids, spend, clicks]
            multiple: true
        kpi_grid:
          metrics_view: bids
          measure: total_bids
          measures: [total_bids, spend]
        width: 12
`;

// Renders the control of a property with its popover open, as it is right after an author
// turns it on.
function setup(property: PropertyInput, fieldsInline = false) {
  const updateEditorContent = vi.fn();
  const forget = vi.fn();
  const component = {
    id: "kpis",
    pathInYAML: ["rows", 0, "items", 0, "kpi_grid"],
    controls: readable([
      {
        level: "item",
        urlKey: "c.kpis.measure",
        control: { target: "measure" },
      },
    ]),
    parent: {
      name: "canvas",
      controls: { forget },
      metricsView: { getTimeDimensionForMetricView: () => readable(undefined) },
      parsedContent: writable(parseDocument(YAML)),
      fileArtifact: {
        editorContent: writable(YAML),
        updateEditorContent,
        saveLocalContent: vi.fn(() => Promise.resolve()),
      },
    },
  } as unknown as BaseCanvasComponent;
  openFieldControlOnMount("kpis", property.target);
  render(FieldControlRow, {
    component,
    property,
    metricsView: "bids",
    fieldsInline,
  });
  // The widget as the editor wrote it last.
  const written = () => {
    const canvas = parseDocument(
      updateEditorContent.mock.lastCall?.[0] as string,
    ).toJSON() as { rows: { items: Widget[] }[] };
    return canvas.rows[0].items[0];
  };
  return { written, forget, updateEditorContent };
}

describe("FieldControlRow", () => {
  it("says which fields viewers pick from, and marks the one the control starts on", () => {
    setup(measure);
    expect(
      screen.getByRole("button", { name: /Viewers pick/ }),
    ).toHaveTextContent("Total bids, Spend +1");
    expect(
      screen.getByRole("radio", { name: "Start on Total bids" }),
    ).toBeChecked();
    expect(
      screen.getByRole("radio", { name: "Start on Spend" }),
    ).not.toBeChecked();
  });

  it("starts the control on another field by writing it to the widget's property", async () => {
    const { written, forget } = setup(measure);
    await fireEvent.click(
      screen.getByRole("radio", { name: "Start on Spend" }),
    );
    expect(written().kpi_grid.measure).toBe("spend");
    expect(written().controls?.[0].options).toEqual([
      "total_bids",
      "spend",
      "clicks",
    ]);
    // What a viewer picked in this session starts over.
    expect(forget).toHaveBeenCalledWith(["c.kpis.measure"]);
  });

  it("shows a single field as buttons or a dropdown, as the author picks", async () => {
    const { written, updateEditorContent } = setup(measure);
    // Three fields show as buttons by themselves, so picking that writes nothing.
    await fireEvent.click(screen.getByRole("button", { name: "Buttons" }));
    expect(updateEditorContent).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", { name: "Dropdown" }));
    expect(written().controls?.[0]).toEqual({
      property: "measure",
      label: "Metric",
      display: "dropdown",
      options: ["total_bids", "spend", "clicks"],
    });
  });

  it("leaves a list of fields to a dropdown", () => {
    setup(measures);
    expect(screen.queryByRole("button", { name: "Dropdown" })).toBeNull();
  });

  it("ticks the fields of a list that show at the start, and keeps the last one ticked", async () => {
    const { written } = setup(measures);
    await fireEvent.click(
      screen.getByRole("checkbox", { name: "Show Clicks at start" }),
    );
    expect(written().kpi_grid.measures).toEqual([
      "total_bids",
      "spend",
      "clicks",
    ]);
    cleanup();

    const single = setup(measures);
    await fireEvent.click(
      screen.getByRole("checkbox", { name: "Show Spend at start" }),
    );
    expect(single.written().kpi_grid.measures).toEqual(["total_bids"]);
  });

  it("keeps the field the control starts on among its fields", async () => {
    const { written } = setup(measure);
    const [start, spend] = screen.getAllByRole("button", {
      name: "Remove field",
    });
    expect(start).toBeDisabled();
    await fireEvent.click(spend);
    expect(written().controls?.[0]).toEqual({
      property: "measure",
      label: "Metric",
      options: ["total_bids", "clicks"],
    });
  });

  it("removes a shown field of a list from the widget too", async () => {
    const { written } = setup(measures);
    await fireEvent.click(
      screen.getAllByRole("button", { name: "Remove field" })[1],
    );
    expect(written().kpi_grid.measures).toEqual(["total_bids"]);
    expect(written().controls?.[1].options).toEqual(["total_bids", "clicks"]);
  });

  it("orders the fields as viewers see them", async () => {
    const { written } = setup(measure);
    await fireEvent.click(
      screen.getAllByRole("button", { name: "Move up" })[2],
    );
    expect(written().controls?.[0].options).toEqual([
      "total_bids",
      "clicks",
      "spend",
    ]);
  });

  it("leaves the fields to the chips next to it when they are edited there", () => {
    setup(measures, true);
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button", { name: /Add field/ })).toBeNull();
    expect(screen.getByLabelText(/Label/)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Use fixed fields instead" }),
    ).toBeInTheDocument();
  });

  it("goes back to a fixed field, which stays the one the control started on", async () => {
    const { written } = setup(measure);
    await fireEvent.click(
      screen.getByRole("button", { name: "Use a fixed field instead" }),
    );
    expect(written().controls).toEqual([
      {
        property: "measures",
        options: ["total_bids", "spend", "clicks"],
        multiple: true,
      },
    ]);
    expect(written().kpi_grid.measure).toBe("total_bids");
  });
});
