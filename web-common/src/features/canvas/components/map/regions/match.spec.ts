import type * as GeoJSON from "geojson";
import { describe, expect, it } from "vitest";
import { calculateWrappedBounds } from "../map-utils";
import { buildRegionIndex, matchRegions, normalizeRegionValue } from "./match";

function region(
  properties: Record<string, unknown>,
  coordinates: number[][][] = [],
): GeoJSON.Feature {
  return {
    type: "Feature",
    properties,
    geometry: { type: "Polygon", coordinates },
  };
}

const COUNTRY_KEYS = ["iso_a2", "iso_a3", "iso_n3", "name"];

const countries = [
  region({
    id: "USA",
    name: "United States of America",
    iso_a2: "US",
    iso_a3: "USA",
    iso_n3: "840",
    aliases: "United States|USA|U.S.A.",
  }),
  region({
    id: "AUS",
    name: "Australia",
    iso_a2: "AU",
    iso_a3: "AUS",
    iso_n3: "036",
  }),
  region({ id: "IOA", name: "Indian Ocean Ter.", iso_a2: "AU" }),
  region({
    id: "CIV",
    name: "Côte d'Ivoire",
    iso_a2: "CI",
    iso_a3: "CIV",
    aliases: "Ivory Coast",
  }),
  region({ id: "SVK", name: "Slovakia", iso_a2: "SK", iso_a3: "SVK" }),
  // An alias that collides with another country's code must not steal it.
  region({ id: "KOR", name: "South Korea", iso_a2: "KR", aliases: "SK" }),
];

describe("normalizeRegionValue", () => {
  it("ignores case, accents, punctuation and whitespace", () => {
    expect(normalizeRegionValue("Côte d'Ivoire")).toBe("cotedivoire");
    expect(normalizeRegionValue("U.S.A.")).toBe("usa");
    expect(normalizeRegionValue("  New   York ")).toBe("newyork");
  });

  it("drops leading zeros from numeric codes", () => {
    expect(normalizeRegionValue("036")).toBe("36");
    expect(normalizeRegionValue(36)).toBe("36");
    expect(normalizeRegionValue("0")).toBe("0");
  });

  it("keeps letters of non-Latin scripts", () => {
    expect(normalizeRegionValue("東京")).toBe("東京");
    expect(normalizeRegionValue("Москва")).toBe("москва");
  });

  it("keeps marks that tell non-Latin letters apart", () => {
    expect(normalizeRegionValue("Й-01")).not.toBe(normalizeRegionValue("И-01"));
  });
});

describe("matchRegions", () => {
  const index = buildRegionIndex(countries, COUNTRY_KEYS);

  it("matches codes, names and aliases", () => {
    const rows = [
      { country: "us", revenue: 10 },
      { country: "Ivory Coast", revenue: 5 },
      { country: 36, revenue: 3 },
    ];
    const { values, unmatched } = matchRegions(
      rows,
      "country",
      "revenue",
      index,
    );
    expect(values.get("USA")).toEqual([{ value: 10, label: "us" }]);
    expect(values.get("CIV")?.[0].value).toBe(5);
    expect(values.get("AUS")?.[0].value).toBe(3);
    expect(unmatched).toEqual([]);
  });

  it("matches every region that shares a code", () => {
    const { values } = matchRegions(
      [{ country: "AU", revenue: 1 }],
      "country",
      "revenue",
      index,
    );
    expect([...values.keys()].sort()).toEqual(["AUS", "IOA"]);
  });

  it("prefers the key listed first when keys collide", () => {
    const { values } = matchRegions(
      [{ country: "SK", revenue: 1 }],
      "country",
      "revenue",
      index,
    );
    expect([...values.keys()]).toEqual(["SVK"]);
  });

  it("prefers a region's name over another region's alias", () => {
    const states = [
      region({
        id: "US-DC",
        name: "District of Columbia",
        aliases: "Washington|Washington DC",
      }),
      region({ id: "US-WA", name: "Washington", aliases: "Wash." }),
    ];
    const { values, unmatched } = matchRegions(
      [
        { state: "Washington", revenue: 8 },
        { state: "District of Columbia", revenue: 2 },
        { state: "Washington DC", revenue: 1 },
      ],
      "state",
      "revenue",
      buildRegionIndex(states, ["name"]),
    );
    expect(values.get("US-WA")).toEqual([{ value: 8, label: "Washington" }]);
    expect(values.get("US-DC")).toEqual([
      { value: 2, label: "District of Columbia" },
      { value: 1, label: "Washington DC" },
    ]);
    expect(unmatched).toEqual([]);
  });

  it("matches the accents a value is spelled with before ignoring them", () => {
    // As in the built-in boundaries: Chinese provinces whose names differ only in tone marks,
    // and a Mexican state whose name, without its accent, is another state's alias.
    const states = [
      region({ id: "CN-SN", name: "Shaanxi", aliases: "Shǎnxī" }),
      region({ id: "CN-SX", name: "Shanxi", aliases: "Shānxī" }),
      region({ id: "MX-MEX", name: "México", aliases: "State of Mexico" }),
      region({ id: "MX-DIF", name: "Distrito Federal", aliases: "Mexico" }),
    ];
    const statesIndex = buildRegionIndex(states, ["name"]);
    const matchedIds = (state: string) => [
      ...matchRegions(
        [{ state, revenue: 1 }],
        "state",
        "revenue",
        statesIndex,
      ).values.keys(),
    ];

    expect(matchedIds("Shǎnxī")).toEqual(["CN-SN"]);
    expect(matchedIds("Shaanxi")).toEqual(["CN-SN"]);
    expect(matchedIds("Shānxī")).toEqual(["CN-SX"]);
    expect(matchedIds("Shanxi")).toEqual(["CN-SX"]);
    // Accents that no region is spelled with are ignored.
    expect(matchedIds("Shànxi")).toEqual(["CN-SX"]);
    // A value without accents matches a name before an alias, as if both had none.
    expect(matchedIds("Mexico")).toEqual(["MX-MEX"]);
    expect(matchedIds("México")).toEqual(["MX-MEX"]);
  });

  it("matches a value spelled without accents to the region spelled that way", () => {
    const index = buildRegionIndex(
      [region({ id: "Cafe" }), region({ id: "Café" })],
      ["id"],
    );
    const matchedIds = (value: string) => [
      ...matchRegions(
        [{ id: value, revenue: 1 }],
        "id",
        "revenue",
        index,
      ).values.keys(),
    ];

    expect(matchedIds("Cafe")).toEqual(["Cafe"]);
    expect(matchedIds("CAFE")).toEqual(["Cafe"]);
    expect(matchedIds("Café")).toEqual(["Café"]);
  });

  it("keeps every row that matches a region, regardless of row order", () => {
    const rows = [
      { country: "USA", revenue: 2 },
      { country: "US", revenue: 1 },
    ];
    const expected = [
      { value: 1, label: "US" },
      { value: 2, label: "USA" },
    ];
    for (const ordered of [rows, [...rows].reverse()]) {
      const { values } = matchRegions(ordered, "country", "revenue", index);
      expect(values.get("USA")).toEqual(expected);
    }
  });

  it("reports distinct unmatched values and skips nulls", () => {
    const { unmatched } = matchRegions(
      [
        { country: "Atlantis", revenue: 1 },
        { country: "Atlantis", revenue: 2 },
        { country: null, revenue: 3 },
        { country: "US", revenue: null },
      ],
      "country",
      "revenue",
      index,
    );
    expect(unmatched).toEqual(["Atlantis"]);
  });

  it("only matches the selected key", () => {
    const isoOnly = buildRegionIndex(countries, ["iso_a3"]);
    const { values, unmatched } = matchRegions(
      [
        { country: "USA", revenue: 1 },
        { country: "US", revenue: 2 },
      ],
      "country",
      "revenue",
      isoOnly,
    );
    expect([...values.keys()]).toEqual(["USA"]);
    expect(unmatched).toEqual(["US"]);
  });
});

describe("calculateWrappedBounds", () => {
  it("fits shapes that cross the antimeridian without spanning the globe", () => {
    // Shaped like Russia: most of it in the east, the tip of Chukotka west of the antimeridian.
    const russia = region({ id: "RUS" }, [
      [
        [30, 50],
        [180, 70],
        [30, 70],
        [30, 50],
      ],
      [
        [-180, 65],
        [-170, 66],
        [-180, 66],
        [-180, 65],
      ],
    ]);
    expect(calculateWrappedBounds([russia])).toEqual([
      [30, 50],
      [190, 70],
    ]);
  });

  it("keeps regular bounds for shapes in one hemisphere", () => {
    const shape = region({ id: "X" }, [
      [
        [-120, 30],
        [-70, 45],
        [-120, 45],
        [-120, 30],
      ],
    ]);
    expect(calculateWrappedBounds([shape])).toEqual([
      [-120, 30],
      [-70, 45],
    ]);
  });

  it("returns null without coordinates", () => {
    expect(calculateWrappedBounds([])).toBeNull();
  });
});
