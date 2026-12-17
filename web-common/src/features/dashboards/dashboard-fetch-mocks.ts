import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
import type {
  V1CanvasSpec,
  V1ComponentSpec,
  V1ExploreSpec,
  V1GetExploreResponse,
  V1GetResourceResponse,
  V1MetricsViewAggregationResponse,
  V1MetricsViewSpec,
  V1ResolveCanvasResponse,
  V1ResolvedTimeRange,
  V1Resource,
  V1TimeRangeSummary,
} from "@rilldata/web-common/runtime-client";
import { afterAll, beforeAll, beforeEach, vi } from "vitest";
import { asyncWait } from "../../lib/waitUtils";

export class DashboardFetchMocks {
  private responses = new Map<string, any>();
  // Every resource mocked so far, keyed by name. GetResource serves one of these,
  // ListResources serves all of them.
  private resources = new Map<string, V1Resource>();
  // Error message per metrics view whose time range summary request fails.
  private timeRangeErrors = new Map<string, string>();
  // Error message per metrics view whose `MetricsViewTimeRanges` request alone fails.
  private resolvedRillTimesErrors = new Map<string, string>();
  private aggregationRequestMocks: {
    regex: RegExp;
    response: V1MetricsViewAggregationResponse;
  }[] = [];
  // Parsed bodies of the Connect requests received since the current test started.
  private requests: { method: string; body: any }[] = [];
  // ListResources responds once this settles. See `holdListResources`.
  private listResourcesHeld: Promise<void> | undefined;
  // Error message ListResources fails with, when set.
  private listResourcesError: string | undefined;

  public static useDashboardFetchMocks(): DashboardFetchMocks {
    const mock = new DashboardFetchMocks();

    beforeAll(() => {
      vi.stubGlobal("fetch", (url, { body }) => mock.fetchMock(url, body));
    });

    beforeEach(() => {
      mock.clearRequests();
      mock.listResourcesHeld = undefined;
      mock.listResourcesError = undefined;
    });

    afterAll(() => {
      vi.unstubAllGlobals();
    });

    return mock;
  }

  public mockMetricsView(name: string, resp: V1MetricsViewSpec) {
    const resource: V1Resource = {
      meta: {
        name: {
          kind: ResourceKind.MetricsView,
          name,
        },
      },
      metricsView: {
        state: {
          validSpec: resp,
        },
      },
    };
    this.resources.set(name, resource);
    this.responses.set(`resource__${name}`, {
      resource,
    } as V1GetResourceResponse);
  }

  /**
   * Holds back ListResources responses until the returned function is called,
   * so that the filter managers get the metrics view specs after the rest of the dashboard has loaded.
   */
  public holdListResources() {
    let release!: () => void;
    this.listResourcesHeld = new Promise((resolve) => (release = resolve));
    return release;
  }

  public mockListResourcesError(message: string) {
    this.listResourcesError = message;
  }

  /** Adds a resource that ListResources and GetResource serve, for kinds without a dedicated mock. */
  public mockResource(resource: V1Resource) {
    const name = resource.meta?.name?.name ?? "";
    this.resources.set(name, resource);
    this.responses.set(`resource__${name}`, {
      resource,
    } as V1GetResourceResponse);
  }

  /** Removes a resource added with `mockResource`, since mocks last for every test of a file. */
  public unmockResource(name: string) {
    this.resources.delete(name);
    this.responses.delete(`resource__${name}`);
  }

  public mockMetricsExplore(
    name: string,
    metricsView: V1MetricsViewSpec,
    explore: V1ExploreSpec,
    // The resource name of the metrics view, which can differ in casing from `explore.metricsView`.
    metricsViewName = explore.metricsView ?? name,
  ) {
    this.responses.set(`resources__explore__${name}`, {
      metricsView: {
        meta: {
          name: {
            kind: ResourceKind.MetricsView,
            name: metricsViewName,
          },
        },
        metricsView: {
          state: {
            validSpec: metricsView,
          },
        },
      },
      explore: {
        meta: {
          name: {
            kind: ResourceKind.Explore,
            name,
          },
        },
        explore: {
          state: {
            validSpec: explore,
          },
        },
      },
    } as V1GetExploreResponse);
  }

  /**
   * Mocks the ResolveCanvas response, which is the single request a canvas dashboard loads from.
   * `metricsViews` are the metrics views the canvas references, which reach the canvas as
   * resources rather than through GetResource. `components` are the components its rows render,
   * and `metricsViewRefs` the metrics views each of them references, as the parser links them.
   */
  public mockCanvas(
    name: string,
    canvas: V1CanvasSpec,
    metricsViews: Record<string, V1MetricsViewSpec>,
    components: Record<string, V1ComponentSpec> = {},
    metricsViewRefs: Record<string, string[]> = {},
  ) {
    this.responses.set(`canvas__${name}`, {
      canvas: {
        meta: {
          name: {
            kind: ResourceKind.Canvas,
            name,
          },
        },
        canvas: {
          state: {
            validSpec: canvas,
          },
        },
      },
      resolvedComponents: Object.fromEntries(
        Object.entries(components).map(([componentName, spec]) => [
          componentName,
          {
            meta: {
              name: {
                kind: ResourceKind.Component,
                name: componentName,
              },
              refs: (metricsViewRefs[componentName] ?? []).map(
                (metricsViewName) => ({
                  kind: ResourceKind.MetricsView,
                  name: metricsViewName,
                }),
              ),
            },
            component: {
              state: {
                validSpec: spec,
              },
            },
          },
        ]),
      ),
      referencedMetricsViews: Object.fromEntries(
        Object.entries(metricsViews).map(([metricsViewName, spec]) => [
          metricsViewName,
          {
            meta: {
              name: {
                kind: ResourceKind.MetricsView,
                name: metricsViewName,
              },
            },
            metricsView: {
              state: {
                validSpec: spec,
              },
            },
          },
        ]),
      ),
    } as V1ResolveCanvasResponse);
  }

  public mockTimeRangeSummary(
    metricsViewName: string,
    resp: V1TimeRangeSummary,
  ) {
    this.responses.set(
      `queries__metrics-views__time-range-summary__${metricsViewName}`,
      {
        timeRangeSummary: resp,
      },
    );
  }

  /** Fails both `MetricsViewTimeRange` and `MetricsViewTimeRanges` for the metrics view, like a failed timestamp lookup in the runtime. */
  public mockTimeRangeError(metricsViewName: string, message: string) {
    this.timeRangeErrors.set(metricsViewName, message);
  }

  /** Fails only `MetricsViewTimeRanges` for the metrics view, so its summary still loads. Pass no message to stop failing. */
  public mockResolvedRillTimesError(metricsViewName: string, message?: string) {
    if (message) this.resolvedRillTimesErrors.set(metricsViewName, message);
    else this.resolvedRillTimesErrors.delete(metricsViewName);
  }

  public mockMetricsViewAggregation(
    regex: RegExp,
    response: V1MetricsViewAggregationResponse,
  ) {
    this.aggregationRequestMocks.push({ regex, response });
  }

  public mockResolvedRillTimes(
    metricsViewName: string,
    resolvedRillTimes: Record<string, V1ResolvedTimeRange>,
  ) {
    this.responses.set(
      `queries__metrics-views__time-ranges__${metricsViewName}`,
      Object.entries(resolvedRillTimes).map(([expression, tr]) => ({
        expression,
        ...tr,
      })),
    );
  }

  /**
   * Parsed bodies of the Connect requests received since the current test started or `clearRequests` was called,
   * limited to those for `method` if given.
   */
  public getRequests(method?: string): any[] {
    return this.requests
      .filter((request) => !method || request.method === method)
      .map((request) => request.body);
  }

  public clearRequests() {
    this.requests = [];
  }

  private async fetchMock(url: string, body: string | Uint8Array | undefined) {
    const u = new URL(url);

    // ConnectRPC routes: POST to /rill.runtime.v1.{Service}/{Method}
    const connectMatch = u.pathname.match(
      /^\/rill\.runtime\.v1\.(\w+)\/(\w+)$/,
    );
    if (connectMatch) {
      return this.handleConnectRequest(connectMatch[1], connectMatch[2], body);
    }

    const [, , , , type, ...parts] = u.pathname.split("/");
    let key: string;

    switch (type) {
      case "resource":
        key = type + "__" + u.searchParams.get("name.name");
        break;

      case "resources":
        key = type + "__" + parts[0] + "__" + u.searchParams.get("name");
        break;

      case "catalog":
        key = type + "__" + parts[0];
        break;

      case "queries":
        key = type + "__" + parts[0] + "__" + parts[2] + "__" + parts[1];
        break;

      case "metrics-views":
        key = type + "__" + parts[0] + "__" + parts[1];
        break;

      default:
        key = url;
        break;
    }

    // wait a tick
    await asyncWait(1);

    return {
      ready: true,
      ok: true,
      json: () => {
        if (body && parts[2] === "aggregation") {
          const bodyText = typeof body === "string" ? body : "";
          for (const { regex, response } of this.aggregationRequestMocks) {
            if (!regex.test(bodyText)) continue;
            return response;
          }
        }
        return this.responses.get(key);
      },
      headers: new Map([["content-type", "application/json"]]),
    };
  }

  private async handleConnectRequest(
    service: string,
    method: string,
    body: string | Uint8Array | undefined,
  ) {
    await asyncWait(1);

    // ConnectRPC may send body as Uint8Array or other typed array
    let bodyStr: string;
    if (typeof body === "string") {
      bodyStr = body;
    } else if (body && typeof body === "object") {
      bodyStr = new TextDecoder().decode(body as ArrayBufferView);
    } else {
      bodyStr = "";
    }
    const parsed = bodyStr ? JSON.parse(bodyStr) : {};
    this.requests.push({ method, body: parsed });
    let responseData: unknown;

    if (service === "RuntimeService" && method === "GetExplore") {
      responseData = this.responses.get(`resources__explore__${parsed.name}`);
    } else if (service === "RuntimeService" && method === "GetResource") {
      const name = parsed.name?.name;
      responseData = this.responses.get(`resource__${name}`);
    } else if (service === "RuntimeService" && method === "ListResources") {
      await this.listResourcesHeld;
      if (this.listResourcesError) {
        return Response.json(
          { code: "internal", message: this.listResourcesError },
          { status: 500 },
        );
      }
      const resources = [...this.resources.values()].filter(
        (resource) => !parsed.kind || resource.meta?.name?.kind === parsed.kind,
      );
      responseData = { resources };
    } else if (service === "QueryService" && method === "ResolveCanvas") {
      responseData = this.responses.get(`canvas__${parsed.canvas}`);
    } else if (
      service === "QueryService" &&
      (method === "MetricsViewTimeRanges" ||
        method === "MetricsViewTimeRange") &&
      this.timeRangeErrors.has(parsed.metricsViewName)
    ) {
      return Response.json(
        {
          code: "internal",
          message: this.timeRangeErrors.get(parsed.metricsViewName),
        },
        { status: 500 },
      );
    } else if (
      service === "QueryService" &&
      method === "MetricsViewTimeRanges" &&
      this.resolvedRillTimesErrors.has(parsed.metricsViewName)
    ) {
      return Response.json(
        {
          code: "internal",
          message: this.resolvedRillTimesErrors.get(parsed.metricsViewName),
        },
        { status: 500 },
      );
    } else if (
      service === "QueryService" &&
      method === "MetricsViewTimeRanges"
    ) {
      const resolvedTimeRanges =
        (this.responses.get(
          `queries__metrics-views__time-ranges__${parsed.metricsViewName}`,
        ) as V1ResolvedTimeRange[]) ?? [];
      responseData = {
        resolvedTimeRanges,
      };
    } else if (
      service === "QueryService" &&
      method === "MetricsViewTimeRange"
    ) {
      const stored = this.responses.get(
        `queries__metrics-views__time-range-summary__${parsed.metricsViewName}`,
      );
      if (stored?.timeRangeSummary) {
        // Convert short dates to RFC 3339 for proto Timestamp compatibility
        const s = stored.timeRangeSummary;
        responseData = {
          timeRangeSummary: {
            ...s,
            min: s.min && !s.min.includes("T") ? s.min + "T00:00:00Z" : s.min,
            max: s.max && !s.max.includes("T") ? s.max + "T00:00:00Z" : s.max,
          },
        };
      } else {
        responseData = stored;
      }
    } else if (
      service === "QueryService" &&
      method === "MetricsViewAggregation"
    ) {
      for (const { regex, response } of this.aggregationRequestMocks) {
        if (regex.test(bodyStr)) {
          responseData = response;
          break;
        }
      }
    }

    // ConnectRPC expects status, ok, headers (Headers), json(), arrayBuffer()
    const jsonBody = responseData ?? {};
    return {
      status: 200,
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: async () => jsonBody,
      arrayBuffer: async () =>
        new TextEncoder().encode(JSON.stringify(jsonBody)).buffer,
    };
  }
}
