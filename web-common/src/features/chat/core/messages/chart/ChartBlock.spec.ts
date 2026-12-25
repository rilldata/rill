import { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { TypeCode } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { fireEvent, render, waitFor } from "@testing-library/svelte";
import { readable } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { VbiMountedSurface } from "@rilldata/web-common/features/components/charts/vbi/types";
import { MessageContentType, MessageType, ToolName } from "../../types";
import { createChartBlock } from "./chart-block";

const {
  mockRelease,
  mockUpdate,
  mockMountSurface,
  mockSchemaCall,
  mockAggregationCall,
  mockRuntimeClient,
} = vi.hoisted(() => ({
  mockRelease: vi.fn(),
  mockUpdate: vi.fn(),
  mockMountSurface: vi.fn(),
  mockSchemaCall: vi.fn(),
  mockAggregationCall: vi.fn(),
  mockRuntimeClient: {
    instanceId: "test-instance",
  } as unknown as RuntimeClient,
}));

vi.mock("$app/stores", () => ({
  page: readable({
    params: { organization: "demo-org", project: "demo-proj" },
  }),
}));

vi.mock("@rilldata/web-common/runtime-client/v2", () => ({
  useRuntimeClient: () => mockRuntimeClient,
}));

vi.mock(
  "@rilldata/web-common/features/entity-management/resource-selectors",
  () => ({
    ResourceKind: { Theme: "rill.runtime.v1.Theme" },
    useResource: () => readable({ data: undefined }),
  }),
);

vi.mock("@rilldata/web-common/runtime-client", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@rilldata/web-common/runtime-client")
    >();
  return {
    ...actual,
    createRuntimeServiceGetInstance: () => readable({ data: undefined }),
    queryServiceMetricsViewSchema: (...args: unknown[]) =>
      mockSchemaCall(...args),
    queryServiceMetricsViewAggregation: (...args: unknown[]) =>
      mockAggregationCall(...args),
  };
});

vi.mock(
  "@rilldata/web-common/features/components/charts/vbi/render",
  async (importOriginal) => {
    const actual =
      await importOriginal<
        typeof import("@rilldata/web-common/features/components/charts/vbi/render")
      >();
    return {
      ...actual,
      mountVbiSurface: async (
        ...args: Parameters<typeof actual.mountVbiSurface>
      ) => {
        mockMountSurface(...args);
        const surface: VbiMountedSurface = {
          kind: args[1].kind,
          update: mockUpdate,
          resize: vi.fn(),
          exportPng: vi.fn().mockResolvedValue(undefined),
          release: mockRelease,
        };
        return surface;
      },
    };
  },
);

vi.mock(
  "@rilldata/web-common/features/components/charts",
  async (importOriginal) => {
    const actual =
      await importOriginal<
        typeof import("@rilldata/web-common/features/components/charts")
      >();
    const ChartContainerStub = (
      await import("./__fixtures__/ChartContainerStub.svelte")
    ).default;
    return {
      ...actual,
      ChartContainer: ChartContainerStub,
    };
  },
);

import ChartBlockComponent from "./ChartBlock.svelte";

function buildStandardChartBlock(spec: Record<string, unknown>, id = "m1") {
  const callMsg = new Message({
    id,
    role: "assistant",
    type: MessageType.CALL,
    tool: ToolName.CREATE_CHART,
    contentType: MessageContentType.JSON,
    contentData: JSON.stringify({
      chart_type: "bar_chart",
      spec,
    }),
  });
  const resultMsg = new Message({
    id: `${id}-res`,
    role: "assistant",
    type: MessageType.RESULT,
    tool: ToolName.CREATE_CHART,
    contentType: MessageContentType.JSON,
    contentData: JSON.stringify({ ok: true }),
  });
  const block = createChartBlock(callMsg, resultMsg);
  if (!block) {
    throw new Error("Expected createChartBlock to return a valid ChartBlock");
  }
  return block;
}

describe("ChartBlock.svelte", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockSchemaCall.mockResolvedValue({
      schema: {
        fields: [
          { name: "publisher", type: { code: TypeCode.CODE_STRING } },
          { name: "total_bids", type: { code: TypeCode.CODE_INT64 } },
        ],
      },
    });
    mockAggregationCall.mockResolvedValue({
      data: [
        { publisher: "Yahoo", total_bids: 420 },
        { publisher: "Google", total_bids: 680 },
      ],
    });
  });

  it("renders default ChartContainer for a real Rill AI Chat chart, lazily mounts VbiChartWorkbench wired to live RuntimeClient on 'Explore / Pivot', and cleanly restores ChartContainer on 'Back to chart'", async () => {
    const block = buildStandardChartBlock({
      metrics_view: "ad_bids_metrics",
      x: { field: "publisher", type: "nominal" },
      y: { field: "total_bids", type: "quantitative" },
      time_range: {
        start: "2026-01-01T00:00:00Z",
        end: "2026-01-08T00:00:00Z",
        time_zone: "UTC",
      },
    });

    expect(block.vbiCandidate).toBeUndefined();
    expect(block.exploreTarget?.metricsView).toBe("ad_bids_metrics");

    const { getByTestId, findByTestId, queryByTestId, unmount } = render(
      ChartBlockComponent,
      {
        props: { block },
      },
    );

    // 1) Default view is 100% Rill's ChartContainer with zero VBI queries executed
    expect(getByTestId("mock-chart-container")).toBeInTheDocument();
    expect(queryByTestId("vbi-chart-workbench")).toBeNull();
    expect(mockSchemaCall).not.toHaveBeenCalled();
    expect(mockAggregationCall).not.toHaveBeenCalled();

    // 2) Click "Explore / Pivot" -> lazily mounts VbiChartWorkbench connected live via RuntimeClient
    const exploreBtn = getByTestId("chart-block-explore-pivot");
    expect(exploreBtn.textContent).toContain("Explore / Pivot");
    await fireEvent.click(exploreBtn);

    await findByTestId("vbi-chart-workbench", undefined, { timeout: 10000 });
    expect(queryByTestId("mock-chart-container")).toBeNull();

    await waitFor(() => {
      expect(mockSchemaCall).toHaveBeenCalledWith(mockRuntimeClient, {
        metricsViewName: "ad_bids_metrics",
      });
      expect(mockAggregationCall).toHaveBeenCalledWith(
        mockRuntimeClient,
        expect.objectContaining({
          metricsView: "ad_bids_metrics",
          timeRange: expect.objectContaining({
            start: "2026-01-01T00:00:00Z",
            end: "2026-01-08T00:00:00Z",
            timeZone: "UTC",
          }),
          dimensions: [expect.objectContaining({ name: "publisher" })],
          measures: [expect.objectContaining({ name: "total_bids" })],
        }),
        { signal: expect.any(AbortSignal) },
      );
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    // 3) Click "Back to chart" -> releases VBI surface and restores default ChartContainer
    const backBtn = getByTestId("chart-block-back-to-chart");
    expect(backBtn.textContent).toContain("Back to chart");
    await fireEvent.click(backBtn);

    await waitFor(() => {
      expect(getByTestId("mock-chart-container")).toBeInTheDocument();
      expect(queryByTestId("vbi-chart-workbench")).toBeNull();
      expect(mockRelease).toHaveBeenCalledTimes(1);
    });

    unmount();
  });

  it("hides the 'Explore / Pivot' toggle when a chart has neither metrics_view nor rows", () => {
    const block = buildStandardChartBlock({ title: "Empty Chart" }, "m2");
    expect(block.exploreTarget).toBeUndefined();

    const { getByTestId, queryByTestId, unmount } = render(
      ChartBlockComponent,
      {
        props: { block },
      },
    );

    expect(getByTestId("mock-chart-container")).toBeInTheDocument();
    expect(queryByTestId("chart-block-explore-pivot")).toBeNull();
    unmount();
  });

  it("supports 'Explore / Pivot' for a chart carrying pre-fetched rows without metrics_view", async () => {
    const block = buildStandardChartBlock(
      {
        x: { field: "publisher", type: "nominal" },
        y: { field: "total_bids", type: "quantitative" },
        data: [
          { publisher: "Yahoo", total_bids: 420 },
          { publisher: "Google", total_bids: 680 },
        ],
      },
      "m3",
    );

    const { getByTestId, findByTestId, unmount } = render(ChartBlockComponent, {
      props: { block },
    });

    await fireEvent.click(getByTestId("chart-block-explore-pivot"));
    await findByTestId("vbi-chart-workbench", undefined, { timeout: 10000 });

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });
    expect(mockSchemaCall).not.toHaveBeenCalled();

    unmount();
    expect(mockRelease).toHaveBeenCalledTimes(1);
  });

  it("forwards chartSpec where filters to live Rill queries and keeps opt-in vbiSpec direct mounting", async () => {
    const filteredBlock = buildStandardChartBlock(
      {
        metrics_view: "ad_bids_metrics",
        x: { field: "publisher", type: "nominal" },
        y: { field: "total_bids", type: "quantitative" },
        where: {
          cond: {
            op: "eq",
            exprs: [{ name: "publisher" }, { val: "Google" }],
          },
        },
      },
      "m4",
    );

    const { getByTestId, findByTestId, unmount } = render(ChartBlockComponent, {
      props: { block: filteredBlock },
    });

    await fireEvent.click(getByTestId("chart-block-explore-pivot"));
    await findByTestId("vbi-chart-workbench", undefined, { timeout: 10000 });

    await waitFor(() => {
      expect(mockAggregationCall).toHaveBeenCalledWith(
        mockRuntimeClient,
        expect.objectContaining({
          metricsView: "ad_bids_metrics",
          where: expect.objectContaining({
            cond: expect.objectContaining({
              op: "OPERATION_IN",
            }),
          }),
        }),
        { signal: expect.any(AbortSignal) },
      );
    });

    unmount();
    vi.clearAllMocks();

    // Opt-in explicit vbiSpec mounts VbiChartWorkbench directly without showing the toggle
    const optInBlock = buildStandardChartBlock(
      {
        metrics_view: "ad_bids_metrics",
        vbiSpec: {
          connectorId: "opt-in",
          chartType: "columnParallel",
          dimensions: [
            {
              id: "d1",
              field: "publisher",
              alias: "Publisher",
              encoding: "xAxis",
            },
          ],
          measures: [
            {
              id: "m1",
              field: "total_bids",
              alias: "Total Bids",
              encoding: "yAxis",
              aggregate: { func: "sum" },
            },
          ],
          theme: "light",
          locale: "en-US",
          version: 0,
        },
      },
      "m5",
    );

    const optInView = render(ChartBlockComponent, {
      props: { block: optInBlock },
    });
    expect(optInView.queryByTestId("chart-block-explore-pivot")).toBeNull();
    await optInView.findByTestId("vbi-chart-workbench");
    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });
    optInView.unmount();
    expect(mockRelease).toHaveBeenCalledTimes(1);
  });
});
