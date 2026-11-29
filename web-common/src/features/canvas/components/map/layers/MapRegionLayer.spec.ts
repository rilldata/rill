import { createQueryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  RUNTIME_CONTEXT_KEY,
  RuntimeClient,
} from "@rilldata/web-common/runtime-client/v2";
import { getQueryServiceMetricsViewAggregationQueryKey } from "@rilldata/web-common/runtime-client/v2/gen/query-service";
import type { QueryClient } from "@tanstack/svelte-query";
import { render, waitFor } from "@testing-library/svelte";
import chroma from "chroma-js";
import type * as GeoJSON from "geojson";
import type mapboxgl from "mapbox-gl";
import { readable, writable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { MapComponent, MapSpec } from "..";
import MapRegionLayer from "./MapRegionLayer.svelte";

const INSTANCE_ID = "test";

const SPEC: MapSpec = {
  metrics_view: "sales",
  regions: {
    dimension: "region",
    boundaries: { file: "public/regions.geojson", id: "code" },
    color: { measure: "revenue" },
  },
};

const BOUNDARIES: GeoJSON.FeatureCollection = {
  type: "FeatureCollection",
  features: ["north", "south"].map((code, i) => ({
    type: "Feature",
    properties: { code },
    geometry: {
      type: "Polygon",
      coordinates: [
        [
          [0, i],
          [1, i],
          [1, i + 1],
          [0, i + 1],
          [0, i],
        ],
      ],
    },
  })),
};

/**
 * Stands in for the Mapbox map, which needs WebGL:
 * keeps the sources, layers and feature state the region layer hands it.
 */
function createFakeMap() {
  const sources = new Map<string, unknown>();
  const layers = new Set<string>();
  const featureState = new Map<string | number, Record<string, unknown>>();
  const map = {
    on: () => map,
    off: () => map,
    getStyle: () => ({ layers: [] }),
    getCanvas: () => document.createElement("canvas"),
    addSource: (id: string, source: { data: unknown }) =>
      sources.set(id, source.data),
    getSource: (id: string) =>
      sources.has(id)
        ? { setData: (data: unknown) => sources.set(id, data) }
        : undefined,
    removeSource: (id: string) => sources.delete(id),
    addLayer: (layer: { id: string }) => layers.add(layer.id),
    getLayer: (id: string) => (layers.has(id) ? { id } : undefined),
    removeLayer: (id: string) => layers.delete(id),
    setPaintProperty: () => map,
    setFeatureState: (
      feature: { id: string | number },
      state: Record<string, unknown>,
    ) => featureState.set(feature.id, state),
    removeFeatureState: () => featureState.clear(),
  };
  return { map: map as unknown as mapboxgl.Map, sources, layers, featureState };
}

describe("MapRegionLayer", () => {
  let queryClient: QueryClient;
  let sendBoundaries: () => void;

  beforeEach(() => {
    queryClient = createQueryClient();
    // The layer's rows are already cached, so that only the style and the boundaries are in play.
    queryClient.setQueryData(
      getQueryServiceMetricsViewAggregationQueryKey(INSTANCE_ID, {
        metricsView: "sales",
        dimensions: [{ name: "region" }],
        measures: [{ name: "revenue" }],
        limit: "5000",
      }),
      { data: [{ region: "north", revenue: 10 }] },
    );

    // The boundary file's response waits until the test sends it.
    const sent = new Promise<void>((resolve) => (sendBoundaries = resolve));
    vi.stubGlobal("fetch", async () => {
      await sent;
      return { ok: true, json: () => Promise.resolve(BOUNDARIES) };
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  function renderLayer() {
    const fakeMap = createFakeMap();
    const component = {
      specStore: writable(SPEC),
      timeAndFilterStore: readable({ hasTimeSeries: false }),
      dataEnabled: readable(true),
    } as unknown as MapComponent;
    const view = render(MapRegionLayer, {
      props: {
        map: fakeMap.map,
        styleKey: null as number | null,
        component,
        metricsViewSpec: undefined,
        theme: { primary: chroma("#4f46e5"), secondary: chroma("#0ea5e9") },
        isThemeModeDark: false,
        onBounds: () => {},
        onExport: () => {},
        onDraw: () => {},
        showLayerInLegend: false,
      },
      context: new Map<string | symbol, unknown>([
        ["$$_queryClient", queryClient],
        [
          RUNTIME_CONTEXT_KEY,
          new RuntimeClient({
            host: "http://localhost",
            instanceId: INSTANCE_ID,
          }),
        ],
      ]),
    });
    return { ...fakeMap, ...view };
  }

  async function boundariesLoaded() {
    sendBoundaries();
    await waitFor(() =>
      expect(
        queryClient
          .getQueryCache()
          .findAll({ queryKey: ["map-region-boundaries"] })
          .map((query) => query.state.status),
      ).toEqual(["success"]),
    );
  }

  async function expectRegionsDrawn({
    sources,
    layers,
    featureState,
    container,
  }: ReturnType<typeof renderLayer>) {
    await waitFor(() => expect(layers).toContain("regions-fill"));
    expect(sources.get("regions")).toMatchObject({
      features: [
        { properties: { id: "north" } },
        { properties: { id: "south" } },
      ],
    });
    expect(featureState.get("north")).toEqual({ value: 10 });
    expect(container.querySelector(".legend")).toBeInTheDocument();
  }

  it("draws the regions when the boundaries load before the map style", async () => {
    const layer = renderLayer();
    await boundariesLoaded();

    await layer.rerender({ styleKey: 1 });
    await expectRegionsDrawn(layer);
  });

  it("draws the regions when the map style loads before the boundaries", async () => {
    const layer = renderLayer();
    await layer.rerender({ styleKey: 1 });
    expect(layer.layers).not.toContain("regions-fill");

    await boundariesLoaded();
    await expectRegionsDrawn(layer);
  });
});
