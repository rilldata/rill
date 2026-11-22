import { expect, type Page } from "@playwright/test";
import { test } from "../setup/base";
import { waitForReconciliation } from "../utils/wait-for-reconciliation";
import { gotoNavEntry } from "../utils/waitHelpers";

const CANVAS = "/dashboards/tab_heights_canvas.yaml";

// A tab group with a short and a tall tab, and a row below it. One line of Markdown fits
// in every row, so each row is exactly as tall as its `height`. The test only switches
// between the second and third tab, so the `tabs` URL param is always set.
const CANVAS_YAML = `type: canvas
display_name: Tab heights canvas
rows:
  - name: breakdowns
    tabs:
      - label: Intro
        rows:
          - items:
              - markdown:
                  content: Intro tab
                width: 12
            height: 40px
      - label: Short
        rows:
          - items:
              - markdown:
                  content: Short tab
                width: 12
            height: 100px
      - label: Tall
        rows:
          - items:
              - markdown:
                  content: Tall tab, first row
                width: 12
            height: 240px
          - items:
              - markdown:
                  content: Tall tab, second row
                width: 12
            height: 160px
  - items:
      - markdown:
          content: Below the tabs
        width: 12
    height: 40px
`;

async function readCanvasFile(page: Page) {
  const response = await page.request.get(
    `${new URL(page.url()).origin}/v1/instances/default/files/entry`,
    { params: { path: CANVAS } },
  );
  return ((await response.json()) as { blob?: string }).blob ?? "";
}

// The top of the row below the tab group, relative to the group's top, so the result doesn't
// depend on the scroll position.
async function rowBelowOffset(page: Page) {
  const top = (await page.locator(".tab-group-region").boundingBox())?.y;
  const below = (await page.getByText("Below the tabs").boundingBox())?.y;
  return Math.round((below ?? 0) - (top ?? 0));
}

async function openTab(page: Page, name: string) {
  const tab = page.locator(".tab-group-region").getByRole("tab", { name });
  await tab.click();
  await expect(tab).toHaveAttribute("aria-selected", "true");
}

// Opens each tab and returns the offset of the row below the group for it.
async function rowBelowOffsets(page: Page) {
  const offsets: Record<string, number> = {};
  for (const name of ["Short", "Tall"]) {
    await openTab(page, name);
    offsets[name] = await rowBelowOffset(page);
  }
  return offsets;
}

test.describe("canvas tab group with equal tab height", () => {
  test.use({ project: "AdBids" });

  test("keeps the content below the group in place across tabs", async ({
    page,
  }) => {
    // Wide enough that the canvas in the editor lays its rows out side by side.
    await page.setViewportSize({ width: 1800, height: 1200 });
    const origin = new URL(page.url()).origin;
    const response = await page.request.post(
      `${origin}/v1/instances/default/files/entry`,
      { data: { path: CANVAS, blob: CANVAS_YAML, create: true } },
    );
    expect(response.ok()).toBe(true);
    await waitForReconciliation(page);
    await gotoNavEntry(page, CANVAS);
    await expect(page.getByText("Below the tabs")).toBeVisible();

    // By default the group is as tall as its active tab: the tall tab has 300px more rows
    // than the short one, so it pushes the row below further down.
    const byDefault = await rowBelowOffsets(page);
    expect(byDefault.Tall - byDefault.Short).toBeGreaterThan(250);

    // Clicking a tab selected the group. On the short tab, turn the setting on in its panel.
    await openTab(page, "Short");
    await page.getByRole("switch", { name: "Equal tab height" }).click();
    await expect
      .poll(() => readCanvasFile(page))
      .toContain("  - name: breakdowns\n    equal_height: true\n    tabs:");

    // The short tab grows to the height of the tall one, and the tall tab keeps its height.
    await expect.poll(() => rowBelowOffset(page)).toBe(byDefault.Tall);
    expect(await rowBelowOffsets(page)).toEqual({
      Short: byDefault.Tall,
      Tall: byDefault.Tall,
    });

    // Viewers get the same in the preview.
    await page.getByRole("button", { name: "Preview" }).click();
    await expect(page.getByText("Below the tabs")).toBeVisible();
    const inPreview = await rowBelowOffsets(page);
    expect(inPreview.Short).toBe(inPreview.Tall);

    // On a narrow screen rows stack in one column, and each tab keeps its own height.
    await page.setViewportSize({ width: 700, height: 1200 });
    await expect
      .poll(async () => {
        const narrow = await rowBelowOffsets(page);
        return narrow.Tall - narrow.Short;
      })
      .toBeGreaterThan(250);
  });
});
