import { createServer, type Server, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import {
  afterAll,
  afterEach,
  beforeAll,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import { downloadExport } from "./download";

describe("downloadExport", () => {
  let server: Server;
  let url: string;
  let respond: (res: ServerResponse) => void;

  beforeAll(async () => {
    server = createServer((_, res) => respond(res));
    await new Promise<void>((resolve) =>
      server.listen(0, "127.0.0.1", resolve),
    );
    url = `http://127.0.0.1:${(server.address() as AddressInfo).port}/v1/download?token=t`;
  });

  afterAll(() => {
    server.close();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it.each([
    {
      name: "the runtime's error",
      status: 500,
      headers: { "Content-Type": "text/plain; charset=utf-8" },
      body: "pivot would produce 20000 columns, which exceeds the limit of 15000\n",
      message:
        "pivot would produce 20000 columns, which exceeds the limit of 15000",
    },
    {
      name: "a proxy's error page",
      status: 502,
      headers: { "Content-Type": "text/html" },
      body: "<html><body>Bad Gateway</body></html>",
      message: "502 Bad Gateway",
    },
  ])("rejects with $name", async ({ status, headers, body, message }) => {
    respond = (res) => res.writeHead(status, headers).end(body);
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click");

    await expect(downloadExport(url)).rejects.toThrow(message);
    expect(click).not.toHaveBeenCalled();
  });

  it.each([
    {
      name: "the runtime's filename",
      headers: {
        "Content-Type": "text/csv",
        "Content-Disposition":
          'attachment; filename="orders_filtered_20261218101500.csv"',
      },
      filename: "orders_filtered_20261218101500.csv",
    },
    {
      // Runtimes that don't expose Content-Disposition to cross-origin callers.
      name: "a name by content type without Content-Disposition",
      headers: { "Content-Type": "text/csv" },
      filename: "export.csv",
    },
  ])("saves the file under $name", async ({ headers, filename }) => {
    respond = (res) =>
      res.writeHead(200, headers).end("country,orders\nUS,3\n");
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
    // jsdom's Blob has no text().
    const reader = new FileReader();
    const text = new Promise((resolve) => (reader.onload = resolve));
    reader.readAsText(saved!);
    await text;
    expect(reader.result).toBe("country,orders\nUS,3\n");
  });
});
