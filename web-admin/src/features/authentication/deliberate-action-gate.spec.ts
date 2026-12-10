// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createDeliberateActionGate } from "./deliberate-action-gate";

describe("createDeliberateActionGate", () => {
  let visibility: DocumentVisibilityState;

  beforeEach(() => {
    vi.useFakeTimers();
    visibility = "visible";
    vi.spyOn(document, "hasFocus").mockReturnValue(true);
    vi.spyOn(document, "visibilityState", "get").mockImplementation(
      () => visibility,
    );
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  function subscribe() {
    let ready = false;
    const unsubscribe = createDeliberateActionGate(500).subscribe((value) => {
      ready = value;
    });
    return { ready: () => ready, unsubscribe };
  }

  function fire(type: string, target: EventTarget = window) {
    target.dispatchEvent(new Event(type));
  }

  it("ignores a click that lands right after the page appears", () => {
    const gate = subscribe();
    expect(gate.ready()).toBe(false);
    vi.advanceTimersByTime(100);
    fire("pointerdown");
    expect(gate.ready()).toBe(false);
    gate.unsubscribe();
  });

  it("enables once the user interacts with the page after the delay", () => {
    const gate = subscribe();
    vi.advanceTimersByTime(500);
    expect(gate.ready()).toBe(false);
    fire("pointermove");
    expect(gate.ready()).toBe(true);
    gate.unsubscribe();
  });

  it("disables again when the page loses focus or is hidden", () => {
    const gate = subscribe();
    vi.advanceTimersByTime(500);
    fire("keydown");
    expect(gate.ready()).toBe(true);

    // A popup closing on the first click of a double-click gives the page focus back,
    // and the second click follows right away.
    fire("blur");
    expect(gate.ready()).toBe(false);
    fire("focus");
    vi.advanceTimersByTime(100);
    fire("pointerdown");
    expect(gate.ready()).toBe(false);
    vi.advanceTimersByTime(400);
    fire("pointermove");
    expect(gate.ready()).toBe(true);

    visibility = "hidden";
    fire("visibilitychange", document);
    expect(gate.ready()).toBe(false);
    vi.advanceTimersByTime(1000);
    fire("pointermove");
    expect(gate.ready()).toBe(false);
    gate.unsubscribe();
  });

  it("stays disabled while another window has focus", () => {
    vi.spyOn(document, "hasFocus").mockReturnValue(false);
    const gate = subscribe();
    vi.advanceTimersByTime(1000);
    fire("pointermove");
    expect(gate.ready()).toBe(false);
    gate.unsubscribe();
  });
});
