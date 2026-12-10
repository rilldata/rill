import { createQueryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  RUNTIME_CONTEXT_KEY,
  RuntimeClient,
} from "@rilldata/web-common/runtime-client/v2";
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

const ROWS = [{ region: "north", revenue: 10 }];

/**
 * Stands in for the Mapbox map, which needs WebGL:
 * keeps the sources, layers (with their visibility) and feature state the region layer hands it.
 */
function createFakeMap() {
  const sources = new Map<string, unknown>();
  const layers = new Map<string, string>();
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
    addLayer: (layer: { id: string; layout?: { visibility?: string } }) =>
      layers.set(layer.id, layer.layout?.visibility ?? "visible"),
    getLayer: (id: string) => (layers.has(id) ? { id } : undefined),
    removeLayer: (id: string) => layers.delete(id),
    setLayoutProperty: (id: string, name: string, value: string) => {
      if (name === "visibility") layers.set(id, value);
    },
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
  let sendRows: () => void;

  beforeEach(() => {
    queryClient = createQueryClient();

    // The responses for the boundary file and for the layer's rows wait until the test sends them.
    const boundariesSent = new Promise<void>(
      (resolve) => (sendBoundaries = resolve),
    );
    const rowsSent = new Promise<void>((resolve) => (sendRows = resolve));
    vi.stubGlobal("fetch", async (url: string) => {
      if (url.endsWith("/MetricsViewAggregation")) {
        await rowsSent;
        return new Response(JSON.stringify({ data: ROWS }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      await boundariesSent;
      return { ok: true, json: () => Promise.resolve(BOUNDARIES) };
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  function renderLayer() {
    const fakeMap = createFakeMap();
    const onExport = vi.fn();
    // Without viewer controls, the spec viewers see is the spec in the YAML.
    const specStore = writable(SPEC);
    const component = {
      specStore,
      viewSpecStore: specStore,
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
        onExport,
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
    return { ...fakeMap, ...view, onExport };
  }

  /** Sends the layer's rows and waits until it has them, so that only the style and the boundaries are left in play. */
  async function rowsLoaded({ onExport }: ReturnType<typeof renderLayer>) {
    sendRows();
    await waitFor(() =>
      expect(onExport).toHaveBeenLastCalledWith(
        "regions",
        expect.objectContaining({ rows: ROWS }),
      ),
    );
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
    await waitFor(() =>
      expect(Object.fromEntries(layers)).toEqual({
        "regions-fill": "visible",
        "regions-outline": "visible",
      }),
    );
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
    await rowsLoaded(layer);
    await boundariesLoaded();

    await layer.rerender({ styleKey: 1 });
    await expectRegionsDrawn(layer);
  });

  it("draws the regions when the map style loads before the boundaries", async () => {
    const layer = renderLayer();
    await rowsLoaded(layer);
    await layer.rerender({ styleKey: 1 });
    expect(layer.layers.size).toBe(0);

    await boundariesLoaded();
    await expectRegionsDrawn(layer);
  });

  it("keeps the regions hidden until their rows arrive", async () => {
    const layer = renderLayer();
    await boundariesLoaded();
    await layer.rerender({ styleKey: 1 });

    // The regions are added without paint, which Mapbox would draw as an opaque black fill.
    await waitFor(() =>
      expect(Object.fromEntries(layer.layers)).toEqual({
        "regions-fill": "none",
        "regions-outline": "none",
      }),
    );
    expect(layer.featureState.size).toBe(0);

    sendRows();
    await expectRegionsDrawn(layer);
  });
});
