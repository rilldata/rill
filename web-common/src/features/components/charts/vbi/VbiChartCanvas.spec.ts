import { render, waitFor } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createInMemoryVbiContext, type InMemoryVbiContext } from "./connector";
import { createDefaultVbiDSLFromRows } from "./dsl";
import type { VbiMountedSurface } from "./types";

const mockRelease = vi.fn();
const mockUpdate = vi.fn();
const mockResize = vi.fn();
const mockExportPng = vi.fn().mockResolvedValue("data:image/png;base64,abc");
const mockMountSurface = vi.fn();

vi.mock("./render", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./render")>();
  return {
    ...actual,
    mountVbiSurface: async (
      ...args: Parameters<typeof actual.mountVbiSurface>
    ) => {
      mockMountSurface(...args);
      const surface: VbiMountedSurface = {
        kind: args[1].kind,
        update: mockUpdate,
        resize: mockResize,
        exportPng: mockExportPng,
        release: mockRelease,
      };
      return surface;
    },
  };
});

import VbiChartCanvas from "./VbiChartCanvas.svelte";

const ROWS = [
  { region: "North America", revenue: 120000, clicks: 4200 },
  { region: "Europe", revenue: 95000, clicks: 3100 },
];

describe("VbiChartCanvas.svelte", () => {
  const activeContexts: InMemoryVbiContext[] = [];

  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(async () => {
    while (activeContexts.length > 0) {
      const ctx = activeContexts.pop();
      if (ctx) await ctx.dispose();
    }
  });

  it("mounts a VBI Canvas surface from validated DSL + rows and releases cleanly on unmount", async () => {
    const dsl = createDefaultVbiDSLFromRows(ROWS, {
      chartType: "columnParallel",
    });
    const onRendered = vi.fn();

    const { getByTestId, unmount } = render(VbiChartCanvas, {
      props: {
        dsl,
        rows: ROWS,
        themeMode: "light",
        onRendered,
      },
    });

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    expect(getByTestId("vbi-chart-canvas")).toHaveAttribute(
      "data-theme-mode",
      "light",
    );
    expect(onRendered).toHaveBeenCalledWith(
      expect.objectContaining({
        chartType: "columnParallel",
        rendererKind: "chart",
        rowCount: 2,
      }),
    );

    unmount();
    expect(mockRelease).toHaveBeenCalledTimes(1);
  });

  it("updates themeMode smoothly via surface.update() WITHOUT re-executing VQuery", async () => {
    const ctx = createInMemoryVbiContext({ rows: ROWS });
    activeContexts.push(ctx);
    const dsl = createDefaultVbiDSLFromRows(ROWS, {
      connectorId: ctx.connectorId,
      chartType: "line",
    });
    const builder = ctx.createBuilder(dsl);
    const buildVSeedSpy = vi.spyOn(builder, "buildVSeed");

    const { rerender, getByTestId, unmount } = render(VbiChartCanvas, {
      props: {
        builder,
        themeMode: "light",
      },
    });

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });
    expect(buildVSeedSpy).toHaveBeenCalledTimes(1);

    await rerender({
      builder,
      themeMode: "dark",
    });

    await waitFor(() => {
      expect(mockUpdate).toHaveBeenCalledTimes(1);
    });
    // Zero VQuery re-execution when toggling themeMode!
    expect(buildVSeedSpy).toHaveBeenCalledTimes(1);
    expect(getByTestId("vbi-chart-canvas")).toHaveAttribute(
      "data-theme-mode",
      "dark",
    );

    unmount();
    expect(mockRelease).toHaveBeenCalledTimes(1);
    builder.undoManager.destroy();
    builder.doc.destroy();
  });

  it("displays a structured validation error boundary for malformed DSL inputs", async () => {
    const onError = vi.fn();
    const { findByTestId, unmount } = render(VbiChartCanvas, {
      props: {
        dsl: {
          connectorId: "x",
          chartType: "invalidType",
          dimensions: [],
          measures: [],
          theme: "light",
          locale: "en-US",
          version: 0,
        },
        rows: ROWS,
        onError,
      },
    });

    const err = await findByTestId("vbi-canvas-error");
    expect(err.textContent).toContain("Unsupported VBI chartType");
    expect(onError).toHaveBeenCalled();
    expect(mockMountSurface).not.toHaveBeenCalled();

    unmount();
  });

  it("renders empty state cleanly when rows are empty", async () => {
    const dsl = createDefaultVbiDSLFromRows(ROWS);
    const { findByTestId, unmount } = render(VbiChartCanvas, {
      props: {
        dsl,
        rows: [],
      },
    });

    const empty = await findByTestId("vbi-canvas-empty");
    expect(empty.textContent).toContain("No data or fields configured");
    expect(mockMountSurface).not.toHaveBeenCalled();

    unmount();
  });
});
