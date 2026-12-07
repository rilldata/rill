import { render } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";
import { parseDocument, type YAMLMap } from "yaml";
import { YAMLDimension, YAMLMeasure } from "./lib";
import MetricsTableRow from "./MetricsTableRow.svelte";

function yamlMap(yaml: string) {
  return parseDocument<YAMLMap<string, string>>(yaml).contents ?? undefined;
}

function expressionCell(item: YAMLDimension | YAMLMeasure) {
  const table = document.createElement("table");
  const tbody = document.createElement("tbody");
  table.appendChild(tbody);
  document.body.appendChild(table);
  const { container } = render(MetricsTableRow, {
    target: tbody,
    props: {
      item,
      i: 0,
      selected: false,
      tableWidth: 800,
      type: item instanceof YAMLMeasure ? "measures" : "dimensions",
      expressionWidth: 200,
    },
  });
  return container.querySelector('[aria-label="SQL expression"]')?.textContent;
}

describe("MetricsTableRow", () => {
  it("shows the expression or column of a field", () => {
    expect(
      expressionCell(
        new YAMLMeasure(yamlMap("name: revenue\nexpression: SUM(amount)")),
      ),
    ).toBe("SUM(amount)");
    expect(expressionCell(new YAMLDimension(yamlMap("column: region")))).toBe(
      "region",
    );
  });

  // A derived metrics view's entries override a parent field's presentation and have no expression.
  it("leaves the expression empty for a field without one", () => {
    expect(
      expressionCell(
        new YAMLMeasure(yamlMap("name: revenue\ndisplay_name: Net revenue")),
      ),
    ).toBe("");
    expect(
      expressionCell(
        new YAMLDimension(yamlMap("name: region\ndisplay_name: Territory")),
      ),
    ).toBe("");
  });
});
