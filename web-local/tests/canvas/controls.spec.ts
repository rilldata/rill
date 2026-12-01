import { expect, type Page } from "@playwright/test";
import { test } from "../setup/base";
import { expectProjectFile, putProjectFile } from "../utils/canvasBlockHelpers";
import { waitForReconciliation } from "../utils/wait-for-reconciliation";
import { gotoNavEntry } from "../utils/waitHelpers";

const CANVAS = "/dashboards/controls_canvas.yaml";

// A KPI row outside the container, and a framed container that filters its chart by domain.
// The chart lets viewers pick its measure and its dimension, and says which measure and which
// domains in its description.
const CANVAS_YAML = `type: canvas
display_name: Controls canvas
rows:
  - items:
      - kpi_grid:
          metrics_view: AdBids_metrics
          measures:
            - total_records
        width: 12
    height: 128px
  - name: story
    frame: true
    controls:
      - filter: domain
        multiple: true
      - time: grain
        options: [day, week, month]
    rows:
      - items:
          - name: by_publisher
            controls:
              - property: y.field
                label: Metric
                options: [total_records, bid_price_sum]
              - property: x.field
                label: By
                options: [publisher, domain]
            bar_chart:
              metrics_view: AdBids_metrics
              description: "Showing {y_field} for {domain}"
              x:
                field: publisher
                type: nominal
                limit: 20
              y:
                field: total_records
                type: quantitative
            width: 12
        height: 320px
`;

// One chart in a container, without controls or a frame, for adding them in the editor.
const EDIT_CANVAS_YAML = `type: canvas
display_name: Controls canvas
rows:
  - name: story
    rows:
      - items:
          - bar_chart:
              metrics_view: AdBids_metrics
              x:
                field: publisher
                type: nominal
                limit: 20
              y:
                field: total_records
                type: quantitative
            width: 12
        height: 320px
`;

// Viewer controls are behind the canvas_controls flag.
const RILL_YAML = `compiler: rillv1
display_name: Controls e2e
features:
  chat: false
  canvas_controls: true
`;

// Opens the canvas in the editor with a full page load, so the flag just written to rill.yaml
// is in effect. A click on the nav entry can be lost while the app takes in the new rill.yaml.
async function openCanvas(page: Page) {
  await page.goto(new URL(`/files${CANVAS}`, page.url()).href);
}

test.describe("canvas viewer controls", () => {
  test.use({ project: "AdBids" });

  test("keeps controls on their defaults, without bars, when the flag is off", async ({
    page,
  }) => {
    await putProjectFile(page, CANVAS, CANVAS_YAML);
    await waitForReconciliation(page);
    await gotoNavEntry(page, CANVAS);

    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page.getByRole("group", { name: "Metric" })).toHaveCount(0);
    await expect(page.getByRole("group", { name: "By" })).toHaveCount(0);
  });

  test("lets viewers pick a widget's fields and filter a container, and keeps the choices in the URL", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);
    await page.getByRole("button", { name: "Preview" }).click();

    const metric = page.getByRole("group", { name: "Metric" });
    const by = page.getByRole("group", { name: "By" });
    const chart = page.locator("article.component-card", {
      has: page.getByRole("group", { name: "Metric" }),
    });
    const kpi = page.locator("article.component-card", {
      has: page.getByRole("button", { name: "total_records KPI data" }),
    });
    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page.getByText("Showing Total records for All")).toBeVisible();

    // The chart's own controls change its fields, and its description follows.
    await metric.getByRole("button", { name: "Sum of Bid Price" }).click();
    await expect(
      page.getByText("Sum of Bid Price per Publisher"),
    ).toBeVisible();
    await expect(
      page.getByText("Showing Sum of Bid Price for All"),
    ).toBeVisible();
    await expect(page).toHaveURL(/c\.by_publisher\.y_field=bid_price_sum/);
    await by.getByRole("button", { name: "Domain" }).click();
    await expect(page.getByText("Sum of Bid Price per Domain")).toBeVisible();
    await expect(page).toHaveURL(/c\.by_publisher\.x_field=domain/);

    // The container shows viewers a frame, with its controls on top. Its filter is the filter
    // bar's chip, and its time control is labelled.
    const frame = page.locator(".container-frame");
    await expect(frame).toBeVisible();
    await expect(
      frame.getByRole("group", { name: "Time grain" }),
    ).toBeVisible();
    const filter = frame
      .locator(".level-controls")
      .getByLabel("Open domain filter");
    await filter.click();
    await page.getByRole("menuitemcheckbox", { name: "msn.com" }).click();
    await page.keyboard.press("Escape");
    await expect(page).toHaveURL(/c\.story\.domain=domain\+IN\+/);
    await expect(
      page.getByText("Showing Sum of Bid Price for msn.com"),
    ).toBeVisible();
    await expect(
      frame.getByText("Changed from the default view"),
    ).toBeVisible();

    // The chip excludes values like the filter bar's does.
    await filter.click();
    await page.getByRole("switch", { name: "Include exclude toggle" }).click();
    await page.keyboard.press("Escape");
    await expect(page).toHaveURL(/c\.story\.domain=domain\+NIN\+/);
    await expect(
      page.getByText("Showing Sum of Bid Price for all except msn.com"),
    ).toBeVisible();

    // Pointing at the container's control marks the chart it changes, and not the KPI outside.
    await filter.hover();
    await expect(chart).toHaveClass(/control-highlight/);
    await expect(kpi).not.toHaveClass(/control-highlight/);
    await page.mouse.move(0, 0);
    await expect(chart).not.toHaveClass(/control-highlight/);

    // A link with control values restores them.
    await page.reload();
    await expect(page.getByText("Sum of Bid Price per Domain")).toBeVisible();
    await expect(filter).toHaveText(/msn\.com/);

    // The container's bar resets its own controls, and leaves the chart's.
    await page.getByRole("button", { name: "Reset controls" }).click();
    await expect(page).not.toHaveURL(/c\.story\./);
    await expect(page.getByText("Changed from the default view")).toHaveCount(
      0,
    );
    await expect(page.getByText("Sum of Bid Price per Domain")).toBeVisible();

    // The widget's own controls go back by picking their defaults.
    await by.getByRole("button", { name: "Publisher" }).click();
    await metric.getByRole("button", { name: "Total records" }).click();
    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page).not.toHaveURL(/c\./);
  });

  test("moves controls that don't fit on a line into a menu", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(
      page,
      CANVAS,
      CANVAS_YAML.replace("rows:", "max_width: 300\nrows:"),
    );
    await waitForReconciliation(page);
    await openCanvas(page);
    await page.getByRole("button", { name: "Preview" }).click();

    // The chart has two controls, which need more than the canvas's width.
    await expect(page.getByRole("group", { name: "Metric" })).toHaveCount(0);
    await page
      .locator("article.component-card")
      .getByRole("button", { name: "Adjust (2)" })
      .click();
    await page
      .getByRole("group", { name: "Metric" })
      .getByRole("button", { name: "Sum of Bid Price" })
      .click();
    await expect(page).toHaveURL(/c\.by_publisher\.y_field=bid_price_sum/);
    await page.keyboard.press("Escape");

    // The container's bar folds too, and keeps its reset link in view once a control changed.
    const bar = page.locator(".level-controls");
    await bar.getByRole("button", { name: "Adjust (2)" }).click();
    await page
      .getByRole("group", { name: "Time grain" })
      .getByRole("button", { name: "Month" })
      .click();
    await expect(page).toHaveURL(/c\.story\.time_grain=month/);
    await page.keyboard.press("Escape");
    await expect(
      bar.getByRole("button", { name: "Reset controls" }),
    ).toBeInViewport({ ratio: 1 });
  });

  test("a control that is set replaces the filter bar's filter on its dimension", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, CANVAS_YAML);
    await waitForReconciliation(page);

    // The filter bar is on one domain and the container's control on another. The chart in
    // the container shows the control's domain; both filters together would match nothing.
    const params = new URLSearchParams({
      "f.AdBids_metrics": "domain IN ('msn.com')",
      "c.story.domain": "domain IN ('sports.yahoo.com')",
    });
    await page.goto(
      new URL(`/canvas/controls_canvas?${params.toString()}`, page.url()).href,
    );
    const frame = page.locator(".container-frame");
    await expect(
      frame.getByText("Showing Total records for sports.yahoo.com"),
    ).toBeVisible();
    await expect(
      frame.getByRole("graphics-document").or(frame.locator("canvas")).first(),
    ).toBeVisible();
    await expect(frame.getByText(/No data to show/)).toHaveCount(0);
  });

  test("lets viewers choose a field from the field's input in the inspector", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, EDIT_CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);

    // Turn the chart's measure into a viewer control, under the measure's input.
    await page.getByText("Total records per Publisher").click();
    const toggle = page.locator('[id="y.field-viewer-control"][role="switch"]');
    await toggle.click();
    // The chart gets a name, which addresses its controls, and offers the measure it shows.
    await expectProjectFile(page, CANVAS, [
      "name: bar_chart\n",
      "controls:\n              - property: y.field\n                options:\n                  - total_records\n",
    ]);
    await expect(
      page.getByText("Add a field for viewers to switch to."),
    ).toBeVisible();

    // Offer a second measure; the control shows on the chart and works in the editor.
    const fieldControl = page.locator(".field-control", { has: toggle });
    await fieldControl
      .getByRole("button", { name: "Add measure fields" })
      .click();
    await page
      .getByRole("menuitemcheckbox", { name: "Sum of Bid Price" })
      .click();
    await page.keyboard.press("Escape");
    await expectProjectFile(page, CANVAS, [
      "- total_records\n                  - bid_price_sum\n",
    ]);
    const control = page.getByRole("group", { name: "y_field" });
    await control.getByRole("button", { name: "Sum of Bid Price" }).click();
    await expect(
      page.getByText("Sum of Bid Price per Publisher"),
    ).toBeVisible();

    // Label it.
    const label = page.locator('[id="y.field-viewer-control-label"]');
    await label.fill("Metric");
    await label.press("Enter");
    await expectProjectFile(page, CANVAS, ["label: Metric"]);
    // An edited control starts again from its default.
    const metric = page.getByRole("group", { name: "Metric" });
    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page).not.toHaveURL(/c\./);

    // Turning the switch off removes the control.
    await toggle.click();
    await expectProjectFile(page, CANVAS, ["name: bar_chart"], ["controls:"]);
    await expect(metric).toHaveCount(0);
  });

  test("saves the picked control values as the canvas's defaults", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);

    // The canvas holds its widgets in a container only, and still offers to save.
    await page
      .getByRole("group", { name: "Metric" })
      .getByRole("button", { name: "Sum of Bid Price" })
      .click();
    await page
      .locator(".level-controls")
      .getByLabel("Open domain filter")
      .click();
    await page.getByRole("menuitemcheckbox", { name: "msn.com" }).click();
    await page.keyboard.press("Escape");
    await expect(page).toHaveURL(/c\.story\.domain=domain\+IN\+/);
    await page.getByRole("button", { name: "Save as default" }).click();

    // A filter keeps its value as its default, and a field picker as the field the widget sets.
    await expectProjectFile(page, CANVAS, [
      "- filter: domain\n        multiple: true\n        default:\n          - msn.com\n",
      "y:\n                field: bid_price_sum\n",
    ]);
    // The view is the default now: nothing is left in the URL, and nothing reads as changed.
    await expect(page).not.toHaveURL(/c\./);
    await expect(page.getByText("Viewing default state")).toBeVisible();
    await expect(page.getByText("Changed from the default view")).toHaveCount(
      0,
    );
    await expect(
      page.getByText("Sum of Bid Price per Publisher"),
    ).toBeVisible();
  });

  test("adds filter and time controls to a widget and a container", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, EDIT_CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);
    const dialog = page.getByRole("dialog");

    // A widget's menu offers the widget and the container around it.
    const chart = page.locator("article").filter({
      hasText: "Total records per Publisher",
    });
    await chart.hover();
    await chart.getByRole("button", { name: "Component menu" }).click();
    await page.getByRole("menuitem", { name: "Add control" }).click();
    await expect(dialog.getByText("Applies to", { exact: true })).toBeVisible();
    await expect(dialog.getByText("This widget")).toBeVisible();
    // The form opens without an error, and offers filters and time controls only.
    await expect(dialog.getByRole("alert")).toHaveCount(0);
    await dialog.locator("#canvas-control-kind").click();
    await expect(page.getByRole("option")).toHaveText([
      "Filter",
      "Time range",
      "Time grain",
    ]);
    await page.keyboard.press("Escape");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toHaveCount(0);

    // The container's menu adds a control to the container. Its first control turns its frame on.
    await page.getByRole("button", { name: "Container options" }).click();
    await page.getByRole("menuitem", { name: "Add control" }).click();
    await expect(dialog.getByText("Applies to", { exact: true })).toHaveCount(
      0,
    );
    // A new time range control starts with a few ranges, not with every range there is.
    await dialog.locator("#canvas-control-kind").click();
    await page.getByRole("option", { name: "Time range" }).click();
    await expect(
      dialog
        .getByRole("group", { name: "Options" })
        .getByRole("checkbox", { checked: true }),
    ).toHaveCount(4);
    await dialog.locator("#canvas-control-kind").click();
    await page.getByRole("option", { name: "Filter" }).click();

    // The values a filter allows are picked from the dimension's values.
    await dialog.locator("#canvas-control-field").click();
    await page.getByRole("option", { name: "Domain", exact: true }).click();
    await dialog.locator("#canvas-control-values").click();
    await page.getByRole("menuitemcheckbox", { name: "msn.com" }).click();
    await page
      .getByRole("menuitemcheckbox", { name: "sports.yahoo.com" })
      .click();
    await page.keyboard.press("Escape");
    // The widgets the control applies to are listed, and one can be left out.
    await expect(
      dialog.getByText("Applies to 1 widget at this level"),
    ).toBeVisible();
    await dialog.getByRole("checkbox", { name: "bar_chart" }).click();
    await dialog.getByRole("button", { name: "Add control" }).click();
    await expectProjectFile(
      page,
      CANVAS,
      [
        "name: story\n    frame: true\n    controls:\n      - filter: domain\n        options:\n          - msn.com\n          - sports.yahoo.com\n",
        "- ignore_controls:\n              - domain\n",
      ],
      ["name: bar_chart"],
    );
    // The container's control bar shows in the editor, with the button for another control.
    const bar = page.locator(".level-controls");
    await expect(bar.getByLabel("Open domain filter")).toBeVisible();
    await expect(
      bar.getByRole("button", { name: "Add control" }),
    ).toBeVisible();

    // The container's inspector turns the frame off again.
    await page.getByText("Container", { exact: true }).click();
    await page.locator("button#canvas-container-frame").click();
    await expectProjectFile(page, CANVAS, ["- filter: domain"], ["frame:"]);

    // Ungrouping asks first, since the container's controls go with it. The chart then no
    // longer opts out of a control that is gone.
    await page.getByRole("button", { name: "Ungroup" }).click();
    const confirm = page.getByRole("alertdialog");
    await expect(confirm.getByText("Ungroup this container?")).toBeVisible();
    await confirm.getByRole("button", { name: "Ungroup" }).click();
    await expectProjectFile(
      page,
      CANVAS,
      ["bar_chart:"],
      ["controls:", "ignore_controls", "name: story"],
    );
    await expect(page.getByText("Total records per Publisher")).toBeVisible();
  });
});
