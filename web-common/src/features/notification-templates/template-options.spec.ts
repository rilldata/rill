import type {
  V1NotificationTemplateSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import {
  hasTemplatesFor,
  makeTemplateValidOptions,
  templateToSave,
} from "./template-options";

function template(
  name: string,
  spec: V1NotificationTemplateSpec | undefined,
): V1Resource {
  return {
    meta: { name: { name } },
    notificationTemplate: { spec, state: { validSpec: spec } },
  };
}

const acme = template("acme", {
  displayName: "Acme Media",
  description: "Client-facing design",
  sender: { fromName: "Acme Analytics" },
  appliesToReports: true,
  appliesToAlerts: true,
});
const internal = template("internal", {
  displayName: "Acme Media, internal",
  appliesToReports: true,
  appliesToAlerts: true,
});
const alertsOnly = template("ops", {
  displayName: "Ops",
  appliesToAlerts: true,
});
const broken = template("broken", undefined);

function withDefault(r: V1Resource, kind: "report" | "alert"): V1Resource {
  const spec = {
    ...r.notificationTemplate?.state?.validSpec,
    ...(kind === "report"
      ? { defaultForReports: true }
      : { defaultForAlerts: true }),
  };
  return template(r.meta?.name?.name ?? "", spec);
}

describe("makeTemplateValidOptions", () => {
  it("offers Rill's standard design first when there's no default", () => {
    const validOptions = makeTemplateValidOptions([internal, acme], "report");
    expect(validOptions.defaultTemplate).toBe("");
    expect(validOptions.readOnly).toBe(false);
    expect(validOptions.options).toEqual([
      { value: "", label: "Standard design", description: "Rill's design" },
      {
        value: "acme",
        label: "Acme Media",
        description: "Client-facing design · Acme Analytics",
      },
      {
        value: "internal",
        label: "Acme Media, internal",
        description: undefined,
      },
    ]);
  });

  it("puts the default first as an empty value and doesn't offer the standard design", () => {
    const validOptions = makeTemplateValidOptions(
      [acme, withDefault(internal, "report")],
      "report",
    );
    expect(validOptions.defaultTemplate).toBe("internal");
    expect(validOptions.options.map((o) => [o.value, o.label])).toEqual([
      ["", "Acme Media, internal (project default)"],
      ["acme", "Acme Media"],
    ]);
    // A spec names the default when it inherits it
    expect(
      makeTemplateValidOptions(
        [acme, withDefault(internal, "report")],
        "report",
        "internal",
      ).options,
    ).toHaveLength(2);
  });

  it("uses the default for the kind only", () => {
    const templates = [acme, withDefault(internal, "alert")];
    expect(makeTemplateValidOptions(templates, "report").defaultTemplate).toBe(
      "",
    );
    expect(makeTemplateValidOptions(templates, "alert").defaultTemplate).toBe(
      "internal",
    );
  });

  it("leaves out templates that don't apply or have never been valid", () => {
    const templates = [acme, alertsOnly, broken];
    expect(
      makeTemplateValidOptions(templates, "report").options.map((o) => o.value),
    ).toEqual(["", "acme"]);
    expect(
      makeTemplateValidOptions(templates, "alert").options.map((o) => o.value),
    ).toEqual(["", "acme", "ops"]);
  });

  it("is read-only when a single template is also the default", () => {
    const validOptions = makeTemplateValidOptions(
      [withDefault(acme, "report")],
      "report",
    );
    expect(validOptions.readOnly).toBe(true);
    expect(validOptions.options).toHaveLength(1);
  });

  it("keeps a current template that no longer applies", () => {
    const validOptions = makeTemplateValidOptions([acme], "report", "deleted");
    expect(validOptions.options.at(-1)).toEqual({
      value: "deleted",
      label: "deleted",
      description: "This template no longer exists or doesn't apply",
    });
    // An empty value is the standard design or the default, so it's never added
    expect(
      makeTemplateValidOptions([withDefault(acme, "report")], "report", "")
        .options,
    ).toHaveLength(1);
  });

  it("doesn't name Rill in an embed", () => {
    const [standard] = makeTemplateValidOptions(
      [acme],
      "report",
      "",
      true,
    ).options;
    expect(standard).toEqual({
      value: "",
      label: "Standard design",
      description: undefined,
    });
  });
});

describe("templateToSave", () => {
  it("saves the default as empty, so the report or alert follows rill.yaml", () => {
    const templates = [acme, withDefault(internal, "report")];
    expect(templateToSave(templates, "report", "internal")).toBe("");
    expect(templateToSave(templates, "report", "acme")).toBe("acme");
    expect(templateToSave(templates, "report", "")).toBe("");
    // The default of the other kind is an explicit pick
    expect(templateToSave(templates, "alert", "internal")).toBe("internal");
  });
});

describe("hasTemplatesFor", () => {
  it("is true only for kinds with a valid template", () => {
    expect(hasTemplatesFor([alertsOnly, broken], "report")).toBe(false);
    expect(hasTemplatesFor([alertsOnly, broken], "alert")).toBe(true);
    expect(hasTemplatesFor([], "alert")).toBe(false);
  });
});
