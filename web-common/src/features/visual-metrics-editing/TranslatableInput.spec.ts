import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";
import TranslatableInputHarness from "./__fixtures__/TranslatableInputHarness.svelte";

describe("TranslatableInput", () => {
  it("edits the default value of a translation, keeping its key", async () => {
    render(TranslatableInputHarness, {
      value: `{{ t "avg_bid" "Avg Bid" }}`,
    });

    const input = screen.getByDisplayValue("Avg Bid");
    expect(screen.getByPlaceholderText("avg_bid")).toBeTruthy();

    await fireEvent.input(input, { target: { value: "Average Bid" } });
    expect(screen.getByTestId("raw-value").textContent).toBe(
      `{{ t "avg_bid" "Average Bid" }}`,
    );
  });

  it("shows and edits the raw template when switched", async () => {
    render(TranslatableInputHarness, {
      value: `{{ t "avg_bid" "Avg Bid" }}`,
    });

    await fireEvent.click(screen.getByRole("switch"));
    const input = screen.getByDisplayValue(`{{ t "avg_bid" "Avg Bid" }}`);

    await fireEvent.input(input, { target: { value: `{{ t "bid" "Bid" }}` } });
    expect(screen.getByTestId("raw-value").textContent).toBe(
      `{{ t "bid" "Bid" }}`,
    );
  });

  it("only edits raw templates that combine translations with other text", async () => {
    render(TranslatableInputHarness, {
      value: `{{ t "rev" "Revenue" }} (USD)`,
    });

    const toggle = screen.getByRole("switch");
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect((toggle as HTMLButtonElement).disabled).toBe(true);

    const input = screen.getByDisplayValue(`{{ t "rev" "Revenue" }} (USD)`);
    await fireEvent.input(input, {
      target: { value: `{{ t "rev" "Revenue" }}` },
    });
    expect(screen.getByTestId("raw-value").textContent).toBe(
      `{{ t "rev" "Revenue" }}`,
    );
    // Stays raw rather than swapping the input mid-edit
    expect(screen.getByDisplayValue(`{{ t "rev" "Revenue" }}`)).toBe(input);
  });
});
