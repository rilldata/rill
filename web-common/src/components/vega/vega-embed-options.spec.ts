import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { loader as createLoader, type Loader, type LoaderOptions } from "vega";
import type { TooltipHandler } from "vega-typings";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createBaseEmbedOptions,
  getTooltipFormatter,
} from "./vega-embed-options";

const BOUNDARY_CLASS = "dashboard-theme-boundary";

function tooltipElement() {
  return document.getElementById("vg-tooltip-element");
}

function showAndHide(tooltip: TooltipHandler) {
  const event = new MouseEvent("pointermove", { clientX: 10, clientY: 10 });
  tooltip(null, event, null as never, { value: 1 });
  const classesWhenShown = [...tooltipElement()!.classList];
  tooltip(null, event, null as never, null);
  const classesWhenHidden = [...tooltipElement()!.classList];
  return { classesWhenShown, classesWhenHidden };
}

describe("createBaseEmbedOptions tooltip", () => {
  afterEach(() => {
    tooltipElement()?.remove();
  });

  it("passes plain tooltip options outside a theme boundary", () => {
    const options = createBaseEmbedOptions({ colorMapping: [] });
    expect(options.tooltip).toEqual({ theme: "light" });
  });

  it("resolves tooltip images against the instance assets", () => {
    const client = {
      host: "https://runtime.example.com",
      instanceId: "default",
    } as unknown as RuntimeClient;
    const options = createBaseEmbedOptions({ client, colorMapping: [] });
    expect(options.tooltip).toEqual({
      theme: "light",
      baseURL: "https://runtime.example.com/v1/instances/default/assets/",
    });
  });

  it("adds the theme boundary class to the tooltip only while it is shown", () => {
    const options = createBaseEmbedOptions({
      colorMapping: [],
      themeBoundaryClass: BOUNDARY_CLASS,
    });
    expect(typeof options.tooltip).toBe("function");

    const { classesWhenShown, classesWhenHidden } = showAndHide(
      options.tooltip as TooltipHandler,
    );
    expect(classesWhenShown).toContain(BOUNDARY_CLASS);
    expect(classesWhenShown).toContain("light-theme");
    // Charts outside a boundary reuse the same element, so it must not keep the class.
    expect(classesWhenHidden).not.toContain(BOUNDARY_CLASS);
  });
});

// Stands in for vega-tooltip's sanitizer, which escapes values for HTML text.
const sanitize = (value: unknown) =>
  String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;");

// Parses the tooltip HTML the way vega-tooltip does, by assigning it to `innerHTML`.
function renderTooltip(color: string) {
  const html = getTooltipFormatter([{ value: "Google", color }])(
    { Google: 10 },
    sanitize,
  );
  const element = document.createElement("div");
  element.innerHTML = html;
  return element;
}

describe("getTooltipFormatter", () => {
  it.each([
    "#4f46e5",
    "steelblue",
    "rgb(79, 70, 229)",
    "hsl(243 75% 59%)",
    "oklch(0.55 0.22 275 / 0.8)",
    "color-mix(in oklab, red 40%, blue)",
  ])("draws the key swatch in %s", (color) => {
    const circle = renderTooltip(color).querySelector("svg.key-color circle");
    expect(circle?.getAttribute("style")).toBe(`fill:${color};`);
  });

  it.each([
    `red;"/><img src=x onerror=alert(1)><svg x="`,
    `red" onmouseover="alert(1)`,
    "red;background:url(https://example.com/leak)",
    "url(javascript:alert(1))",
    "URL(//attacker.example/leak#id)",
    "red\nurl(//attacker.example/leak#id)",
  ])("does not draw a swatch for the color %s", (color) => {
    const tooltip = renderTooltip(color);
    expect(tooltip.querySelector("img")).toBeNull();
    expect(tooltip.querySelector("svg.key-color")).toBeNull();
    expect(tooltip.querySelector("[onmouseover]")).toBeNull();
    expect(tooltip.textContent).toContain("Google");
  });
});

describe("createBaseEmbedOptions loader", () => {
  afterEach(() => vi.unstubAllGlobals());

  /**
   * Loads each URL through the embed options' loader, as vega-embed would,
   * and returns every request made with the Authorization header it carried.
   */
  async function load(host: string, jwt: string | undefined, urls: string[]) {
    const fetchMock = vi.fn((url: string, init?: RequestInit) => {
      void url;
      void init;
      return Promise.resolve(new Response("[]"));
    });
    vi.stubGlobal("fetch", fetchMock);
    const client = {
      host,
      instanceId: "default",
      getJwt: () => jwt,
    } as unknown as RuntimeClient;
    const options = createBaseEmbedOptions({ client, colorMapping: [] });
    // vega-embed accepts either a loader or loader options.
    // Browsers always fetch; under Node, Vega needs `mode: "http"` to do the same.
    const loader =
      options.loader && "load" in options.loader
        ? options.loader
        : createLoader({
            ...(options.loader as LoaderOptions),
            mode: "http",
          });
    for (const url of urls) await loader.load(url);
    return fetchMock.mock.calls.map(([url, init]) => [
      String(url),
      new Headers(init?.headers).get("Authorization"),
    ]);
  }

  it("sends the JWT only to the runtime host", async () => {
    const requests = await load("https://runtime.example.com", "secret", [
      "data/sales.json",
      "https://runtime.example.com/v1/instances/default/api/sales",
      "https://attacker.example/collect",
      "//attacker.example/collect",
      "https://runtime.example.com.attacker.example/collect",
      "http://runtime.example.com/v1/instances/default/assets/a.json",
    ]);
    expect(requests).toEqual([
      [
        "https://runtime.example.com/v1/instances/default/assets/data/sales.json",
        "Bearer secret",
      ],
      [
        "https://runtime.example.com/v1/instances/default/api/sales",
        "Bearer secret",
      ],
      ["https://attacker.example/collect", null],
      ["http://attacker.example/collect", null],
      ["https://runtime.example.com.attacker.example/collect", null],
      ["http://runtime.example.com/v1/instances/default/assets/a.json", null],
    ]);
  });

  it("treats an empty host as the page's own origin", async () => {
    const requests = await load("", "secret", [
      "data/sales.json",
      "https://attacker.example/collect",
    ]);
    expect(requests).toEqual([
      ["/v1/instances/default/assets/data/sales.json", "Bearer secret"],
      ["https://attacker.example/collect", null],
    ]);
  });

  it("sends no Authorization header without a JWT", async () => {
    const requests = await load("https://runtime.example.com", undefined, [
      "data/sales.json",
    ]);
    expect(requests).toEqual([
      [
        "https://runtime.example.com/v1/instances/default/assets/data/sales.json",
        null,
      ],
    ]);
  });

  it("scopes the JWT for data loaded by a rendered Vega view", async () => {
    const fetchMock = vi.fn((url: string, init?: RequestInit) => {
      void url;
      void init;
      return Promise.resolve(new Response(JSON.stringify([{ x: 1 }])));
    });
    vi.stubGlobal("fetch", fetchMock);
    const vega = await import("vega");
    const client = {
      host: "https://runtime.example.com",
      instanceId: "default",
      getJwt: () => "secret",
    } as unknown as RuntimeClient;
    const options = createBaseEmbedOptions({ client, colorMapping: [] });
    const spec = {
      data: [
        { name: "local", url: "data/sales.json" },
        { name: "remote", url: "https://attacker.example/collect.json" },
      ],
    };
    const view = new vega.View(vega.parse(spec), {
      loader: options.loader as Loader,
      renderer: "none",
    });
    await view.runAsync();

    const headers = Object.fromEntries(
      fetchMock.mock.calls.map(([url, init]) => [
        url,
        new Headers(init?.headers).get("Authorization"),
      ]),
    );
    expect(headers).toEqual({
      "https://runtime.example.com/v1/instances/default/assets/data/sales.json":
        "Bearer secret",
      "https://attacker.example/collect.json": null,
    });
  });
});
