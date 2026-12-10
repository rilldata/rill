import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";
import Resizer from "./Resizer.svelte";

// Renders a handle on the left edge of a 500px panel that can be 240–1080px wide,
// and records every size it reports.
function renderResizer(props: Record<string, unknown> = {}) {
  const reported: number[] = [];
  render(Resizer, {
    props: {
      dimension: 500,
      min: 240,
      max: 1080,
      basis: 500,
      direction: "EW",
      side: "left",
      label: "Resize panel",
      onUpdate: (dimension: number) => reported.push(dimension),
      ...props,
    },
  });
  return reported;
}

describe("Resizer", () => {
  it("is a labelled splitter that exposes its size and limits", () => {
    renderResizer();

    const handle = screen.getByRole("separator", { name: "Resize panel" });
    expect(handle.getAttribute("aria-orientation")).toBe("vertical");
    expect(handle.getAttribute("aria-valuenow")).toBe("500");
    expect(handle.getAttribute("aria-valuemin")).toBe("240");
    expect(handle.getAttribute("aria-valuemax")).toBe("1080");
  });

  it("grows a panel with the arrow that points away from it", async () => {
    const reported = renderResizer();
    const handle = screen.getByRole("separator");

    await fireEvent.keyDown(handle, { key: "ArrowLeft" });
    await fireEvent.keyDown(handle, { key: "ArrowRight" });
    await fireEvent.keyDown(handle, { key: "ArrowRight" });

    expect(reported).toEqual([516, 500, 484]);
    expect(handle.getAttribute("aria-valuenow")).toBe("484");
  });

  it("reverses the arrows for a handle on the right edge", async () => {
    const reported = renderResizer({ side: "right" });

    await fireEvent.keyDown(screen.getByRole("separator"), {
      key: "ArrowRight",
    });

    expect(reported).toEqual([516]);
  });

  it("uses the up and down arrows for a horizontal handle", async () => {
    const reported = renderResizer({ direction: "NS", side: "top" });
    const handle = screen.getByRole("separator");

    await fireEvent.keyDown(handle, { key: "ArrowUp" });
    await fireEvent.keyDown(handle, { key: "ArrowLeft" });

    expect(handle.getAttribute("aria-orientation")).toBe("horizontal");
    expect(reported).toEqual([516]);
  });

  it("jumps to the limits with Home and End and does not pass them", async () => {
    const reported = renderResizer();
    const handle = screen.getByRole("separator");

    await fireEvent.keyDown(handle, { key: "End" });
    await fireEvent.keyDown(handle, { key: "ArrowLeft" });
    await fireEvent.keyDown(handle, { key: "Home" });
    await fireEvent.keyDown(handle, { key: "ArrowRight" });

    expect(reported).toEqual([1080, 240]);
  });

  it("reports nothing when pushed past a limit", async () => {
    // Held at its maximum, like a chat whose saved width is wider than the room it has.
    const reported = renderResizer({ dimension: 1080 });
    const handle = screen.getByRole("separator");

    await fireEvent.keyDown(handle, { key: "ArrowLeft" });
    await fireEvent.keyDown(handle, { key: "End" });
    await fireEvent.mouseDown(handle, { clientX: 900 });
    await fireEvent.mouseMove(window, { clientX: 700 });
    await fireEvent.mouseUp(window);

    expect(reported).toEqual([]);
  });

  it("keeps the keys it uses from the page's own shortcuts", async () => {
    // Pages listen for keys on the window: the Explore time chart pans its time range on Left and Right.
    const pageKeys: string[] = [];
    const onWindowKeydown = (e: KeyboardEvent) => pageKeys.push(e.key);
    window.addEventListener("keydown", onWindowKeydown);
    try {
      const reported = renderResizer();
      const handle = screen.getByRole("separator");

      for (const key of ["ArrowLeft", "ArrowRight", "Home", "End", "e"]) {
        await fireEvent.keyDown(handle, { key });
      }

      expect(reported).toEqual([516, 500, 240, 1080]);
      expect(pageKeys).toEqual(["e"]);
    } finally {
      window.removeEventListener("keydown", onWindowKeydown);
    }
  });

  it("stays a plain mouse-only button without a label", async () => {
    const reported = renderResizer({ label: undefined });

    const handle = screen.getByRole("button");
    await fireEvent.keyDown(handle, { key: "ArrowLeft" });
    await fireEvent.keyDown(handle, { key: "End" });

    expect(screen.queryByRole("separator")).toBeNull();
    expect(handle.hasAttribute("aria-valuenow")).toBe(false);
    expect(reported).toEqual([]);
  });

  it("stops a drag at the maximum", async () => {
    const reported = renderResizer();
    const handle = screen.getByRole("separator");

    // Dragging a left-edge handle 700px to the left asks for 1200px.
    await fireEvent.mouseDown(handle, { clientX: 900 });
    await fireEvent.mouseMove(window, { clientX: 200 });
    await fireEvent.mouseUp(window);

    expect(reported.at(-1)).toBe(1080);
    expect(handle.getAttribute("aria-valuenow")).toBe("1080");
  });
});
