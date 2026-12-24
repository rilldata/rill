import { afterEach, describe, expect, it, vi } from "vitest";
import { downloadExport } from "./download";

describe("downloadExport", () => {
  const url = "http://localhost:9009/v1/download?token=t";

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it.each([
    {
      name: "the runtime's error",
      status: 500,
      statusText: "Internal Server Error",
      headers: { "Content-Type": "text/plain; charset=utf-8" },
      body: "pivot would produce 20000 columns, which exceeds the limit of 15000\n",
      message:
        "pivot would produce 20000 columns, which exceeds the limit of 15000",
    },
    {
      name: "a proxy's error page",
      status: 502,
      statusText: "Bad Gateway",
      headers: { "Content-Type": "text/html" },
      body: "<html><body>Bad Gateway</body></html>",
      message: "502 Bad Gateway",
    },
  ])(
    "rejects with $name",
    async ({ status, statusText, headers, body, message }) => {
      vi.stubGlobal("fetch", () =>
        Promise.resolve(new Response(body, { status, statusText, headers })),
      );
      const click = vi.spyOn(HTMLAnchorElement.prototype, "click");

      await expect(downloadExport(url)).rejects.toThrow(message);
      expect(click).not.toHaveBeenCalled();
    },
  );

  it.each([
    {
      name: "the runtime's filename",
      disposition: "attachment; filename=orders_filtered_20261218101500.csv",
      filename: "orders_filtered_20261218101500.csv",
    },
    {
      name: "a quoted filename",
      disposition: 'attachment; filename="orders filtered_20261218101500.csv"',
      filename: "orders filtered_20261218101500.csv",
    },
    {
      name: "a non-ASCII filename",
      disposition:
        "attachment; filename*=utf-8''caf%C3%A9_filtered_20261218101500.csv",
      filename: "café_filtered_20261218101500.csv",
    },
    {
      // Runtimes that don't expose Content-Disposition to cross-origin callers.
      name: "a name by content type without Content-Disposition",
      disposition: undefined,
      filename: "export.csv",
    },
  ])("saves the file under $name", async ({ disposition, filename }) => {
    const body = "country,orders\nUS,3\n";
    const headers = new Headers({ "Content-Type": "text/csv" });
    if (disposition) headers.set("Content-Disposition", disposition);
    vi.stubGlobal("fetch", () =>
      Promise.resolve(new Response(body, { headers })),
    );
    // jsdom implements neither object URLs nor downloads.
    let saved: Blob | undefined;
    URL.createObjectURL = (blob: Blob) => {
      saved = blob;
      return "blob:export";
    };
    URL.revokeObjectURL = () => {};
    let downloadName = "";
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      downloadName = this.download;
    });

    await downloadExport(url);

    expect(downloadName).toBe(filename);
    // Depending on the Node version, the Blob is Node's (which jsdom's FileReader rejects)
    // or jsdom's (which has no text()), so compare sizes instead of reading it.
    expect(saved?.size).toBe(body.length);
  });

  it("asks before leaving the page until the download settles", async () => {
    let respond: (response: Response) => void = () => {};
    vi.stubGlobal(
      "fetch",
      () => new Promise<Response>((resolve) => (respond = resolve)),
    );
    const leavesFreely = () =>
      window.dispatchEvent(new Event("beforeunload", { cancelable: true }));

    const download = downloadExport(url);
    expect(leavesFreely()).toBe(false);

    respond(new Response("query failed", { status: 500 }));
    await expect(download).rejects.toThrow();
    expect(leavesFreely()).toBe(true);
  });
});
