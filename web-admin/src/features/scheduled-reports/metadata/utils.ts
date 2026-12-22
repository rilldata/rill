import { ordinal } from "@rilldata/web-common/lib/ordinal";
import cronstrue from "cronstrue";
import { DateTime } from "luxon";
import { V1ExportFormat } from "../../../client";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

export function exportFormatToPrettyString(format: V1ExportFormat): string {
  switch (format) {
    case V1ExportFormat.EXPORT_FORMAT_UNSPECIFIED:
      return m.report_format_unspecified();
    case V1ExportFormat.EXPORT_FORMAT_CSV:
      return m.report_format_csv();
    case V1ExportFormat.EXPORT_FORMAT_XLSX:
      return m.report_format_xlsx();
    case V1ExportFormat.EXPORT_FORMAT_PARQUET:
      return m.report_format_parquet();
    case V1ExportFormat.EXPORT_FORMAT_PDF:
      return m.report_format_pdf();
    default:
      return m.report_format_unknown();
  }
}

export function formatNextRunOn(nextRunOn: string, timeZone: string): string {
  // If the timezone is empty, interpret it as UTC
  if (timeZone === "") {
    timeZone = "UTC";
  }
  return DateTime.fromISO(nextRunOn)
    .setZone(timeZone)
    .toLocaleString(DateTime.DATETIME_FULL);
}

export function formatRefreshSchedule(cron: string) {
  let formattedRefreshSchedule: string;
  try {
    formattedRefreshSchedule = cronstrue.toString(cron, {
      verbose: true,
    });
  } catch {
    // cronstrue throws on syntax the runtime accepts, such as "@every 1h", so show those as written.
    return cron;
  }
  formattedRefreshSchedule = formattedRefreshSchedule.replace(
    /on day (\d*) of the month/,
    (_, day: number) => `on the ${ordinal(day)} of each month`,
  );

  return formattedRefreshSchedule;
}
