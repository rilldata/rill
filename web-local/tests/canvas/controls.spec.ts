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
      - time: range
        options: [7D, 30D]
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

// A table, whose column chips carry settings per column.
const TABLE_CANVAS_YAML = `type: canvas
display_name: Controls canvas
rows:
  - items:
      - table:
          metrics_view: AdBids_metrics
          columns: [publisher, domain, total_records]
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

  test("leaves controls out, defaults included, when the flag is off", async ({
    page,
  }) => {
    // The container's filter has a default, which applies only while controls are on.
    await putProjectFile(
      page,
      CANVAS,
      CANVAS_YAML.replace(
        "- filter: domain\n        multiple: true",
        "- filter: domain\n        multiple: true\n        default: [msn.com]",
      ),
    );
    await waitForReconciliation(page);
    await gotoNavEntry(page, CANVAS);

    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page.getByRole("group", { name: "Metric" })).toHaveCount(0);
    await expect(page.getByRole("group", { name: "By" })).toHaveCount(0);
    // The title reads what the chart shows without the controls: its own measure and no filter.
    await expect(page.getByText("Showing Total records for All")).toBeVisible();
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
    // bar's chip, and its grain control the filter bar's grain picker, with the control's
    // grains and inheriting.
    const frame = page.locator(".container-frame");
    await expect(frame).toBeVisible();
    const grain = frame.getByRole("button", {
      name: "Select aggregation grain",
    });
    await grain.click();
    await expect(page.getByRole("menuitemcheckbox")).toHaveText([
      "Inherit from canvas",
      "day",
      "week",
      "month",
    ]);
    await page.getByRole("menuitemcheckbox", { name: "week" }).click();
    await expect(page).toHaveURL(/c\.story\.time_grain=week/);
    await expect(grain).toHaveText(/by week/);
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

    // The time range control is the filter bar's time picker, offering the control's ranges.
    await frame.getByRole("button", { name: "Select time range" }).click();
    await expect(page.getByRole("menuitem")).toHaveText([
      "Inherit from canvas",
      /Last 7 days/,
      /Last 30 days/,
    ]);
    await page.getByRole("menuitem", { name: /Last 30 days/ }).click();
    await expect(page).toHaveURL(/c\.story\.time_range=30D/);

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

  test("wraps controls that don't fit on a line, and keeps every one in view", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(
      page,
      CANVAS,
      CANVAS_YAML.replace("rows:", "max_width: 300\nrows:"),
    );
    await waitForReconciliation(page);
    // A link that sets a container control: the bar then also shows its reset link, which
    // used to make the bar fold and unfold until the canvas stopped updating.
    await page.goto(
      new URL("/canvas/controls_canvas?c.story.time_grain=month", page.url())
        .href,
    );

    // The chart's two controls need more than the canvas's width, and wrap.
    const metric = page.getByRole("group", { name: "Metric" });
    const by = page.getByRole("group", { name: "By" });
    await expect(metric).toBeInViewport();
    await expect(by).toBeInViewport();
    const [metricBox, byBox] = [
      await metric.boundingBox(),
      await by.boundingBox(),
    ];
    expect(byBox!.y).toBeGreaterThan(metricBox!.y);

    // The container's controls and reset link stay in view, and the canvas keeps working.
    const bar = page.locator(".level-controls");
    await expect(
      bar.getByRole("button", { name: "Select aggregation grain" }),
    ).toHaveText(/by month/);
    await expect(
      bar.getByRole("button", { name: "Reset controls" }),
    ).toBeInViewport({ ratio: 1 });
    await metric.getByRole("button", { name: "Sum of Bid Price" }).click();
    await expect(
      page.getByText("Sum of Bid Price per Publisher"),
    ).toBeVisible();
    await bar.getByRole("button", { name: "Reset controls" }).click();
    await expect(page).not.toHaveURL(/c\.story\./);
    await expect(bar.getByText("Changed from the default view")).toHaveCount(0);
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

  test("hands a field input to a viewer control from the field's menu, and back", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, EDIT_CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);

    // The measure's menu ends with "Let viewers pick…". Choosing it hands the input to a
    // control that starts on the field the input held, and opens the control.
    await page.getByText("Total records per Publisher").click();
    const inspector = page.getByRole("complementary", {
      name: "Inspector Panel",
    });
    await inspector.getByText("Total records", { exact: true }).click();
    await page.getByRole("menuitem", { name: /Let viewers pick/ }).click();
    // The chart gets a name, which addresses its controls.
    await expectProjectFile(page, CANVAS, [
      "name: bar_chart\n",
      "controls:\n              - property: y.field\n                options:\n                  - total_records\n",
    ]);
    await expect(
      page.getByText("Add a field for viewers to switch to."),
    ).toBeVisible();
    // The field is the control's now: the axis no longer takes a fixed field or more measures.
    const row = page.locator('[id="y.field-viewer-control"]');
    await expect(row).toContainText("Viewers pick");
    await expect(inspector.getByText("add measure")).toHaveCount(0);

    // Offer a second measure, label the control and start on the new measure.
    await page.locator('[id="y.field-viewer-control-add"]').click();
    await page
      .getByRole("menuitemcheckbox", { name: "Sum of Bid Price" })
      .click();
    await page.keyboard.press("Escape");
    await expectProjectFile(page, CANVAS, [
      "- total_records\n                  - bid_price_sum\n",
    ]);
    const label = page.locator('[id="y.field-viewer-control-label"]');
    await label.fill("Metric");
    await label.press("Enter");
    await expectProjectFile(page, CANVAS, ["label: Metric"]);
    await page
      .getByRole("radio", { name: "Start on Sum of Bid Price" })
      .click();
    await expectProjectFile(page, CANVAS, [
      "y:\n                field: bid_price_sum\n",
    ]);
    await page.keyboard.press("Escape");
    await expect(
      page.getByText("Sum of Bid Price per Publisher"),
    ).toBeVisible();

    // The control shows on the chart and works in the editor.
    const metric = page.getByRole("group", { name: "Metric" });
    await metric.getByRole("button", { name: "Total records" }).click();
    await expect(page.getByText("Total records per Publisher")).toBeVisible();
    await expect(page).toHaveURL(/c\.bar_chart\.y_field=total_records/);

    // Pressing the chart's control bar selects the chart, as pressing anywhere on it does.
    await page.locator(".header .chip").getByText("Container").click();
    await expect(page.getByLabel("Container name")).toBeVisible();
    await expect(row).toHaveCount(0);
    await page.locator(".control-label", { hasText: "Metric" }).click();
    await expect(row).toBeVisible();

    // Going back to a fixed field removes the control and keeps the field it started on.
    await row.click();
    await page
      .getByRole("button", { name: "Use a fixed field instead" })
      .click();
    await expectProjectFile(
      page,
      CANVAS,
      ["name: bar_chart", "y:\n                field: bid_price_sum\n"],
      ["controls:"],
    );
    await expect(metric).toHaveCount(0);
    await expect(
      inspector.getByText("Sum of Bid Price", { exact: true }),
    ).toBeVisible();
  });

  test("lets viewers pick a table's columns, with the columns kept on their chips", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, CANVAS, TABLE_CANVAS_YAML);
    await waitForReconciliation(page);
    await openCanvas(page);

    const table = page.locator("article.component-card");
    await table.getByText("Publisher", { exact: true }).click();
    const inspector = page.getByRole("complementary", {
      name: "Inspector Panel",
    });

    // The add menu of the columns ends with "Let viewers pick…".
    await inspector.getByRole("button", { name: /Add .* fields/ }).click();
    await page.getByRole("menuitem", { name: /Let viewers pick/ }).click();
    await expectProjectFile(page, CANVAS, [
      "controls:\n          - property: columns\n            options:\n              - publisher\n              - domain\n              - total_records\n            multiple: true\n",
    ]);
    // The chips stay and are the columns on offer, each with a toggle for showing at the start.
    await expect(
      inspector.locator('[id="columns-viewer-control"]'),
    ).toContainText("Viewers pick");
    const domain = inspector.getByRole("button", {
      name: "Show Domain at start",
    });
    await expect(domain).toHaveAttribute("aria-pressed", "true");

    // A column hidden at the start leaves the table's own columns, and stays on offer.
    await domain.click();
    await expectProjectFile(page, CANVAS, [
      "- total_records\n            multiple: true\n",
      "columns:\n            - publisher\n            - total_records\n",
    ]);
    await expect(domain).toHaveAttribute("aria-pressed", "false");
    await expect(table.getByText("Domain", { exact: true })).toHaveCount(0);

    // Viewers add it back from the table's control.
    await table.getByRole("button", { name: "columns" }).click();
    await page.getByRole("menuitemcheckbox", { name: "Domain" }).click();
    await page.keyboard.press("Escape");
    await expect(page).toHaveURL(/c\.table\.columns=/);
    await expect(table.getByText("Domain", { exact: true })).toBeVisible();

    // Going back to fixed columns keeps the ones that showed at the start.
    await inspector.locator('[id="columns-viewer-control"]').click();
    await page
      .getByRole("button", { name: "Use fixed fields instead" })
      .click();
    await expectProjectFile(
      page,
      CANVAS,
      ["columns:\n            - publisher\n            - total_records\n"],
      ["controls:"],
    );
    await expect(
      inspector.getByRole("button", { name: /at start/ }),
    ).toHaveCount(0);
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
