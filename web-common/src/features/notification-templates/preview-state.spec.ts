import { NotificationKind } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { ExportFormat } from "@rilldata/web-common/proto/gen/rill/runtime/v1/export_format_pb";
import {
  V1ExportFormat,
  type V1Resource,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import {
  activePreviewTab,
  makeFormSample,
  makePreviewSample,
  previewTabs,
} from "./preview-state";

describe("previewTabs", () => {
  it("shows the emails of the kinds the template applies to", () => {
    expect(
      previewTabs({ appliesToReports: true, appliesToAlerts: true }),
    ).toEqual(["report", "alert", "recovered", "error"]);
    expect(previewTabs({ appliesToReports: true })).toEqual(["report"]);
    expect(previewTabs({ appliesToAlerts: true })).toEqual([
      "alert",
      "recovered",
      "error",
    ]);
  });

  it("shows every email of a template that has never been valid", () => {
    expect(previewTabs(undefined)).toEqual([
      "report",
      "alert",
      "recovered",
      "error",
    ]);
  });
});

describe("activePreviewTab", () => {
  it("falls back to the first email when the selected one doesn't apply", () => {
    expect(activePreviewTab(["report", "alert"], "alert")).toBe("alert");
    expect(activePreviewTab(["alert", "recovered", "error"], "report")).toBe(
      "alert",
    );
    expect(activePreviewTab([], "report")).toBeUndefined();
  });
});

describe("makePreviewSample", () => {
  const report: V1Resource = {
    meta: { name: { name: "weekly_spend" } },
    report: {
      spec: {
        displayName: "Weekly spend",
        exportFormat: "EXPORT_FORMAT_XLSX",
        exportAttach: true,
        refreshSchedule: { timeZone: "America/New_York" },
        annotations: { explore: "campaigns" },
      },
    },
  };
  const alert: V1Resource = {
    meta: { name: { name: "spend_spike" } },
    alert: {
      spec: {
        resolver: "ai",
        annotations: { canvas: "overview" },
      },
    },
  };
  const dashboards: V1Resource[] = [
    {
      meta: { name: { name: "campaigns" } },
      explore: { spec: { displayName: "Campaign performance" } },
    },
  ];

  it("uses only the kind for sample values", () => {
    expect(makePreviewSample("report", undefined)).toEqual({
      kind: NotificationKind.REPORT,
    });
    expect(makePreviewSample("recovered", undefined)).toEqual({
      kind: NotificationKind.ALERT_RECOVERED,
    });
  });

  it("takes the values of a report", () => {
    expect(makePreviewSample("report", report, dashboards)).toEqual({
      kind: NotificationKind.REPORT,
      displayName: "Weekly spend",
      dashboardName: "Campaign performance",
      exportFormat: ExportFormat.XLSX,
      ai: false,
      timeZone: "America/New_York",
      attached: true,
    });
  });

  it("takes the values of an alert, with names when display names are missing", () => {
    expect(makePreviewSample("error", alert, dashboards)).toEqual({
      kind: NotificationKind.ALERT_ERROR,
      displayName: "spend_spike",
      dashboardName: "overview",
      exportFormat: ExportFormat.UNSPECIFIED,
      ai: true,
      timeZone: "",
      attached: false,
    });
  });

  it("ignores a resource of the other kind", () => {
    expect(makePreviewSample("alert", report)).toEqual({
      kind: NotificationKind.ALERT_TRIGGERED,
    });
  });
});

describe("makeFormSample", () => {
  it("renders a report with the dialog's values", () => {
    expect(
      makeFormSample("report", {
        displayName: " Weekly spend ",
        dashboardName: "Campaigns",
        exportFormat: V1ExportFormat.EXPORT_FORMAT_XLSX,
        ai: false,
        timeZone: "Asia/Kolkata",
        attached: true,
      }),
    ).toEqual({
      kind: NotificationKind.REPORT,
      displayName: "Weekly spend",
      dashboardName: "Campaigns",
      exportFormat: ExportFormat.XLSX,
      ai: false,
      timeZone: "Asia/Kolkata",
      attached: true,
    });
  });

  it("leaves out the export format and attachment of alerts", () => {
    expect(
      makeFormSample("recovered", {
        displayName: "",
        dashboardName: "Campaigns",
        exportFormat: V1ExportFormat.EXPORT_FORMAT_CSV,
        ai: true,
        timeZone: "",
        attached: true,
      }),
    ).toMatchObject({
      kind: NotificationKind.ALERT_RECOVERED,
      displayName: "",
      exportFormat: ExportFormat.UNSPECIFIED,
      ai: true,
      attached: false,
    });
  });
});
