import type { PartialMessage } from "@bufbuild/protobuf";
import {
  NotificationKind,
  type NotificationSample,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { ExportFormat } from "@rilldata/web-common/proto/gen/rill/runtime/v1/export_format_pb";
import type {
  V1ExportFormat,
  V1NotificationTemplateSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";

/** An email that a notification template produces. */
export type PreviewTab = "report" | "alert" | "recovered" | "error";

const tabKinds: Record<PreviewTab, NotificationKind> = {
  report: NotificationKind.REPORT,
  alert: NotificationKind.ALERT_TRIGGERED,
  recovered: NotificationKind.ALERT_RECOVERED,
  error: NotificationKind.ALERT_ERROR,
};

/**
 * Returns the emails a template produces, in the order of the preview's tabs.
 * Without a spec (a template that has never been valid), it returns all of them.
 */
export function previewTabs(
  spec: V1NotificationTemplateSpec | undefined,
): PreviewTab[] {
  const tabs: PreviewTab[] = [];
  if (!spec || spec.appliesToReports) tabs.push("report");
  if (!spec || spec.appliesToAlerts) tabs.push("alert", "recovered", "error");
  return tabs;
}

/** Returns the selected tab if the template produces that email, or else its first email. */
export function activePreviewTab(
  tabs: PreviewTab[],
  selected: PreviewTab,
): PreviewTab | undefined {
  return tabs.includes(selected) ? selected : tabs[0];
}

/**
 * Returns the values a preview renders the template with:
 * those of a report (for the report tab) or an alert (for the alert tabs) of the project,
 * or only the email's kind for the API's sample values.
 * The dashboard's display name comes from the dashboards of the project.
 */
export function makePreviewSample(
  tab: PreviewTab,
  sample: V1Resource | undefined,
  dashboards: V1Resource[] = [],
): PartialMessage<NotificationSample> {
  const kind = tabKinds[tab];
  const spec = tab === "report" ? sample?.report?.spec : sample?.alert?.spec;
  if (!spec) return { kind };

  const annotations = spec.annotations ?? {};
  const dashboardName = annotations.canvas || annotations.explore || "";
  const dashboard = dashboards.find(
    (d) => d.meta?.name?.name === dashboardName,
  );
  const dashboardDisplayName =
    dashboard?.canvas?.spec?.displayName ||
    dashboard?.explore?.spec?.displayName ||
    dashboardName;

  return {
    kind,
    displayName: spec.displayName || sample?.meta?.name?.name || "",
    dashboardName: dashboardDisplayName,
    exportFormat:
      tab === "report"
        ? exportFormat(sample?.report?.spec?.exportFormat)
        : ExportFormat.UNSPECIFIED,
    ai: spec.resolver === "ai",
    timeZone: spec.refreshSchedule?.timeZone ?? "",
    attached: tab === "report" && !!sample?.report?.spec?.exportAttach,
  };
}

/** Values of a report or alert dialog that its email preview uses. */
export type FormSampleValues = {
  /** Name of the report or alert; empty uses a sample name. */
  displayName: string;
  dashboardName: string;
  exportFormat?: V1ExportFormat;
  ai: boolean;
  timeZone: string;
  /** Whether a report's file is attached to its emails. */
  attached?: boolean;
};

/** Returns the values a report or alert dialog's preview renders the template with. */
export function makeFormSample(
  tab: PreviewTab,
  values: FormSampleValues,
): PartialMessage<NotificationSample> {
  return {
    kind: tabKinds[tab],
    displayName: values.displayName.trim(),
    dashboardName: values.dashboardName,
    exportFormat:
      tab === "report"
        ? exportFormat(values.exportFormat)
        : ExportFormat.UNSPECIFIED,
    ai: values.ai,
    timeZone: values.timeZone,
    attached: tab === "report" && !!values.attached,
  };
}

function exportFormat(format: V1ExportFormat | undefined): ExportFormat {
  return (
    ExportFormat[
      (format ?? "").replace("EXPORT_FORMAT_", "") as keyof typeof ExportFormat
    ] ?? ExportFormat.UNSPECIFIED
  );
}
