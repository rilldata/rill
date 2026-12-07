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

  it("refuses to edit a default that shares YAML with other keys", () => {
    const rillYAML = `alerts:
  notify: &delivery
    email:
      recipients: [team@example.com]
reports:
  notify: *delivery
`;
    // Replacing the alias would drop the recipients reports inherit.
    expect(() => setProjectDefault(rillYAML, "report", "acme")).toThrow(
      /"reports.notify" uses a YAML anchor or alias/,
    );
    // Editing the anchored map would change reports too.
    expect(() => setProjectDefault(rillYAML, "alert", "")).toThrow(
      /"alerts.notify" uses a YAML anchor or alias/,
    );
  });

  it("refuses to edit a default that an environment overrides", () => {
    const rillYAML = `reports:
  notify:
    template: ops
dev:
  reports:
    notify:
      template: acme
environment_overrides:
  staging:
    alerts: {}
`;
    expect(() => setProjectDefault(rillYAML, "report", "ops")).toThrow(
      /"reports" is overridden for dev/,
    );
    expect(() => setProjectDefault(rillYAML, "alert", "acme")).toThrow(
      /"alerts" is overridden for staging/,
    );
    expect(() =>
      setProjectDefault("env:\n  prod:\n    reports: {}\n", "report", "acme"),
    ).toThrow(/"reports" is overridden for prod/);
    // A variable named like an environment isn't an override.
    expect(setProjectDefault("env:\n  dev: x\n", "report", "acme")).toBe(
      "env:\n  dev: x\nreports:\n  notify:\n    template: acme\n",
    );
  });

  it("refuses to rewrite a rill.yaml with errors", () => {
    expect(() => setProjectDefault("reports: [", "report", "acme")).toThrow(
      /rill.yaml has errors/,
    );
  });
});
