import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";
import TranslatableInputHarness from "./__fixtures__/TranslatableInputHarness.svelte";

describe("TranslatableInput", () => {
  it("edits the default value of a translation, keeping its key", async () => {
    render(TranslatableInputHarness, {
      value: `{{ t "avg_bid" "Avg Bid" }}`,
    });

    const input = screen.getByDisplayValue("Avg Bid");
    expect(screen.getByText("avg_bid")).toBeTruthy();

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

  it("previews templates that combine translations with other text", () => {
    render(TranslatableInputHarness, {
      value: `{{ t "rev" "Revenue" }} (USD)`,
    });

    const input = screen.getByDisplayValue("Revenue (USD)");
    expect((input as HTMLInputElement).disabled).toBe(true);
  });
});
