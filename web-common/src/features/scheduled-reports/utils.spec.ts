import {
  extractRowsAndColumns,
  getDashboardNameFromReport,
  getExistingReportInitialFormValues,
  getFilterParamsFromAggregationRequest,
  getNewCanvasReportInitialFormValues,
  getNewReportInitialFormValues,
  isAIReportSpec,
  isCanvasReportSpec,
} from "@rilldata/web-common/features/scheduled-reports/utils";
import {
  V1ExportFormat,
  V1TimeGrain,
  type V1ReportSpec,
} from "@rilldata/web-common/runtime-client";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { TimeComparisonOption } from "@rilldata/web-common/lib/time/types";
import { describe, expect, it } from "vitest";

describe("extractRowsAndColumns", () => {
  const request = {
    dimensions: [
      { name: "publisher" },
      { name: "timestamp", timeGrain: V1TimeGrain.TIME_GRAIN_DAY },
    ],
    measures: [
      { name: "impressions" },
      { name: "impressions__delta_abs" },
      { name: "bid_price" },
    ],
    pivotOn: ["timestamp"],
  };

  it("lists the measures after the pivoted dimensions in the columns", () => {
    expect(extractRowsAndColumns(request)).toEqual({
      rows: ["publisher"],
      columns: ["timestamp_rill_TIME_GRAIN_DAY", "impressions", "bid_price"],
    });
  });

  it("lists the measures after the row dimensions when they are on rows", () => {
    expect(
      extractRowsAndColumns({ ...request, pivotMeasuresOnRows: true }),
    ).toEqual({
      rows: ["publisher", "impressions", "bid_price"],
      columns: ["timestamp_rill_TIME_GRAIN_DAY"],
    });
  });
});

describe("getDashboardNameFromReport", () => {
  it("returns the canvas annotation for canvas reports", () => {
    const reportSpec: V1ReportSpec = {
      annotations: { canvas: "my_canvas" },
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("my_canvas");
  });

  it("returns the explore annotation for explore reports", () => {
    const reportSpec: V1ReportSpec = {
      annotations: { explore: "my_explore" },
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("my_explore");
  });

  it("falls back to the metrics view from the query args", () => {
    const reportSpec: V1ReportSpec = {
      annotations: {},
      queryArgsJson: JSON.stringify({ metrics_view: "my_metrics_view" }),
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("my_metrics_view");
  });

  it("returns the explore from the resolver properties for AI reports", () => {
    const reportSpec: V1ReportSpec = {
      resolver: "ai",
      resolverProperties: { prompt: "Analyze", explore: "my_explore" },
      annotations: {},
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("my_explore");
  });

  it("returns an empty name for AI reports without an explore", () => {
    const reportSpec: V1ReportSpec = {
      resolver: "ai",
      resolverProperties: { prompt: "Analyze" },
      annotations: {},
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("");
  });

  it("does not throw for query-less reports with empty queryArgsJson", () => {
    // Proto string fields default to "", which must not be passed to JSON.parse.
    const reportSpec: V1ReportSpec = {
      annotations: {},
      queryArgsJson: "",
    };
    expect(getDashboardNameFromReport(reportSpec)).toEqual("");
  });
});

describe("isCanvasReportSpec", () => {
  it("detects canvas reports via the canvas annotation", () => {
    expect(isCanvasReportSpec({ annotations: { canvas: "c1" } })).toBe(true);
    expect(isCanvasReportSpec({ annotations: { explore: "e1" } })).toBe(false);
    expect(isCanvasReportSpec({})).toBe(false);
  });
});

describe("isAIReportSpec", () => {
  it("detects AI reports via the resolver", () => {
    expect(isAIReportSpec({ resolver: "ai" })).toBe(true);
    expect(isAIReportSpec({ resolver: "legacy_metrics" })).toBe(false);
    expect(isAIReportSpec({})).toBe(false);
  });
});

describe("getNewCanvasReportInitialFormValues", () => {
  it("defaults to PDF format with all PDF options enabled", () => {
    const values = getNewCanvasReportInitialFormValues("user@example.com");
    expect(values.exportFormat).toEqual(V1ExportFormat.EXPORT_FORMAT_PDF);
    expect(values.pdfIncludeFilters).toBe(true);
    expect(values.pdfAllTabs).toBe(true);
    expect(values.emailRecipients[0]).toEqual("user@example.com");
    expect(values.rows).toEqual([]);
    expect(values.columns).toEqual([]);
  });
});

describe("getExistingReportInitialFormValues", () => {
  it("extracts PDF options from the web_open_state annotation", () => {
    const reportSpec: V1ReportSpec = {
      displayName: "My Canvas Report",
      exportFormat: V1ExportFormat.EXPORT_FORMAT_PDF,
      annotations: {
        canvas: "c1",
        web_open_state: "tr=P7D&pdf_include_filters=false&pdf_all_tabs=true",
      },
    };
    const values = getExistingReportInitialFormValues(
      reportSpec,
      "user@example.com",
      {},
    );
    expect(values.exportFormat).toEqual(V1ExportFormat.EXPORT_FORMAT_PDF);
    expect(values.pdfIncludeFilters).toBe(false);
    expect(values.pdfAllTabs).toBe(true);
  });

  it("defaults PDF options to true when the state has none", () => {
    const values = getExistingReportInitialFormValues(
      { annotations: {} },
      "user@example.com",
      {},
    );
    expect(values.pdfIncludeFilters).toBe(true);
    expect(values.pdfAllTabs).toBe(true);
  });

  it("keeps the notification template and message", () => {
    const values = getExistingReportInitialFormValues(
      { notifyTemplate: "acme", notifyMessage: "Numbers are final." },
      "user@example.com",
      {},
    );
    expect(values.notificationTemplate).toBe("acme");
    expect(values.notificationMessage).toBe("Numbers are final.");
  });
});

describe("embed owner email", () => {
  it("puts the creator's email in its own field instead of the recipients when shown", () => {
    const values = getNewReportInitialFormValues("user@example.com", {}, true);
    expect(values.emailRecipients).toEqual([""]);
    expect(values.embedOwnerEmail).toEqual("user@example.com");
  });

  it("keeps the creator's email in the recipients when the field is hidden", () => {
    const values = getNewReportInitialFormValues("user@example.com", {});
    expect(values.emailRecipients).toEqual(["user@example.com", ""]);
    expect(values.embedOwnerEmail).toEqual("");
  });

  it("moves the saved creator email out of the recipients of an existing report", () => {
    const reportSpec: V1ReportSpec = {
      annotations: { admin_embed_owner_email: "Creator@example.com" },
      notifiers: [
        {
          connector: "email",
          properties: {
            recipients: ["creator@example.com", "other@example.com"],
          },
        },
      ],
    };
    // Outside of an embed, the editor's email is not the creator's email
    const values = getExistingReportInitialFormValues(
      reportSpec,
      "editor@example.com",
      {},
      true,
    );
    expect(values.emailRecipients).toEqual(["other@example.com", ""]);
    expect(values.embedOwnerEmail).toEqual("Creator@example.com");
  });
});

describe("getFilterParamsFromAggregationRequest", () => {
  it("maps the filter, time range, time zone and comparison", () => {
    const params = getFilterParamsFromAggregationRequest({
      where: createAndExpression([
        createInExpression("publisher", ["Facebook"]),
      ]),
      timeRange: {
        expression: "7D as of watermark/D",
        timeZone: "Asia/Kolkata",
      },
      comparisonTimeRange: { expression: "7D as of watermark/D offset -1P" },
    });

    expect(Object.fromEntries(params)).toEqual({
      f: "publisher IN ('Facebook')",
      tr: "7D as of watermark/D",
      tz: "Asia/Kolkata",
      compare_tr: TimeComparisonOption.CONTIGUOUS,
    });
  });

  it("maps a split previous complete range back to its preset", () => {
    const params = getFilterParamsFromAggregationRequest({
      timeRange: {
        isoDuration: "P1W",
        roundToGrain: V1TimeGrain.TIME_GRAIN_WEEK,
      },
    });

    expect(params.get("tr")).toEqual("rill-PWC");
  });

  it("maps an absolute range to wall-clock times in its time zone", () => {
    const params = getFilterParamsFromAggregationRequest({
      timeRange: {
        start: "2026-03-01T05:00:00Z",
        end: "2026-03-02T05:00:00Z",
        timeZone: "America/New_York",
      },
    });

    expect(params.get("tr")).toEqual(
      "2026-03-01T00:00:00.000Z,2026-03-02T00:00:00.000Z",
    );
  });

  it("defaults to all time when the request has no time range", () => {
    const params = getFilterParamsFromAggregationRequest({});

    expect(Object.fromEntries(params)).toEqual({ tr: "inf" });
  });
});
