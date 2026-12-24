import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { ExportReportResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/queries_pb";
import { QueryClient } from "@tanstack/svelte-query";
import { cleanup, render, screen } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/stores", async () => {
  const { readable } = await import("svelte/store");
  return {
    page: readable({
      url: new URL(
        "http://localhost/acme/sales/-/reports/weekly/export?execution_time=2026-12-21T00:00:00Z",
      ),
      params: { organization: "acme", project: "sales", report: "weekly" },
    }),
  };
});
vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({
    host: "http://runtime.test",
    instanceId: "default",
    queryService: {
      exportReport: () =>
        Promise.resolve(
          new ExportReportResponse({ downloadUrlPath: "/v1/download?token=t" }),
        ),
    },
  }),
}));
// Only canvas PDF reports render this, and importing it loads the whole canvas.
vi.mock(
  "@rilldata/web-admin/features/scheduled-reports/export/CanvasPdfReportExport.svelte",
  () => ({ default: () => {} }),
);

import Page from "./+page.svelte";

describe("report export page", () => {
  let respond: (response: Response) => void;

  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>((resolve) => (respond = resolve))),
    );
    // jsdom implements neither object URLs nor downloads.
    URL.createObjectURL = () => "blob:report";
    URL.revokeObjectURL = () => {};
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  // Renders the page and waits until it is downloading the file.
  async function renderDownloading() {
    render(Page, {
      props: { data: {} } as never,
      context: new Map([["$$_queryClient", new QueryClient()]]),
    });
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(screen.getByText(m.report_download_keep_open())).toBeTruthy();
    expect(screen.queryByText(m.report_download_retry_hint())).toBeNull();
  }

  it("says the report was downloaded once the file is saved", async () => {
    await renderDownloading();

    respond(new Response("country,orders\nUS,3\n"));

    expect(await screen.findByText(m.report_download_done())).toBeTruthy();
    expect(screen.queryByText(m.report_download_keep_open())).toBeNull();
    expect(screen.queryByText(m.report_download_retry_hint())).toBeNull();
  });

  it("shows the error and how to retry when the download fails", async () => {
    await renderDownloading();

    respond(
      new Response("query timed out", {
        status: 500,
        headers: { "Content-Type": "text/plain" },
      }),
    );

    expect(await screen.findByText("query timed out")).toBeTruthy();
    expect(screen.getByText(m.report_download_retry_hint())).toBeTruthy();
    expect(screen.queryByText(m.report_download_keep_open())).toBeNull();
  });
});
