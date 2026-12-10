import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { createQuery } from "@tanstack/svelte-query";
import type * as GeoJSON from "geojson";
import { derived } from "svelte/store";
import { feature } from "topojson-client";
import type { Topology } from "topojson-specification";
import type { MapComponent, MapSpec } from "..";
import {
  AUTO_REGION_KEY,
  BOUNDARY_SETS,
  boundaryFileName,
  isRegionBoundaries,
  type RegionBoundaries,
} from "./registry";

/** Boundaries from a GeoJSON or TopoJSON file under one of the project's public paths. */
export interface CustomRegionBoundaries {
  /** Path of the file relative to the project root, such as `public/dma.topojson`. */
  file: string;
  /** Feature property matched against the dimension's values. */
  id: string;
  /** Feature property shown as the region name. Defaults to `id`. */
  name?: string;
}

/** Value of the `regions.boundaries` property: a built-in set or a custom file. */
export type RegionBoundariesConfig = RegionBoundaries | CustomRegionBoundaries;

export function isCustomRegionBoundaries(
  value: unknown,
): value is CustomRegionBoundaries {
  if (!value || typeof value !== "object") return false;
  const { file, id } = value as Partial<CustomRegionBoundaries>;
  return typeof file === "string" && !!file && typeof id === "string" && !!id;
}

/**
 * Whether the boundaries are complete enough to load.
 * `country` is the `regions.country` property, which `states` boundaries require.
 */
export function isValidRegionBoundaries(
  value: unknown,
  country: string | undefined,
): value is RegionBoundariesConfig {
  if (isRegionBoundaries(value)) return !!boundaryFileName(value, country);
  return isCustomRegionBoundaries(value);
}

/** Identifies the boundaries, e.g. to tell when the drawn regions change. */
export function regionBoundariesKey(
  boundaries: RegionBoundariesConfig,
  country: string | undefined,
) {
  return isRegionBoundaries(boundaries)
    ? (boundaryFileName(boundaries, country) ?? boundaries)
    : `${boundaries.file}::${boundaries.id}::${boundaries.name ?? ""}`;
}

/**
 * Feature properties the dimension values are matched against.
 * Custom boundaries are always matched on `id`, which holds the property named in `boundaries.id`.
 */
export function regionIndexKeys(
  boundaries: RegionBoundariesConfig,
  key: string | undefined,
): string[] {
  if (!isRegionBoundaries(boundaries)) return ["id"];
  if (key && key !== AUTO_REGION_KEY) return [key];
  return BOUNDARY_SETS[boundaries].keys.map((k) => k.name);
}

/**
 * Loads the regions layer's boundaries as features with a unique `properties.id` and a display `properties.name`.
 * Boundaries don't depend on filters or the time range, and custom files only change on deploy,
 * so they are loaded once and never refetched while cached;
 * after a page reload, the runtime's ETag makes fetching a custom file again a cheap revalidation.
 */
export function createRegionBoundariesQuery(
  runtimeClient: RuntimeClient,
  component: MapComponent,
) {
  const { viewSpecStore, dataEnabled } = component;

  const queryOptionsStore = derived(
    [viewSpecStore, dataEnabled],
    ([specVal, $visible]) => {
      const regions = (specVal as Partial<MapSpec> | undefined)?.regions;
      const boundaries = regions?.boundaries;
      const country = regions?.country;
      const valid = isValidRegionBoundaries(boundaries, country);
      return {
        queryKey: [
          "map-region-boundaries",
          runtimeClient.instanceId,
          valid ? regionBoundariesKey(boundaries, country) : "",
        ],
        queryFn: () => {
          if (isRegionBoundaries(boundaries)) {
            return loadBuiltinBoundaries(
              boundaryFileName(boundaries, country) as string,
            );
          }
          return loadCustomBoundaries(
            runtimeClient,
            boundaries as CustomRegionBoundaries,
          );
        },
        enabled: $visible && valid,
        staleTime: Infinity,
        // By default, a query only notifies its subscribers of changes to the result properties they have read.
        // The region layer first reads `data` once the map style has loaded,
        // so boundaries that arrived before then would never reach it.
        // Listing the properties the layer reads, `data` and `error`, would leave any property it reads later just as stale;
        // the others only change while a boundary file loads, which happens once per set.
        notifyOnChangeProps: "all" as const,
        // Boundaries are large and replaced as a whole, so diffing them against the previous result is wasted work.
        structuralSharing: false,
        retry: false,
      };
    },
  );

  return createQuery(queryOptionsStore);
}

const BUILTIN_BOUNDARIES_PATH = "/map-boundaries";

/**
 * Maps the built-in boundary files, such as `countries` and `states/DE`, to file names that include a hash of their content.
 * Written by `web-common/scripts/generate-map-boundaries.ts`.
 */
interface BuiltinBoundariesManifest {
  files: Record<string, string>;
}

let builtinManifest: Promise<BuiltinBoundariesManifest> | undefined;
const builtinBoundaries = new Map<string, Promise<GeoJSON.FeatureCollection>>();

/** Countries with a built-in `states` boundary set, as ISO 3166-1 alpha-2 codes. */
export async function loadStatesCountries(): Promise<string[]> {
  const { files } = await loadBuiltinManifest();
  return Object.keys(files)
    .filter((name) => name.startsWith("states/"))
    .map((name) => name.slice("states/".length));
}

/** Loads a built-in boundary file, such as `countries` or `states/DE`. Every map that uses it shares one load. */
function loadBuiltinBoundaries(
  name: string,
): Promise<GeoJSON.FeatureCollection> {
  let promise = builtinBoundaries.get(name);
  if (!promise) {
    promise = loadBuiltinManifest().then(async ({ files }) => {
      const file = files[name];
      if (!file) {
        throw new Error(
          name.startsWith("states/")
            ? `No built-in state boundaries for country "${name.slice("states/".length)}"`
            : `No built-in boundaries named "${name}"`,
        );
      }
      return decodeBoundaries(
        await fetchBuiltinJSON(`${BUILTIN_BOUNDARIES_PATH}/${file}`),
      );
    });
    // Drop failed loads so a later render can retry.
    promise.catch(() => builtinBoundaries.delete(name));
    builtinBoundaries.set(name, promise);
  }
  return promise;
}

function loadBuiltinManifest(): Promise<BuiltinBoundariesManifest> {
  if (!builtinManifest) {
    builtinManifest = fetchBuiltinJSON(
      `${BUILTIN_BOUNDARIES_PATH}/manifest.json`,
    ) as Promise<BuiltinBoundariesManifest>;
    builtinManifest.catch(() => (builtinManifest = undefined));
  }
  return builtinManifest;
}

async function fetchBuiltinJSON(url: string): Promise<unknown> {
  const response = await fetch(url);
  if (!response.ok) {
    throw new Error(
      `Failed to load map boundaries from "${url}": ${response.statusText || `HTTP ${response.status}`}`,
    );
  }
  return response.json();
}

async function loadCustomBoundaries(
  runtimeClient: RuntimeClient,
  boundaries: CustomRegionBoundaries,
): Promise<GeoJSON.FeatureCollection> {
  const { file, id, name } = boundaries;
  const headers: Record<string, string> = {};
  const jwt = await runtimeClient.getFreshJwt();
  if (jwt) headers["Authorization"] = `Bearer ${jwt}`;

  // Encode each segment, so that characters such as "#" reach the runtime as part of the file name.
  const path = file
    .replace(/^\/+/, "")
    .split("/")
    .map(encodeURIComponent)
    .join("/");
  const response = await fetch(
    `${runtimeClient.host}/v1/instances/${runtimeClient.instanceId}/assets/${path}`,
    { headers },
  );
  if (!response.ok) {
    let message = response.statusText || `HTTP ${response.status}`;
    try {
      const body = (await response.json()) as { error?: string };
      if (body.error) message = body.error;
    } catch {
      // Keep the status text.
    }
    if (response.status === 403) {
      message += "; the file must be under one of the project's public paths";
    }
    throw new Error(`Failed to load boundaries from "${file}": ${message}`);
  }

  let json: unknown;
  try {
    json = await response.json();
  } catch {
    throw new Error(`Failed to load boundaries from "${file}": invalid JSON`);
  }
  try {
    return buildCustomFeatures(decodeBoundaries(json), id, name);
  } catch (err) {
    throw new Error(
      `Failed to load boundaries from "${file}": ${(err as Error).message}`,
    );
  }
}

/** Decodes a GeoJSON `FeatureCollection` or a TopoJSON topology with a single object. */
export function decodeBoundaries(json: unknown): GeoJSON.FeatureCollection {
  const type = (json as { type?: unknown } | null)?.type;
  if (type === "FeatureCollection") return json as GeoJSON.FeatureCollection;
  if (type !== "Topology") {
    throw new Error(
      "expected a GeoJSON FeatureCollection or a TopoJSON Topology",
    );
  }

  const topology = json as Topology;
  const names = Object.keys(topology.objects ?? {});
  if (names.length !== 1) {
    throw new Error(
      `expected a TopoJSON file with one object, found ${names.length}${names.length ? ` (${names.join(", ")})` : ""}`,
    );
  }
  const decoded = feature(topology, topology.objects[names[0]]);
  return decoded.type === "FeatureCollection"
    ? decoded
    : { type: "FeatureCollection", features: [decoded] };
}

/**
 * Builds features with a unique `properties.id` from the `id` property and a display `properties.name` from the `name` property.
 * When a feature lacks the `id` property, its top-level GeoJSON `id` is used instead,
 * since many files keep codes such as FIPS there.
 * Features without polygons or without an id are dropped,
 * and only the first feature with a given id is kept, since feature state is keyed by id.
 */
export function buildCustomFeatures(
  collection: GeoJSON.FeatureCollection,
  idProperty: string,
  nameProperty: string | undefined,
): GeoJSON.FeatureCollection {
  const features: GeoJSON.Feature[] = [];
  const seen = new Set<string>();
  const duplicates = new Set<string>();
  for (const f of collection.features ?? []) {
    const geometryType = f.geometry?.type;
    if (geometryType !== "Polygon" && geometryType !== "MultiPolygon") continue;

    const rawId: unknown = f.properties?.[idProperty] ?? f.id;
    if (rawId == null || rawId === "") continue;
    const id = String(rawId);
    if (seen.has(id)) {
      duplicates.add(id);
      continue;
    }
    seen.add(id);

    const rawName: unknown = nameProperty
      ? f.properties?.[nameProperty]
      : undefined;
    features.push({
      type: "Feature",
      geometry: f.geometry,
      properties: {
        id,
        name: rawName == null || rawName === "" ? id : String(rawName),
      },
    });
  }

  if (features.length === 0) {
    throw new Error(
      `no polygons with a "${idProperty}" property or a feature id`,
    );
  }
  if (duplicates.size > 0) {
    console.warn(
      `Map boundaries: kept the first of several regions with the same "${idProperty}": ${[...duplicates].slice(0, 10).join(", ")}`,
    );
  }
  return { type: "FeatureCollection", features };
}
