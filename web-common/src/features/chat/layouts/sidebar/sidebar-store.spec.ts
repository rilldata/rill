import { describe, expect, it } from "vitest";
import {
  SIDEBAR_DEFAULTS,
  clampSidebarWidth,
  getMaxSidebarWidth,
} from "./sidebar-store";

describe("getMaxSidebarWidth", () => {
  it("is three quarters of the available width on a large screen", () => {
    expect(getMaxSidebarWidth(1920)).toBe(1440);
    expect(getMaxSidebarWidth(2560)).toBe(1920);
  });

  it("leaves the page the room a Canvas needs", () => {
    // Three quarters would leave 320px and 360px on a laptop, less than a Canvas row's 420px.
    expect(getMaxSidebarWidth(1280)).toBe(828);
    expect(getMaxSidebarWidth(1440)).toBe(988);
    expect(getMaxSidebarWidth(700)).toBe(248);
  });

  it("keeps the chat's minimum, and no more, where both don't fit", () => {
    expect(getMaxSidebarWidth(650)).toBe(SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH);
    expect(getMaxSidebarWidth(390)).toBe(SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH);
  });

  it("never exceeds a width narrower than the chat's minimum", () => {
    expect(getMaxSidebarWidth(200)).toBe(200);
  });
});

describe("clampSidebarWidth", () => {
  it("shows a stored width beyond the old 600px limit when there is room", () => {
    expect(clampSidebarWidth(900, 1440)).toBe(900);
  });

  it("shrinks a wide stored width to fit a narrow frame", () => {
    // Chosen on a large screen, then shown in a narrow embed.
    expect(clampSidebarWidth(1080, 1920)).toBe(1080);
    expect(clampSidebarWidth(1080, 1440)).toBe(988);
    expect(clampSidebarWidth(1080, 390)).toBe(240);
  });

  it("shows the default width in full from a 952px row", () => {
    expect(clampSidebarWidth(SIDEBAR_DEFAULTS.SIDEBAR_WIDTH, 952)).toBe(500);
    expect(clampSidebarWidth(SIDEBAR_DEFAULTS.SIDEBAR_WIDTH, 900)).toBe(448);
  });

  it("does not go below the minimum, unless the row itself is narrower", () => {
    expect(clampSidebarWidth(100, 1440)).toBe(240);
    expect(clampSidebarWidth(500, 200)).toBe(200);
  });
});
