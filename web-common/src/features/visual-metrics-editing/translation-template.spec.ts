import { describe, expect, it } from "vitest";
import {
  buildTranslation,
  isTemplated,
  parseTranslation,
  resolveTranslationDefaults,
} from "./translation-template";

describe("translation-template", () => {
  it("parses a single t call", () => {
    expect(parseTranslation(`{{ t "avg_bid" "Avg Bid" }}`)).toEqual({
      key: "avg_bid",
      defaultValue: "Avg Bid",
    });
    expect(parseTranslation(`  {{t "avg_bid"}} `)).toEqual({ key: "avg_bid" });
    expect(parseTranslation('{{ t `avg_bid` `Say "hi"` }}')).toEqual({
      key: "avg_bid",
      defaultValue: `Say "hi"`,
    });
    expect(parseTranslation(`{{ t "q" "Say \\"hi\\"" }}`)).toEqual({
      key: "q",
      defaultValue: `Say "hi"`,
    });
  });

  it("doesn't parse other values as a single t call", () => {
    expect(parseTranslation("Avg Bid")).toBeUndefined();
    expect(parseTranslation(`{{ t "rev" "Revenue" }} (USD)`)).toBeUndefined();
    expect(parseTranslation(`{{ upper "rev" }}`)).toBeUndefined();
  });

  it("builds a t call that round-trips", () => {
    for (const translation of [
      { key: "avg_bid", defaultValue: "Avg Bid" },
      { key: "avg_bid" },
      { key: "q", defaultValue: `Say "hi" \\ {{ }}` },
      { key: "es", defaultValue: "Precio mínimo medio" },
    ]) {
      const raw = buildTranslation(translation);
      expect(parseTranslation(raw)).toEqual(translation);
    }
    expect(buildTranslation({ key: "a", defaultValue: "A" })).toBe(
      `{{ t "a" "A" }}`,
    );
  });

  it("resolves t calls with their defaults", () => {
    expect(resolveTranslationDefaults("Avg Bid")).toBe("Avg Bid");
    expect(resolveTranslationDefaults(`{{ t "avg_bid" "Avg Bid" }}`)).toBe(
      "Avg Bid",
    );
    expect(resolveTranslationDefaults(`{{ t "avg_bid" }}`)).toBe("avg_bid");
    expect(
      resolveTranslationDefaults(`{{ t "rev" "Revenue" }} ({{ t "usd" }})`),
    ).toBe("Revenue (usd)");
  });

  it("can't resolve other templating", () => {
    expect(resolveTranslationDefaults(`{{ upper "rev" }}`)).toBeUndefined();
    expect(
      resolveTranslationDefaults(`{{ t "rev" "Revenue" }} {{ now }}`),
    ).toBeUndefined();
  });

  it("detects templating", () => {
    expect(isTemplated(`{{ t "a" }}`)).toBe(true);
    expect(isTemplated("Avg Bid")).toBe(false);
    expect(isTemplated(undefined)).toBe(false);
  });
});
