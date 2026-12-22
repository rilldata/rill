import { makeHref } from "@rilldata/web-common/features/dashboards/dashboard-utils";
import { describe, it, expect } from "vitest";

describe("makeHref", () => {
  const TestCases: {
    uri: string | number | boolean | null;
    dimValue: string;
    expected: string | undefined;
  }[] = [
    {
      uri: null,
      dimValue: "http://localhost/dim",
      expected: undefined,
    },
    {
      uri: "http://localhost",
      dimValue: "http://localhost/dim",
      expected: "http://localhost",
    },
    {
      uri: true,
      dimValue: "http://localhost/dim",
      expected: "http://localhost/dim",
    },
    {
      uri: 1,
      dimValue: "http://localhost/dim",
      expected: "http://localhost/dim",
    },
    {
      uri: true,
      dimValue: "example.com/dim",
      expected: "https://example.com/dim",
    },
    {
      uri: true,
      dimValue: "mailto:team@example.com",
      expected: "mailto:team@example.com",
    },
    {
      uri: true,
      dimValue: "HTTPS://example.com/dim",
      expected: "HTTPS://example.com/dim",
    },
    // Schemes that can run script or render attacker content are never linked.
    {
      uri: true,
      dimValue: "javascript:alert(document.domain)",
      expected: undefined,
    },
    {
      uri: true,
      dimValue: "JaVaScRiPt:alert(document.domain)",
      expected: undefined,
    },
    {
      uri: true,
      dimValue: "data:text/html,<script>alert(1)</script>",
      expected: undefined,
    },
    {
      uri: true,
      dimValue: "vbscript:msgbox(1)",
      expected: undefined,
    },
    {
      uri: "java script:alert(document.domain)",
      dimValue: "dim",
      expected: undefined,
    },
  ];
  for (const { uri, dimValue, expected } of TestCases) {
    it(`makeHref(${uri}, ${dimValue})=${expected}`, () => {
      expect(makeHref(uri as string | boolean | null, dimValue)).toEqual(
        expected,
      );
    });
  }
});
