import type { V1MetricsViewAggregationResponseDataItem } from "@rilldata/web-common/runtime-client";
import type * as GeoJSON from "geojson";

/** Maps normalized dimension values to the ids of the regions they refer to. */
export type RegionIndex = Map<string, string[]>;

export interface RegionValue {
  value: number;
  /** The dimension value as returned by the query, e.g. "USA". */
  label: string;
}

export interface RegionMatch {
  /**
   * Measure values per region id, sorted by label.
   * A region has several values when different dimension values refer to it, such as "US" and "USA".
   */
  values: Map<string, RegionValue[]>;
  /** Distinct dimension values that did not match any region. */
  unmatched: string[];
}

/**
 * Normalizes a region name or code for matching:
 * case, accents on Latin letters, punctuation and whitespace are ignored,
 * while letters and digits of any script are kept,
 * and leading zeros are dropped from numeric codes so that "036" matches "36".
 * With `keepAccents`, accents on Latin letters are kept too.
 */
export function normalizeRegionValue(
  value: unknown,
  { keepAccents = false } = {},
): string {
  let normalized = String(value).normalize("NFD");
  // Accents are stripped from Latin letters only;
  // in other scripts they can tell letters apart, such as Cyrillic "Й" and "И".
  if (!keepAccents) {
    normalized = normalized.replace(/(\p{Script=Latin})\p{M}+/gu, "$1");
  }
  normalized = normalized.toLowerCase().replace(/[^\p{L}\p{M}\p{N}]/gu, "");
  return /^\d+$/.test(normalized)
    ? normalized.replace(/^0+(?=\d)/, "")
    : normalized;
}

/** Stands for a region's aliases in the list of indexed keys; see buildRegionIndex. */
const ALIASES_KEY = "aliases";

/**
 * Indexes regions by the given keys.
 * The `name` key also indexes each region's aliases, as a key of their own that follows the names.
 * When two keys produce the same value, the key listed first wins,
 * so a region's name wins over another region's alias:
 * "Washington" is the state, and not also the District of Columbia, which has it as an alias.
 * Regions that share a value for the same key (such as territories coded as their parent country) all match it.
 * Within a key, values are indexed as spelled, with their accents, before they are indexed without them,
 * so "Cafe" matches a region spelled "Cafe", and not also one spelled "Café".
 * matchRegions looks a value up as spelled first.
 */
export function buildRegionIndex(
  features: GeoJSON.Feature[],
  keys: string[],
): RegionIndex {
  const index: RegionIndex = new Map();
  const indexedKeys = keys.flatMap((key) =>
    key === "name" ? [key, ALIASES_KEY] : [key],
  );
  for (const key of indexedKeys) {
    for (const keepAccents of [true, false]) {
      const indexedInPass = new Set<string>();
      for (const feature of features) {
        const id = feature.properties?.id as string | undefined;
        if (!id) continue;
        for (const value of featureValues(feature, key)) {
          const normalized = normalizeRegionValue(value, { keepAccents });
          if (!normalized) continue;
          const ids = index.get(normalized);
          if (!ids) {
            index.set(normalized, [id]);
            indexedInPass.add(normalized);
          } else if (indexedInPass.has(normalized) && !ids.includes(id)) {
            ids.push(id);
          }
        }
      }
    }
  }
  return index;
}

/**
 * Joins aggregation rows to regions through the dimension value.
 * When several rows match the same region (e.g. both "US" and "USA" are present), the region keeps all of them;
 * their measure values can't be combined since the measure may not be additive, such as a ratio or a distinct count.
 */
export function matchRegions(
  rows: V1MetricsViewAggregationResponseDataItem[],
  dimension: string,
  measure: string,
  index: RegionIndex,
): RegionMatch {
  const values = new Map<string, RegionValue[]>();
  const unmatched = new Set<string>();
  for (const row of rows) {
    const label = row[dimension];
    const value = row[measure];
    if (label == null || value == null) continue;

    // A value spelled with the accents of a region's name or alias matches that region,
    // even where another region has the same name without accents:
    // "Shǎnxī" is Shaanxi, while "Shanxi" and "Shānxī" are Shanxi.
    // Otherwise accents are ignored.
    const ids =
      index.get(normalizeRegionValue(label, { keepAccents: true })) ??
      index.get(normalizeRegionValue(label));
    if (!ids) {
      unmatched.add(String(label));
      continue;
    }
    const entry = { value: Number(value), label: String(label) };
    for (const id of ids) {
      const entries = values.get(id);
      if (entries) entries.push(entry);
      else values.set(id, [entry]);
    }
  }
  // Keeps the result independent of the row order, which the query doesn't fix.
  for (const entries of values.values()) {
    entries.sort((a, b) => a.label.localeCompare(b.label));
  }
  return { values, unmatched: [...unmatched] };
}

function featureValues(feature: GeoJSON.Feature, key: string): unknown[] {
  const props = feature.properties ?? {};
  if (key === ALIASES_KEY) {
    return typeof props.aliases === "string" && props.aliases
      ? props.aliases.split("|")
      : [];
  }
  return props[key] != null ? [props[key]] : [];
}
