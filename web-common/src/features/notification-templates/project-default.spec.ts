import { describe, expect, it } from "vitest";
import { setProjectDefault } from "./project-default";

describe("setProjectDefault", () => {
  it("adds the default and keeps the rest of the file", () => {
    const rillYAML = `compiler: rillv1

# Shown in the project list
display_name: Acme
`;
    expect(setProjectDefault(rillYAML, "report", "acme")).toBe(`compiler: rillv1

# Shown in the project list
display_name: Acme
reports:
  notify:
    template: acme
`);
  });

  it("replaces the current default and keeps the kind's other defaults", () => {
    const rillYAML = `reports:
  notify:
    template: ops # the old one
    email:
      recipients: [team@example.com]
alerts:
  notify:
    template: ops
`;
    expect(setProjectDefault(rillYAML, "report", "acme")).toBe(`reports:
  notify:
    template: acme # the old one
    email:
      recipients: [team@example.com]
alerts:
  notify:
    template: ops
`);
  });

  it("fills in a key that has no value", () => {
    expect(setProjectDefault("alerts:\n", "alert", "acme")).toBe(
      "alerts:\n  notify:\n    template: acme\n",
    );
    expect(setProjectDefault("", "alert", "acme")).toBe(
      "alerts:\n  notify:\n    template: acme\n",
    );
  });

  it("removes the default and the keys it leaves empty", () => {
    const rillYAML = `display_name: Acme
reports:
  notify:
    template: acme
alerts:
  notify:
    template: acme
    slack:
      channels: [alerts]
`;
    const withoutReports = setProjectDefault(rillYAML, "report", "");
    expect(withoutReports).toBe(`display_name: Acme
alerts:
  notify:
    template: acme
    slack:
      channels: [alerts]
`);
    expect(setProjectDefault(withoutReports, "alert", "")).toBe(
      `display_name: Acme
alerts:
  notify:
    slack:
      channels: [alerts]
`,
    );
  });

  it("refuses to rewrite a rill.yaml with errors", () => {
    expect(() => setProjectDefault("reports: [", "report", "acme")).toThrow(
      /rill.yaml has errors/,
    );
  });
});
