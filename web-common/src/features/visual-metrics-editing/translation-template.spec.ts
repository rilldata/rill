import { describe, expect, it } from "vitest";
import {
  buildTranslation,
  isTranslationTemplate,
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

  it("can't resolve other templating alongside t calls", () => {
    expect(
      resolveTranslationDefaults(`{{ upper (t "rev" "Revenue") }}`),
    ).toBeUndefined();
    expect(
      resolveTranslationDefaults(`{{ t "rev" "Revenue" }} {{ now }}`),
    ).toBeUndefined();
  });

  it("detects templates that call t", () => {
    expect(isTranslationTemplate(`{{ t "a" }}`)).toBe(true);
    expect(isTranslationTemplate(`{{t "a"}}`)).toBe(true);
    expect(isTranslationTemplate(`{{- t "a" -}}`)).toBe(true);
    expect(isTranslationTemplate(`{{ upper (t "a") }}`)).toBe(true);
    expect(isTranslationTemplate(`{{ "a" | t }}`)).toBe(true);
    expect(isTranslationTemplate("Avg Bid")).toBe(false);
    expect(isTranslationTemplate(undefined)).toBe(false);
  });

  it("treats values with braces that don't call t as literal text", () => {
    for (const value of [
      "Computed as {{ revenue }} / {{ users }}",
      `{{ upper "rev" }}`,
      "{{ .t }}",
      "{{ total }}",
    ]) {
      expect(isTranslationTemplate(value)).toBe(false);
      expect(resolveTranslationDefaults(value)).toBe(value);
    }
  });
});
