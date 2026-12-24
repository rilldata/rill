import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";
import Resizer from "./Resizer.svelte";

// Renders a handle on the left edge of a panel that can be 240–1080px wide,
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
      onUpdate: (dimension: number) => reported.push(dimension),
      ...props,
    },
  });
  return reported;
}

describe("Resizer", () => {
  it("stops a drag at the maximum", async () => {
    const reported = renderResizer();
    const handle = screen.getByRole("button");

    // Dragging a left-edge handle 700px to the left asks for 1200px.
    await fireEvent.mouseDown(handle, { clientX: 900 });
    await fireEvent.mouseMove(window, { clientX: 200 });
    await fireEvent.mouseUp(window);

    expect(reported).toEqual([1080]);
    expect(handle.classList.contains("maxed")).toBe(true);
  });

  it("reports nothing when dragged past a limit", async () => {
    // Held at its maximum, like a chat whose saved width is wider than the room it has.
    const reported = renderResizer({ dimension: 1080 });
    const handle = screen.getByRole("button");

    await fireEvent.mouseDown(handle, { clientX: 900 });
    await fireEvent.mouseMove(window, { clientX: 700 });
    await fireEvent.mouseUp(window);

    expect(reported).toEqual([]);
  });
});
