import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { readable, writable } from "svelte/store";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parseDocument } from "yaml";
import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
import type { PropertyInput } from "../controls/control-edit";
import FieldControlInput from "./FieldControlInput.svelte";

vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({ instanceId: "default" }),
}));
vi.mock(
  "@rilldata/web-common/features/canvas/state-managers/state-managers",
  () => ({
    getCanvasStore: () => ({
      canvasEntity: {
        metricsView: {
          getMetricsViewFromName: () => readable({ metricsView: undefined }),
        },
      },
    }),
  }),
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
  name?: string;
  controls?: Record<string, unknown>[];
  kpi_grid: { measures: string[] };
}

// A canvas with one KPI widget, optionally with viewer controls on it.
function canvasYAML(controls = "") {
  return `type: canvas
rows:
  - items:
      - width: 12
${controls}        kpi_grid:
          metrics_view: bids
          measure: total_bids
          measures: [total_bids, spend]
`;
}

function setup(property: PropertyInput, yaml: string) {
  const updateEditorContent = vi.fn();
  const component = {
    pathInYAML: ["rows", 0, "items", 0, "kpi_grid"],
    specStore: writable({
      metrics_view: "bids",
      measure: "total_bids",
      measures: ["total_bids", "spend"],
    }),
    parent: {
      name: "canvas",
      parsedContent: writable(parseDocument(yaml)),
      fileArtifact: {
        editorContent: writable(yaml),
        updateEditorContent,
        saveLocalContent: vi.fn(() => Promise.resolve()),
      },
    },
  } as unknown as BaseCanvasComponent;
  const view = render(FieldControlInput, {
    component,
    property,
    metricsView: "bids",
  });
  // The widget as the editor wrote it last.
  const written = () => {
    const canvas = parseDocument(
      updateEditorContent.mock.lastCall?.[0] as string,
    ).toJSON() as { rows: { items: Widget[] }[] };
    return canvas.rows[0].items[0];
  };
  const toggle = screen.getByRole("switch", { name: "Let viewers choose" });
  return { view, written, toggle, updateEditorContent };
}

describe("FieldControlInput", () => {
  it("turns a field input into a viewer control that offers the fields the widget shows", async () => {
    const { toggle, written } = setup(measures, canvasYAML());
    expect(toggle).toHaveAttribute("aria-checked", "false");
    expect(screen.queryByText("Fields viewers can choose from")).toBeNull();

    await fireEvent.click(toggle);
    expect(written()).toMatchObject({
      // The control is addressed by the widget's name, so it gets one.
      name: "kpi_grid",
      controls: [
        {
          property: "measures",
          options: ["total_bids", "spend"],
          multiple: true,
        },
      ],
    });
  });

  it("shows what a control offers and how to put the viewer's choice in the title", async () => {
    const { toggle, view, written } = setup(
      measures,
      canvasYAML(`        name: kpis
        controls:
          - property: measures
            options: [total_bids, spend, clicks]
            multiple: true
`),
    );
    expect(toggle).toHaveAttribute("aria-checked", "true");
    for (const label of ["Total bids", "Spend", "Clicks"]) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
    expect(screen.getByText(/Write \{measures\} in the title/)).toBeTruthy();
    // A list of fields leaves viewers a choice even without more options.
    expect(screen.queryByText(/Add a field/)).toBeNull();

    const label = view.container.querySelector<HTMLInputElement>(
      "#measures-viewer-control-label",
    )!;
    await fireEvent.input(label, { target: { value: " KPIs " } });
    await fireEvent.blur(label);
    expect(written().controls).toEqual([
      {
        property: "measures",
        label: "KPIs",
        options: ["total_bids", "spend", "clicks"],
        multiple: true,
      },
    ]);
  });

  it("asks for another field while a single-field control offers only the one shown", () => {
    setup(
      measure,
      canvasYAML(`        name: kpis
        controls:
          - property: measure
            options: [total_bids]
`),
    );
    expect(
      screen.getByText("Add a field for viewers to switch to."),
    ).toBeTruthy();
  });

  it("removes its control when turned off, and leaves the widget's other controls", async () => {
    const { toggle, written } = setup(
      measures,
      canvasYAML(`        name: kpis
        controls:
          - filter: publisher
          - property: measures
            options: [total_bids, spend]
            multiple: true
`),
    );
    await fireEvent.click(toggle);
    expect(written().controls).toEqual([{ filter: "publisher" }]);
    expect(written().kpi_grid.measures).toEqual(["total_bids", "spend"]);
  });
});
