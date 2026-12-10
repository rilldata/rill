import { describe, expect, it } from "vitest";
import { clampSidebarWidth, getMaxSidebarWidth } from "./sidebar-store";

describe("getMaxSidebarWidth", () => {
  it("is three quarters of the available width", () => {
    expect(getMaxSidebarWidth(1280)).toBe(960);
    expect(getMaxSidebarWidth(1440)).toBe(1080);
    expect(getMaxSidebarWidth(1920)).toBe(1440);
  });

  it("never drops below 600px where room is tight", () => {
    expect(getMaxSidebarWidth(799)).toBe(600);
    expect(getMaxSidebarWidth(390)).toBe(600);
  });
});

describe("clampSidebarWidth", () => {
  it("keeps a width beyond 600px when there is room for it", () => {
    expect(clampSidebarWidth(900, 1440)).toBe(900);
  });

  it("limits a width that was chosen with more room", () => {
    expect(clampSidebarWidth(1400, 1440)).toBe(1080);
    expect(clampSidebarWidth(1400, 700)).toBe(600);
  });

  it("does not go below the minimum", () => {
    expect(clampSidebarWidth(100, 1440)).toBe(240);
  });
});
