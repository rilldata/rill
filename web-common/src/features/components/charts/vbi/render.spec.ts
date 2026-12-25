import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Spec } from "@visactor/vseed";

const {
  mockRenderSync,
  mockRelease,
  mockGetDataURL,
  mockGetCurrentSize,
  mockUpdateSpecSync,
  mockResizeSync,
} = vi.hoisted(() => ({
  mockRenderSync: vi.fn(),
  mockRelease: vi.fn(),
  mockGetDataURL: vi.fn(),
  mockGetCurrentSize: vi.fn(() => ({ width: 640, height: 360 })),
  mockUpdateSpecSync: vi.fn(),
  mockResizeSync: vi.fn(),
}));

vi.mock("@visactor/vchart", () => {
  class MockVChart {
    renderSync = mockRenderSync;
    release = mockRelease;
    getDataURL = mockGetDataURL;
    getCurrentSize = mockGetCurrentSize;
    updateSpecSync = mockUpdateSpecSync;
    resizeSync = mockResizeSync;
  }
  return { default: MockVChart };
});

import { mountVbiSurface } from "./render";

describe("VBI Canvas render.ts async PNG export", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("awaits async VChart.getDataURL() before releasing snapshot and never returns a raw Promise", async () => {
    const callOrder: string[] = [];
    mockGetDataURL.mockImplementation(async () => {
      await Promise.resolve();
      callOrder.push("getDataURL-resolved");
      return "data:image/png;base64,iVBORw0KGgo=";
    });
    mockRelease.mockImplementation(() => {
      callOrder.push("release");
    });

    const container = document.createElement("div");
    const surface = await mountVbiSurface(container, {
      kind: "chart",
      spec: { type: "bar", data: [{ values: [] }] } as unknown as Spec,
    });

    const png = await surface.exportPng();
    expect(typeof png).toBe("string");
    expect(png).toBe("data:image/png;base64,iVBORw0KGgo=");
    expect(callOrder).toEqual(["getDataURL-resolved", "release"]);

    surface.release();
    expect(mockRelease).toHaveBeenCalledTimes(2);
  });

  it("normalizes null or empty getDataURL() responses to undefined", async () => {
    mockGetDataURL.mockResolvedValueOnce(null);

    const container = document.createElement("div");
    const surface = await mountVbiSurface(container, {
      kind: "chart",
      spec: { type: "bar", data: [{ values: [] }] } as unknown as Spec,
    });

    const png = await surface.exportPng();
    expect(png).toBeUndefined();
    expect(mockRelease).toHaveBeenCalledTimes(1);
    surface.release();
  });
});
