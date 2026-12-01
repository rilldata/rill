import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ControlInput from "./ControlInput.svelte";
import type { AppliedControl } from "./controls";

afterEach(cleanup);
beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

// A control labelled "Pick", so its menu or button group is found by that name.
function control(
  spec: AppliedControl["control"],
  values: string[] | null,
  shownValues?: string[],
): AppliedControl {
  return {
    control: { label: "Pick", ...spec },
    values,
    shownValues,
    level: "item",
    scope: ["widget"],
    path: ["rows", 0, "items", 0],
    urlKey: `c.widget.${spec.name}`,
    targetKey: `${spec.kind}:${spec.target ?? ""}`,
  };
}
function show(value: AppliedControl, inherited?: string) {
  const onChange = vi.fn();
  const view = render(ControlInput, {
    control: value,
    fieldLabel: (name: string) => name,
    inherited,
    onChange,
  });
  return { onChange, view };
}
async function open() {
  await fireEvent.keyDown(screen.getByRole("button", { name: "Pick" }), {
    key: "Enter",
  });
}
const pressed = () =>
  screen
    .getAllByRole("button")
    .filter((button) => button.getAttribute("aria-pressed") === "true")
    .map((button) => button.textContent?.trim());

describe("field pickers", () => {
  // A KPI grid's measures, which viewers pick from three and which shows two of them by itself.
  const kpis = (values: string[] | null) =>
    control(
      {
        name: "measures",
        kind: "property",
        target: "measures",
        multiple: true,
        options: ["spend", "clicks", "impressions"],
      },
      values,
      ["spend", "clicks"],
    );
  // A chart's measure, one of a few (buttons) or of many (a menu).
  const measure = (values: string[] | null, options: string[]) =>
    control(
      { name: "y_field", kind: "property", target: "y.field", options },
      values,
      ["spend"],
    );

  it("starts from the fields the widget shows", async () => {
    const { onChange } = show(kpis(null));
    expect(screen.getByRole("button", { name: "Pick" })).toHaveTextContent(
      "spend +1 other",
    );
    await open();
    const checked = screen
      .getAllByRole("menuitemcheckbox")
      .map((item) => item.getAttribute("aria-checked"));
    expect(checked).toEqual(["true", "true", "false"]);
    // On its default there is nothing to reset.
    expect(screen.queryByRole("menuitem", { name: "Reset to default" })).toBe(
      null,
    );
    await fireEvent.click(
      screen.getByRole("menuitemcheckbox", { name: "impressions" }),
    );
    expect(onChange).toHaveBeenLastCalledWith([
      "spend",
      "clicks",
      "impressions",
    ]);
  });

  it("keeps one field, and goes back to the default with the widget's own fields or a reset", async () => {
    const one = show(kpis(["spend"]));
    await open();
    const spend = screen.getByRole("menuitemcheckbox", { name: "spend" });
    expect(spend).toHaveAttribute("aria-disabled", "true");
    await fireEvent.click(spend);
    expect(one.onChange).not.toHaveBeenCalled();
    one.view.unmount();

    const own = show(kpis(["spend"]));
    await open();
    await fireEvent.click(
      screen.getByRole("menuitemcheckbox", { name: "clicks" }),
    );
    expect(own.onChange).toHaveBeenLastCalledWith(null);
    own.view.unmount();

    const { onChange } = show(kpis(["impressions"]));
    await open();
    await fireEvent.click(
      screen.getByRole("menuitem", { name: "Reset to default" }),
    );
    expect(onChange).toHaveBeenLastCalledWith(null);
  });

  it("goes back to the default when the field the widget shows is picked again", async () => {
    const options = ["spend", "clicks"];
    // Another field is a value of its own; the widget's own field is the default, with no value.
    const first = show(measure(null, options));
    expect(pressed()).toEqual(["spend"]);
    await fireEvent.click(screen.getByRole("button", { name: "clicks" }));
    expect(first.onChange).toHaveBeenCalledWith(["clicks"]);
    first.view.unmount();

    const { onChange } = show(measure(["clicks"], options));
    await fireEvent.click(screen.getByRole("button", { name: "spend" }));
    expect(onChange).toHaveBeenCalledWith(null);
  });

  it("shows more than four fields as a menu, where picking the selected field keeps it", async () => {
    const { onChange } = show(
      measure(["clicks"], ["spend", "clicks", "impressions", "wins", "bids"]),
    );
    await open();
    await fireEvent.click(
      await screen.findByRole("menuitemcheckbox", { name: "clicks" }),
    );
    expect(onChange).toHaveBeenLastCalledWith(["clicks"]);
  });
});

describe("time controls", () => {
  const range = (values: string[] | null, extra = {}) =>
    control(
      {
        name: "time_range",
        kind: "time_range",
        options: ["PT24H", "P7D", "P14D", "P4W", "P3M"],
        ...extra,
      },
      values,
    );
  const few = { options: ["P7D", "P14D"] };

  it("offers going back to the inherited range as an option of the menu, not a reset", async () => {
    const { onChange } = show(range(["P7D"]));
    expect(screen.getByRole("button", { name: "Pick" })).toHaveTextContent(
      "Last 7 Days",
    );
    await open();
    const inherit = await screen.findByRole("menuitemcheckbox", {
      name: "Inherit from canvas",
    });
    expect(inherit).toHaveAttribute("aria-checked", "false");
    await fireEvent.click(inherit);
    expect(onChange).toHaveBeenLastCalledWith(null);
  });

  it("has no inherited option with a default of its own", async () => {
    show(range(["P14D"], { default: ["P7D"] }));
    await open();
    await screen.findByRole("menuitemcheckbox", { name: "Last 7 Days" });
    expect(
      screen.queryByRole("menuitemcheckbox", { name: "Inherit from canvas" }),
    ).toBeNull();
  });

  it("shows the range its widgets inherit as selected while it isn't set, if it offers that range", async () => {
    const buttons = show(range(null, few), "P14D");
    expect(pressed()).toEqual(["Last 14 Days"]);
    buttons.view.unmount();

    const menu = show(range(null), "P14D");
    expect(screen.getByRole("button", { name: "Pick" })).toHaveTextContent(
      "Last 14 Days",
    );
    await open();
    expect(
      await screen.findByRole("menuitemcheckbox", {
        name: "Inherit from canvas",
      }),
    ).toHaveAttribute("aria-checked", "true");
    menu.view.unmount();

    // A range it doesn't offer has no option to show as selected.
    const other = show(range(null, few), "P3M");
    expect(pressed()).toEqual([]);
    other.view.unmount();
    show(range(null), "P6M");
    expect(screen.getByRole("button", { name: "Pick" })).toHaveTextContent(
      "Inherit from canvas",
    );
  });

  it("goes back to the inherited range when the picked button is pressed again", async () => {
    const { onChange } = show(range(["P7D"], few), "P14D");
    expect(pressed()).toEqual(["Last 7 Days"]);
    await fireEvent.click(screen.getByRole("button", { name: "Last 7 Days" }));
    expect(onChange).toHaveBeenLastCalledWith(null);
    await fireEvent.click(screen.getByRole("button", { name: "Last 14 Days" }));
    expect(onChange).toHaveBeenLastCalledWith(["P14D"]);
  });
});
