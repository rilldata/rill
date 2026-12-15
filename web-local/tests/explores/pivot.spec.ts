import { expect, type Locator, type Page } from "@playwright/test";
import { interactWithTimeRangeMenu } from "@rilldata/web-common/tests/utils/explore-interactions";
import { test } from "../setup/base";
import { clickMenuButton } from "../utils/commonHelpers";
import { ResourceWatcher } from "../utils/ResourceWatcher";
import { validateTableContents } from "../utils/tableHelpers";
import { waitForReconciliation } from "../utils/wait-for-reconciliation.ts";
import { gotoNavEntry } from "../utils/waitHelpers";

const pivotDashboard = `kind: metrics_view
display_name: Ad Bids
table: AdBids
timeseries: timestamp
dimensions:
  - display_name: Publisher
    column: publisher
    description: ""
  - display_name: Domain
    column: domain
    description: ""
measures:
  - name: total_records
    display_name: Total records
    expression: COUNT(*)
    description: ""
    format_preset: humanize
    valid_percent_of_total: true
  - name: bid_price
    display_name: Sum of Bid Price
    expression: SUM(bid_price)
    description: ""
    format_preset: humanize
    valid_percent_of_total: true
available_time_zones:
  - America/Los_Angeles
  - America/Chicago
  - America/New_York
  - Europe/London
  - Europe/Paris
  - Asia/Jerusalem
  - Europe/Moscow
  - Asia/Kolkata
  - Asia/Shanghai
  - Asia/Tokyo
  - Australia/Sydney
available_time_ranges:
  - PT6H
  - PT24H
  - P7D
  - P14D
  - P4W
  - P3M
  - P12M
  - rill-TD
  - rill-WTD
  - rill-MTD
  - rill-QTD
  - rill-YTD
  - rill-PDC
  - rill-PWC
  - rill-PMC
  - rill-PQC
  - rill-PYC
`;

const expectedOneMeasureOneDim = [
  [], // dummy row added for virtualization
  ["Total", "100.0k"],
  ["null", "32.9k"],
  ["Facebook", "19.3k"],
  ["Google", "18.8k"],
  ["Yahoo", "18.6k"],
  ["Microsoft", "10.4k"],
  [], // dummy row added for virtualization
];

// With the totals row pinned to the bottom it leaves the body for the footer.
const expectedOneMeasureOneDimTotalsAtBottom = [
  [], // dummy row added for virtualization
  ["null", "32.9k"],
  ["Facebook", "19.3k"],
  ["Google", "18.8k"],
  ["Yahoo", "18.6k"],
  ["Microsoft", "10.4k"],
  [], // dummy row added for virtualization
];

const expectedTwoMeasureRowDimColDim = [
  [],
  [
    "Total",
    "100.0k",
    "300.6k",
    "15.6k",
    "48.8k",
    "15.5k",
    "48.5k",
    "15.1k",
    "46.8k",
    "14.9k",
    "45.7k",
    "13.1k",
    "37.1k",
    "12.9k",
    "37.0k",
    "12.9k",
    "36.7k",
  ],
  [
    "null",
    "32.9k",
    "98.8k",
    "5.1k",
    "15.9k",
    "5.1k",
    "16.0k",
    "5.0k",
    "15.5k",
    "4.9k",
    "15.1k",
    "4.3k",
    "12.1k",
    "4.3k",
    "12.1k",
    "4.2k",
    "12.1k",
  ],
  [
    "Facebook",
    "19.3k",
    "57.8k",
    "10.5k",
    "32.9k",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "8.8k",
    "25.0k",
    "-",
    "-",
    "-",
    "-",
  ],
  [
    "Google",
    "18.8k",
    "56.0k",
    "-",
    "-",
    "-",
    "-",
    "10.1k",
    "31.3k",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "8.6k",
    "24.7k",
  ],
  [
    "Yahoo",
    "18.6k",
    "55.5k",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "10.0k",
    "30.6k",
    "-",
    "-",
    "8.6k",
    "24.9k",
    "-",
    "-",
  ],
  [
    "Microsoft",
    "10.4k",
    "32.5k",
    "-",
    "-",
    "10.4k",
    "32.5k",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
  ],
  [],
];

const expectExpandedTable = [
  [],
  [
    "Total",
    "100.0k",
    "15.6k",
    "15.5k",
    "15.1k",
    "14.9k",
    "13.1k",
    "12.9k",
    "12.9k",
  ],
  ["Jan 2022", "34.9k", "2.5k", "2.5k", "2.5k", "2.5k", "8.4k", "8.3k", "8.2k"],
  ["null", "11.4k", "804", "802", "835", "827", "2.8k", "2.7k", "2.7k"],
  ["Facebook", "7.4k", "1.7k", "-", "-", "-", "5.7k", "-", "-"],
  ["Yahoo", "7.2k", "-", "-", "-", "1.7k", "-", "5.6k", "-"],
  ["Google", "7.2k", "-", "-", "1.7k", "-", "-", "-", "5.5k"],
  ["Microsoft", "1.7k", "-", "1.7k", "-", "-", "-", "-", "-"],
  [
    "Feb 2022",
    "31.7k",
    "2.4k",
    "2.3k",
    "10.2k",
    "10.0k",
    "2.3k",
    "2.3k",
    "2.2k",
  ],
  [
    "Mar 2022",
    "33.4k",
    "10.8k",
    "10.7k",
    "2.4k",
    "2.3k",
    "2.3k",
    "2.3k",
    "2.4k",
  ],
  [],
];

const expectedOneMeasureColDim = [
  [],
  ["15.6k", "15.5k", "15.1k", "14.9k", "13.1k", "12.9k", "12.9k"],
  [],
];

const expectedTimeComparison = [
  [],
  [
    "Total",
    "26.7k",
    "-4.7k",
    "-15%",
    "7.6k",
    "-167",
    "-2%",
    "7.8k",
    "-67",
    "-1%",
    "7.8k",
    "-153",
    "-2%",
    "3.4k",
    "-4.3k",
    "-56%",
  ],
  [
    "null",
    "8.9k",
    "-1.4k",
    "-14%",
    "2.5k",
    "-138",
    "-5%",
    "2.6k",
    "18",
    "1%",
    "2.6k",
    "13",
    "1%",
    "1.1k",
    "-1.3k",
    "-54%",
  ],
  [
    "Facebook",
    "7.0k",
    "2.8k",
    "67%",
    "2.0k",
    "1.3k",
    "175%",
    "2.1k",
    "1.3k",
    "168%",
    "2.0k",
    "1.2k",
    "159%",
    "889",
    "-1.0k",
    "-54%",
  ],
  [
    "Microsoft",
    "5.7k",
    "3.1k",
    "116%",
    "1.7k",
    "1.3k",
    "364%",
    "1.7k",
    "1.3k",
    "359%",
    "1.7k",
    "1.3k",
    "330%",
    "724",
    "-815",
    "-53%",
  ],
  [
    "Google",
    "2.6k",
    "-4.6k",
    "-65%",
    "716",
    "-1.3k",
    "-65%",
    "741",
    "-1.3k",
    "-64%",
    "733",
    "-1.4k",
    "-66%",
    "365",
    "-582",
    "-62%",
  ],
  [
    "Yahoo",
    "2.5k",
    "-4.5k",
    "-65%",
    "721",
    "-1.3k",
    "-64%",
    "699",
    "-1.4k",
    "-66%",
    "759",
    "-1.3k",
    "-63%",
    "324",
    "-585",
    "-64%",
  ],
  [],
];

const expectSortedDeltaCol = [
  [],
  [
    "Total",
    "1.1k",
    "-5",
    "~0%",
    "375",
    "11",
    "3%",
    "342",
    "-19",
    "-5%",
    "89",
    "12",
    "16%",
    "85",
    "3",
    "4%",
    "84",
    "9",
    "12%",
    "80",
    "4",
    "5%",
    "67",
    "-25",
    "-27%",
  ],
  [
    "null",
    "383",
    "2",
    "1%",
    "138",
    "12",
    "10%",
    "119",
    "1",
    "1%",
    "26",
    "-3",
    "-10%",
    "25",
    "0",
    "0%",
    "24",
    "3",
    "14%",
    "24",
    "2",
    "9%",
    "27",
    "-13",
    "-33%",
  ],
  [
    "Microsoft",
    "237",
    "-1",
    "~0%",
    "237",
    "-1",
    "~0%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
  ],
  [
    "Facebook",
    "283",
    "-14",
    "-5%",
    "-",
    "-",
    "-",
    "223",
    "-20",
    "-8%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "60",
    "6",
    "11%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
  ],
  [
    "Yahoo",
    "103",
    "3",
    "3%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "63",
    "15",
    "31%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "40",
    "-12",
    "-23%",
  ],
  [
    "Google",
    "116",
    "5",
    "5%",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "-",
    "60",
    "3",
    "5%",
    "-",
    "-",
    "-",
    "56",
    "2",
    "4%",
    "-",
    "-",
    "-",
  ],
  [],
];

const expectedFlatTable = [
  [],
  ["Total", "", "100.0k", "300.6k"],
  ["facebook.com", "Facebook", "10.5k", "32.9k"],
  ["msn.com", "Microsoft", "10.4k", "32.5k"],
  ["google.com", "Google", "10.1k", "31.3k"],
  ["news.yahoo.com", "Yahoo", "10.0k", "30.6k"],
  ["instagram.com", "Facebook", "8.8k", "25.0k"],
  ["news.google.com", "Google", "8.6k", "24.7k"],
  ["sports.yahoo.com", "Yahoo", "8.6k", "24.9k"],
  ["msn.com", "null", "5.1k", "16.0k"],
  ["facebook.com", "null", "5.1k", "15.9k"],
  ["google.com", "null", "5.0k", "15.5k"],
  ["news.yahoo.com", "null", "4.9k", "15.1k"],
  ["instagram.com", "null", "4.3k", "12.1k"],
  ["sports.yahoo.com", "null", "4.3k", "12.1k"],
  ["news.google.com", "null", "4.2k", "12.1k"],
  [],
];

async function dragPivotChip(
  page: Page,
  chip: Locator,
  targetZone: Locator,
): Promise<void> {
  await chip.waitFor({ state: "visible" });
  await targetZone.waitFor({ state: "visible" });

  const chipBox = await chip.boundingBox();
  const zoneBox = await targetZone.boundingBox();

  if (!chipBox || !zoneBox) {
    throw new Error("Missing bounding box for drag operation");
  }

  const startX = chipBox.x + chipBox.width / 2;
  const startY = chipBox.y + chipBox.height / 2;
  const endX = zoneBox.x + zoneBox.width / 2;
  const endY = zoneBox.y + zoneBox.height / 2;

  await page.mouse.move(startX, startY);
  await page.mouse.down();
  await page.mouse.move(endX, endY, { steps: 10 });
  await page.mouse.up();
}

test.describe("pivot run through", () => {
  test.use({ project: "AdBids" });

  test("pivot run through", async ({ page }) => {
    test.setTimeout(45_000); // Note: we should make this test smaller!

    const watcher = new ResourceWatcher(page);

    await gotoNavEntry(page, "/metrics/AdBids_metrics.yaml");
    await page.getByRole("button", { name: "switch to code editor" }).click();

    // update the code editor with the new spec
    await watcher.updateAndWaitForDashboard(pivotDashboard);
    await gotoNavEntry(page, "/dashboards/AdBids_metrics_explore.yaml");
    const previewButton = page.getByRole("button", { name: "Preview" });
    await previewButton.click();

    const pivotButton = page.getByRole("link", {
      name: "Pivot",
      exact: true,
    });

    await pivotButton.click();

    const rowZone = page.locator(".dnd-zone.horizontal").nth(0);
    const columnZone = page.locator(".dnd-zone.horizontal").nth(1);

    // measures buttons
    const totalRecords = page.getByLabel("Total records pivot chip", {
      exact: true,
    });

    // dimensions buttons
    const publisher = page.getByLabel("Publisher pivot chip", { exact: true });
    const domain = page.getByLabel("Domain pivot chip", { exact: true });

    // single measure
    await dragPivotChip(page, totalRecords, columnZone);
    await expect(
      page.locator("td").filter({ hasText: "100.0k" }),
    ).toBeVisible();

    // one measure and one dimension
    await dragPivotChip(page, publisher, rowZone);
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedOneMeasureOneDim);

    // Turn the totals row off, then back on at the bottom in one step:
    // it moves into a sticky footer and the URL records the position.
    // Then move it back to the top.
    const setTotalRow = async (position: string) => {
      await page.getByRole("button", { name: /^Totals/ }).click();
      await page
        .getByRole("group", { name: "Total row" })
        .getByRole("menuitemradio", { name: position })
        .click();
      await page.keyboard.press("Escape");
    };
    await setTotalRow("Off");
    await setTotalRow("Bottom");
    await expect(page.locator("table > tfoot > tr > td").first()).toHaveText(
      "Total",
    );
    await validateTableContents(
      page,
      "table",
      expectedOneMeasureOneDimTotalsAtBottom,
    );
    expect(page.url()).toContain("totals_row_position=bottom");
    await setTotalRow("Top");
    await expect(page.locator("table > tfoot")).toHaveCount(0);
    await validateTableContents(page, "table", expectedOneMeasureOneDim);
    expect(page.url()).not.toContain("totals_row_position");

    // add column dimension; the domain columns overflow the container
    await dragPivotChip(page, domain, columnZone);
    await expect(page.locator(".status.running")).toHaveCount(0);

    // Fit shrinks every column once so no horizontal scroll remains
    const tableWrapper = page.locator(".table-wrapper");
    const horizontalOverflow = () =>
      tableWrapper.evaluate((el) => el.scrollWidth - el.clientWidth);
    await expect.poll(horizontalOverflow).toBeGreaterThan(0);
    await page.getByRole("button", { name: "Fit", exact: true }).click();
    await expect.poll(horizontalOverflow).toBeLessThanOrEqual(0);

    // add second measure using menu
    const addColumnField = page
      .getByRole("button", { name: "Add filter button" })
      .nth(2);
    await addColumnField.click();
    await clickMenuButton(page, "Sum of Bid Price");
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedTwoMeasureRowDimColDim);

    // Flatten the table
    await page.getByRole("button", { name: "Flat", exact: true }).click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedFlatTable);

    // Nest the table
    await page.getByRole("button", { name: "Pivot", exact: true }).click();
    await expect(page.locator(".status.running")).toHaveCount(0);

    // Remove the row dimension and second measure
    await page.getByRole("button", { name: "Remove" }).nth(3).click();
    await page.getByRole("button", { name: "Remove" }).nth(0).click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedOneMeasureColDim);

    const timeMonth = page.getByLabel("Time pivot chip", { exact: true });
    await dragPivotChip(page, timeMonth, rowZone);

    const addRowField = page
      .getByRole("button", { name: "Add filter button" })
      .nth(1);
    await addRowField.click();
    await clickMenuButton(page, "Publisher");

    const expandButton = page.locator("td").filter({ hasText: "Jan" });

    await expandButton.click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectExpandedTable);

    // Remove the time dimension and column dimension and measure
    await page.getByRole("button", { name: "Remove" }).nth(3).click();
    await page.getByRole("button", { name: "Remove" }).nth(2).click();
    await page.getByRole("button", { name: "Remove" }).nth(0).click();

    // Change the time range
    await interactWithTimeRangeMenu(page, async () => {
      await page.getByRole("menuitem", { name: "Last 4 weeks" }).click();
    });

    // Wait for the new time range to apply before dragging chips. The running
    // status can flip too quickly to observe reliably, so assert the applied
    // range instead.
    await expect(page.getByLabel("Select time range")).toContainText(
      "Last 4 Weeks",
    );

    // add measure and time week to column
    await dragPivotChip(page, totalRecords, columnZone);

    await expect(page.locator(".status.running")).toHaveCount(0);

    const timeWeek = page.getByLabel("Time pivot chip", { exact: true });
    await dragPivotChip(page, timeWeek, columnZone);

    // enable time comparison
    await page.getByLabel("Toggle time comparison").click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedTimeComparison);

    await addColumnField.click();
    await clickMenuButton(page, "Domain");

    // sort the delta column for the first dimension value column
    const firstColumnDeltaButton = page.locator(
      "tr:nth-child(3) > th:nth-child(6) > .header-cell",
    );
    await firstColumnDeltaButton.click();
    await interactWithTimeRangeMenu(page, async () => {
      await page.getByRole("menuitem", { name: "Last 24 hours" }).click();
    });
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectSortedDeltaCol, 4);
  });
});

test.describe("pivot sorted by a time column", () => {
  test.use({ project: "AdBids" });

  // The rows follow the January column while the Total column keeps each
  // publisher's total over the full time range.
  test("keeps each row's total", async ({ page }) => {
    const currentUrl = new URL(page.url());
    const baseUrl = `${currentUrl.protocol}//${currentUrl.host}`;
    await waitForReconciliation(page);

    await page.goto(
      `${baseUrl}/explore/AdBids_metrics_explore?view=pivot&tr=inf&rows=publisher&cols=time.month,total_records&table_mode=nest&sort_by=c0v0m0&sort_dir=DESC`,
    );

    // The Total column shows the January values until the row totals arrive,
    // so wait for the totals.
    await expect(
      page.locator("table > tbody > tr > td:nth-child(2)"),
    ).toHaveText(["100.0k", "32.9k", "19.3k", "18.6k", "18.8k", "10.4k"]);
    await validateTableContents(page, "table", [
      [], // dummy row added for virtualization
      ["Total", "100.0k", "34.9k", "31.7k", "33.4k"],
      ["null", "32.9k", "11.4k", "10.5k", "11.0k"],
      ["Facebook", "19.3k", "7.4k", "3.2k", "8.8k"],
      ["Yahoo", "18.6k", "7.2k", "8.2k", "3.2k"],
      ["Google", "18.8k", "7.2k", "8.4k", "3.2k"],
      ["Microsoft", "10.4k", "1.7k", "1.5k", "7.2k"],
      [], // dummy row added for virtualization
    ]);
  });
});

test.describe("pivot expansion persistence", () => {
  test.use({ project: "AdBids" });

  // Expanded rows are keyed by dimension values, so they survive config
  // changes that keep the same rows.
  // https://github.com/rilldata/rill/issues/9781
  test("deeply expanded rows survive adding a measure, sorting, and a refresh", async ({
    page,
  }) => {
    test.setTimeout(45_000);
    const watcher = new ResourceWatcher(page);

    await gotoNavEntry(page, "/metrics/AdBids_metrics.yaml");
    await page.getByRole("button", { name: "switch to code editor" }).click();
    await watcher.updateAndWaitForDashboard(pivotDashboard, "AdBids_metrics");
    await gotoNavEntry(page, "/dashboards/AdBids_metrics_explore.yaml");
    await page.getByRole("button", { name: "Preview" }).click();
    await page.getByRole("link", { name: "Pivot", exact: true }).click();

    const columnZone = page.locator(".dnd-zone.horizontal").nth(1);
    const totalRecords = page.getByLabel("Total records pivot chip", {
      exact: true,
    });
    const addRowField = page
      .getByRole("button", { name: "Add filter button" })
      .nth(1);
    const addColumnField = page
      .getByRole("button", { name: "Add filter button" })
      .nth(2);

    // Rows = Time (month) > Publisher > Domain, columns = Total records.
    await dragPivotChip(page, totalRecords, columnZone);
    await addRowField.click();
    await clickMenuButton(page, "month");
    await addRowField.click();
    await clickMenuButton(page, "Publisher");
    await addRowField.click();
    await clickMenuButton(page, "Domain");
    await expect(page.locator(".status.running")).toHaveCount(0);

    // Expand a month; a nested publisher row becomes visible.
    await page.locator("td").filter({ hasText: "Jan" }).first().click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(
      page.locator("td").filter({ hasText: "Facebook" }).first(),
    ).toBeVisible();

    // Open the publisher as well. Its domain rows require a second query
    // pass when the table is rebuilt before the month's children have loaded.
    const publisher = page
      .locator("td")
      .filter({ hasText: /^\s*Facebook\s*$/ });
    await publisher.getByRole("button", { name: "Expand row" }).click();
    const domain = page
      .locator("td")
      .filter({ hasText: /^\s*facebook\.com\s*$/ });
    await expect(domain).toBeVisible();

    // The grandchild row must stay visible after adding a measure.
    await addColumnField.click();
    await clickMenuButton(page, "Sum of Bid Price");
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(domain).toBeVisible();
    // Wait for the new measure on the grandchild, not a stale row from before
    // the table was rebuilt while its new queries were still loading.
    await expect(domain.locator("..").locator("td")).toHaveCount(3);
    await expect(domain.locator("..").locator("td").nth(2)).toHaveText(/\d/);

    // And it must stay visible after sorting by a measure.
    await page
      .locator(".header-cell")
      .filter({ hasText: "Total records" })
      .first()
      .click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(domain).toBeVisible();

    // And after a data refresh: a wider time range re-queries every row but
    // still includes January.
    await interactWithTimeRangeMenu(page, async () => {
      await page.getByRole("menuitem", { name: /Last 12 months/i }).click();
    });
    await expect(page.getByLabel("Select time range")).toContainText(
      /Last 12 months/i,
    );
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(domain).toBeVisible();
  });
});

// With measures on rows every measure is a row, so a pivot with no row
// dimension lists the grand totals down the page.
const expectedMeasuresOnRows = [
  [], // dummy row added for virtualization
  ["Total records", "100.0k"],
  ["Sum of Bid Price", "300.6k"],
  [], // dummy row added for virtualization
];

// Measures back on columns: one row per publisher with both measures. Only the
// first rows are compared; the rest fix the row count.
const expectedTwoMeasureOneDim = [
  [], // dummy row added for virtualization
  ["Total", "100.0k", "300.6k"],
  ["null", "32.9k", "98.8k"],
  ["Facebook", "19.3k", "57.8k"],
  ["Google", "18.8k", "56.0k"],
  ["Yahoo", "18.6k", ""],
  ["Microsoft", "10.4k", ""],
  [], // dummy row added for virtualization
];

// A row dimension puts the measures after it: every publisher lists the
// measures, which need no expanding. Only the first publishers are compared;
// the rest fix the row count.
const expectedMeasuresUnderPublishers = [
  [], // dummy row added for virtualization
  ["null", ""],
  ["Total records", "32.9k"],
  ["Sum of Bid Price", "98.8k"],
  ["Facebook", ""],
  ["Total records", "19.3k"],
  ["Sum of Bid Price", "57.8k"],
  ...Array.from({ length: 9 }, () => []),
  [], // dummy row added for virtualization
];

test.describe("pivot with measures on rows", () => {
  test.use({ project: "AdBids" });

  test("measures on rows", async ({ page }) => {
    test.setTimeout(60_000);

    const watcher = new ResourceWatcher(page);

    await gotoNavEntry(page, "/metrics/AdBids_metrics.yaml");
    await page.getByRole("button", { name: "switch to code editor" }).click();
    await watcher.updateAndWaitForDashboard(pivotDashboard, "AdBids_metrics");
    await gotoNavEntry(page, "/dashboards/AdBids_metrics_explore.yaml");
    await page.getByRole("button", { name: "Preview" }).click();
    await page.getByRole("link", { name: "Pivot", exact: true }).click();

    const rowZone = page.locator(".dnd-zone.horizontal").nth(0);
    const columnZone = page.locator(".dnd-zone.horizontal").nth(1);
    const totalRecords = page.getByLabel("Total records pivot chip", {
      exact: true,
    });
    const bidPrice = page.getByLabel("Sum of Bid Price pivot chip", {
      exact: true,
    });
    const publisher = page.getByLabel("Publisher pivot chip", { exact: true });

    // Measures dropped in the rows zone become the rows of the table
    await dragPivotChip(page, totalRecords, rowZone);
    await dragPivotChip(page, bidPrice, rowZone);
    await expect(page.locator(".status.running")).toHaveCount(0);
    await validateTableContents(page, "table", expectedMeasuresOnRows);
    await expect(page).toHaveURL(/rows=total_records%2Cbid_price/);

    // A row dimension comes before the measures, which every publisher lists
    await dragPivotChip(page, publisher, rowZone);
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(page).toHaveURL(/rows=publisher%2Ctotal_records%2Cbid_price/);
    await validateTableContents(
      page,
      "table",
      expectedMeasuresUnderPublishers,
      7,
    );

    // A measure pill's menu moves the measures back into the columns
    await totalRecords.click();
    await page
      .getByRole("button", { name: "Move all measures to Columns" })
      .click();
    await expect(page.locator(".status.running")).toHaveCount(0);
    await expect(columnZone).toHaveText(/Total records\s*Sum of Bid Price/);
    await validateTableContents(page, "table", expectedTwoMeasureOneDim, 3);
  });
});

test.describe("pivot with a time range that fails to resolve", () => {
  test.use({ project: "AdBids" });

  const timeRangeError = "time range failed to resolve";

  function failTimeRanges(page: Page) {
    // A client error, so the request is not retried.
    return page.route(
      "**/rill.runtime.v1.QueryService/MetricsViewTimeRanges",
      (route) =>
        route.fulfill({
          status: 400,
          contentType: "application/json",
          body: JSON.stringify({
            code: "invalid_argument",
            message: timeRangeError,
          }),
        }),
    );
  }

  async function gotoPivot(page: Page) {
    const currentUrl = new URL(page.url());
    await waitForReconciliation(page);
    await page.goto(
      `${currentUrl.protocol}//${currentUrl.host}/explore/AdBids_metrics_explore?view=pivot&tr=inf&rows=publisher&cols=total_records`,
    );
  }

  test("keeps the loaded table when a later range fails", async ({ page }) => {
    await gotoPivot(page);
    await validateTableContents(page, "table", expectedOneMeasureOneDim);

    // Fail only the request for the new range, not any the open menu makes.
    let failedResponse: Promise<unknown> | undefined;
    await interactWithTimeRangeMenu(page, async () => {
      await failTimeRanges(page);
      failedResponse = page.waitForResponse(
        "**/rill.runtime.v1.QueryService/MetricsViewTimeRanges",
      );
      await page.getByRole("menuitem", { name: "Last 4 weeks" }).click();
    });
    await failedResponse;

    await expect(page.getByText("Sorry, unexpected query error!")).toHaveCount(
      0,
    );
    await validateTableContents(page, "table", expectedOneMeasureOneDim);
  });

  test("shows the error when the first range fails", async ({ page }) => {
    await failTimeRanges(page);
    await gotoPivot(page);

    await expect(
      page.getByText("Sorry, unexpected query error!"),
    ).toBeVisible();
    await expect(page.getByText(timeRangeError)).toBeVisible();
  });
});
