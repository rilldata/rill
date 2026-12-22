import type { UnaryRequest, UnaryResponse } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { createLocaleInterceptor } from "./request-locale";

function request(
  methodName: string,
  message: Record<string, unknown>,
  serviceTypeName = "rill.runtime.v1.RuntimeService",
): UnaryRequest {
  return {
    service: { typeName: serviceTypeName },
    method: { name: methodName },
    message,
  } as unknown as UnaryRequest;
}

async function intercept(req: UnaryRequest) {
  const interceptor = createLocaleInterceptor(() => "es");
  await interceptor(async () => ({}) as UnaryResponse)(req);
  return req.message as Record<string, unknown>;
}

describe("createLocaleInterceptor", () => {
  it("sets the locale of localized runtime requests", async () => {
    for (const method of ["ListResources", "GetResource", "GetExplore"]) {
      expect(await intercept(request(method, { locale: "" }))).toEqual({
        locale: "es",
      });
    }
    expect(
      await intercept(
        request("ResolveCanvas", {}, "rill.runtime.v1.QueryService"),
      ),
    ).toEqual({ locale: "es" });
  });

  it("keeps an explicit locale", async () => {
    expect(
      await intercept(request("GetResource", { locale: "pt-BR" })),
    ).toEqual({ locale: "pt-BR" });
  });

  it("leaves other requests as is", async () => {
    expect(await intercept(request("GetFile", { path: "/a.yaml" }))).toEqual({
      path: "/a.yaml",
    });
    expect(
      await intercept(
        request("MetricsViewAggregation", {}, "rill.runtime.v1.QueryService"),
      ),
    ).toEqual({});
  });
});
