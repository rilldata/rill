import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/svelte";
import { readable, writable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseDocument } from "yaml";
import type { CanvasEntity } from "../../stores/canvas-entity";
import type { ControlDraft, ControlLevelRef } from "../control-edit";
import ControlDialog from "./ControlDialog.svelte";

vi.mock(
  "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-filter-values",
  () => ({
    useDimensionSearch: () => writable({ data: [], isLoading: false }),
  }),
);
vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({ instanceId: "test" }),
}));

afterEach(cleanup);
beforeEach(() => {
  // jsdom has no layout: the select scrolls the option it highlights into view.
  Element.prototype.scrollIntoView = () => {};
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

// A container with a publisher filter, around a chart that follows it, a KPI grid that opts
// out of it and a note it can't change.
const YAML = `type: canvas
rows:
  - name: story
    controls:
      - filter: publisher
    rows:
      - items:
          - name: bars
            bar_chart: { title: "Bids for {publisher}", metrics_view: bids }
          - name: kpis
            ignore_controls: [publisher]
            kpi_grid: { title: KPIs, metrics_view: bids }
          - name: notes
            markdown: { content: Notes }
`;
const STORY: ControlLevelRef = {
  kind: "container",
  path: ["rows", 0],
  name: "story",
};
const BARS = ["rows", 0, "rows", 0, "items", 0];

const publisher: ControlDraft = {
  kind: "filter",
  field: "publisher",
  options: ["Pluto, Inc.", "Disney"],
  default: ["Pluto, Inc."],
  multiple: true,
  exclude: false,
  label: "",
  name: "",
};

// `singleSelect` lists every dimension under the canvas's `filters.single_select`.
function open(initial?: ControlDraft, { singleSelect = false } = {}) {
  // The chart as the canvas shows it, with the container's filter set to Acme.
  const bars = {
    pathInYAML: [...BARS, "bar_chart"],
    specStore: readable({}),
    textControls: readable([
      {
        control: { name: "publisher", kind: "filter", target: "publisher" },
        values: null,
        filter: {
          expr: createInExpression("publisher", ["Acme"]),
          inList: false,
        },
      },
    ]),
    localTimeFilterManager: {},
    parent: {
      _metricsViews: readable({}),
      // The filter bar, which a filter control that isn't set leaves in place.
      expressionFilterManager: {
        getExprStoreForMetricsView: () => readable({}),
      },
    },
  };
  const canvas = {
    dashboardProvider: {
      yamlConfigProvider: {
        timeRanges: [],
        isSingleSelectFilter: () => singleSelect,
      },
      metricsViewsProvider: {
        largestMinTimeGrain: V1TimeGrain.TIME_GRAIN_DAY,
        availableTimeGrains: [],
      },
    },
    _metricsViews: writable({
      bids: {
        state: {
          validSpec: {
            dimensions: [{ name: "publisher", displayName: "Publisher" }],
            timeDimension: "ts",
          },
        },
      },
    }),
    parsedContent: writable(parseDocument(YAML)),
    componentsStore: writable(new Map([["bars", bars]])),
    timeFilterManager: {},
  } as unknown as CanvasEntity;
  const onSave = vi.fn();
  render(ControlDialog, {
    canvas,
    levels: [STORY],
    levelPath: STORY.path,
    initial,
    isNew: !initial,
    onSave,
    onCancel: () => {},
  });
  return onSave;
}

describe("ControlDialog", () => {
  it("keeps a filter's values as they are when only its label changes, commas included", async () => {
    const onSave = open(publisher);
    await fireEvent.input(screen.getByLabelText(/Label/), {
      target: { value: "Seller" },
    });
    await fireEvent.click(screen.getByRole("button", { name: "Save control" }));
    expect(onSave).toHaveBeenCalledWith(
      { ...publisher, label: "Seller" },
      STORY.path,
      expect.anything(),
    );
  });

  it("lists the widgets the control can change by the title viewers read, and saves the ones taken out of it", async () => {
    const onSave = open(publisher);
    // The chart's title shows what the filter is set to; the note has no publisher to filter.
    const chart = screen.getByRole("checkbox", { name: "Bids for Acme" });
    const kpis = screen.getByRole("checkbox", { name: "KPIs" });
    expect(chart).toHaveAttribute("aria-checked", "true");
    expect(kpis).toHaveAttribute("aria-checked", "false");
    expect(screen.queryByRole("checkbox", { name: "Notes" })).toBeNull();
    expect(
      screen.getByText("Applies to 1 widget at this level"),
    ).toBeInTheDocument();

    await fireEvent.click(kpis);
    expect(
      screen.getByText("Applies to 2 widgets at this level"),
    ).toBeInTheDocument();
    await fireEvent.click(chart);
    await fireEvent.click(screen.getByRole("button", { name: "Save control" }));
    expect(onSave).toHaveBeenCalledWith(publisher, STORY.path, [BARS]);
  });

  it("starts a new time range control with a few common ranges, not with every range the filter bar offers", async () => {
    const onSave = open();
    await fireEvent.keyDown(screen.getByLabelText("Viewers choose"), {
      key: "Enter",
    });
    // The select picks an option when the pointer is released on it.
    await fireEvent.pointerUp(
      await screen.findByRole("option", { name: "Time range" }),
    );
    const ranges = within(
      screen.getByRole("group", { name: "Options" }),
    ).getAllByRole("checkbox");
    expect(ranges.length).toBeGreaterThan(4);
    expect(
      ranges.filter((box) => box.getAttribute("aria-checked") === "true"),
    ).toHaveLength(4);

    await fireEvent.click(screen.getByRole("button", { name: "Add control" }));
    expect(onSave.mock.lastCall?.[0]).toMatchObject({
      kind: "time_range",
      options: ["7D", "30D", "3M", "12M"],
    });
  });

  describe("on a single-select dimension", () => {
    it("doesn't offer to exclude the default values", () => {
      open(publisher);
      expect(
        screen.getByLabelText("Exclude these values instead"),
      ).toBeInTheDocument();
      cleanup();

      open(publisher, { singleSelect: true });
      expect(
        screen.queryByLabelText("Exclude these values instead"),
      ).toBeNull();
    });

    it("won't save a control that excludes its default as one that includes it", async () => {
      // A control saved before its dimension became single-select.
      const onSave = open(
        { ...publisher, exclude: true },
        { singleSelect: true },
      );
      expect(screen.getByRole("alert")).toHaveTextContent(
        "This control excludes its default values",
      );
      const save = screen.getByRole("button", { name: "Save control" });
      expect(save).toBeDisabled();
      await fireEvent.click(save);
      expect(onSave).not.toHaveBeenCalled();

      // Picking the value to include is a choice the builder makes.
      await fireEvent.keyDown(screen.getByLabelText(/^Default/), {
        key: "Enter",
      });
      await fireEvent.click(
        await screen.findByRole("menuitemcheckbox", { name: "Disney" }),
      );
      expect(screen.queryByRole("alert")).toBeNull();
      await fireEvent.click(save);
      expect(onSave).toHaveBeenCalledWith(
        { ...publisher, default: ["Disney"], multiple: false, exclude: false },
        STORY.path,
        expect.anything(),
      );
    });
  });
});
