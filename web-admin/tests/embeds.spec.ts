import { expect } from "@playwright/test";
import { EmbedMessageRecorder } from "@rilldata/web-common/tests/utils/embed-message-recorder.ts";
import { test } from "./setup/base";

test.describe("Embeds", () => {
  test.describe("embedded explore", () => {
    test("embeds should load", async ({ embedPage }) => {
      const frame = embedPage.frameLocator("iframe");

      await expect(
        frame.getByRole("button", {
          name: "Advertising Spend Overall $20,603",
        }),
      ).toBeVisible();
    });

    test("state is emitted for embeds", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await frame.getByRole("row", { name: "Instacart $2.1k" }).click();

      await recorder.expectContaining(
        "tr=P7D&f=advertiser_name+IN+%28%27Instacart%27%29",
      );
    });

    test("reports is disabled because of embed only feature flag", async ({
      embedPage,
    }) => {
      const frame = embedPage.frameLocator("iframe");

      // Open Adomain dimenions table.
      await frame
        .getByLabel("Open dimension details")
        .filter({ hasText: "Adomain" })
        .click();

      // Click export button
      await frame.getByLabel("Export dimension table data").click();
      // Export as csv is available.
      await expect(
        frame.getByRole("menuitem", { name: "Export as CSV" }),
      ).toBeVisible();
      // Create schedule report is not.
      await expect(
        frame.getByRole("menuitem", { name: "Create scheduled report..." }),
      ).not.toBeVisible();
    });

    test("getState returns from embed", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await frame.getByRole("row", { name: "Instacart $2.1k" }).click();
      // Wait for the click's state change to propagate before requesting it.
      await recorder.expectContaining(
        "f=advertiser_name+IN+%28%27Instacart%27%29",
      );

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          { id: 1337, method: "getState" },
          "*",
        );
      });

      await recorder.expectContaining(
        `{"id":1337,"result":{"state":"tr=P7D&f=advertiser_name+IN+%28%27Instacart%27%29"}}`,
      );
    });

    test("setState changes embedded explore", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1337,
            method: "setState",
            params:
              "tr=P7D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29",
          },
          "*",
        );
      });
      await expect(
        frame.getByRole("row", { name: "Instacart $2.1k" }),
      ).toBeVisible();
      await recorder.expectContaining(`{"id":1337,"result":true}`);

      // Set new rill syntax that includes `+` in the syntax.
      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1338,
            method: "setState",
            params:
              "tr=2D+as+of+latest%2FD%2B1D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29",
          },
          "*",
        );
      });
      await expect(
        frame.getByRole("row", { name: "Instacart $1.1k" }),
      ).toBeVisible();
      await recorder.expectContaining(`{"id":1338,"result":true}`);
    });

    test("setValidState changes embedded explore", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1337,
            method: "setValidState",
            params: {
              state:
                "tr=P7D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29",
            },
          },
          "*",
        );
      });
      await expect(
        frame.getByRole("row", { name: "Instacart $2.1k" }),
      ).toBeVisible();
      await recorder.expectContaining(
        `{"id":1337,"result":{"success":true,"appliedState":"tr=P7D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29","errors":[]}}`,
      );

      // Set new rill syntax that includes `+` in the syntax.
      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1338,
            method: "setValidState",
            params: {
              state:
                "tr=2D+as+of+latest%2FD%2B1D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29",
            },
          },
          "*",
        );
      });
      await expect(
        frame.getByRole("row", { name: "Instacart $1.1k" }),
      ).toBeVisible();
      // The requested grain stays: two days allow a daily grain.
      await recorder.expectContaining(
        `{"id":1338,"result":{"success":true,"appliedState":"tr=2D+as+of+latest%2FD%2B1D&grain=day&f=advertiser_name+IN+%28%27Instacart%27%29","errors":[]}}`,
      );

      // Set with invalid filter.
      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1338,
            method: "setValidState",
            params: {
              state:
                "tr=P7D&grain=day&f=advertiser_name_invalid+IN+%28%27Instacart%27%29",
            },
          },
          "*",
        );
      });
      // Filter was removed
      await expect(
        frame.getByRole("row", { name: "Instacart $2.1k" }),
      ).toBeVisible();
      await recorder.expectContaining(
        `[{"id":1338,"result":{"success":true,"appliedState":"tr=P7D&grain=day","errors":["Selected filter dimension: \\"advertiser_name_invalid\\" is not valid."]}}]`,
      );
    });

    test("setValidState sent on ready is kept when the explore loads slowly", async ({
      embedPage,
    }) => {
      // Load the embed again with the explore's time range summary held back, like a slow client or runtime.
      // The explore cannot finish loading before the summary arrives.
      let summaryReleased = false;
      await embedPage
        .context()
        .route(
          "**/rill.runtime.v1.QueryService/MetricsViewTimeRange",
          async (route) => {
            await new Promise((resolve) => setTimeout(resolve, 2_000));
            summaryReleased = true;
            await route.continue().catch(() => {});
          },
        );
      const embedUrl = embedPage.url();
      await embedPage.close();
      const page = await embedPage.context().newPage();
      const recorder = new EmbedMessageRecorder(page);
      await page.goto(embedUrl);

      // `ready` waits for the explore to load, so it cannot come before the summary.
      await recorder.waitForReady();
      expect(summaryReleased).toBe(true);

      // Like a host that restores a saved state as soon as the embed is ready.
      await page.evaluate(() => {
        document
          .querySelector("iframe")
          ?.contentWindow?.postMessage(
            { id: 1, method: "setValidState", params: { state: "tr=PT6H" } },
            "*",
          );
      });
      await recorder.expectContaining(
        `{"id":1,"result":{"success":true,"appliedState":"tr=PT6H`,
      );

      // The explore's default time range (P7D) does not replace the state.
      await expect(
        page
          .frameLocator("iframe")
          .getByRole("button", { name: "Select time range" }),
      ).toContainText("Last 6 Hours");
      await page.evaluate(() => {
        document
          .querySelector("iframe")
          ?.contentWindow?.postMessage({ id: 2, method: "getState" }, "*");
      });
      await recorder.expectContaining(`{"id":2,"result":{"state":"tr=PT6H`);
    });

    test("getThemeMode returns current theme mode", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          { id: 2001, method: "getThemeMode" },
          "*",
        );
      });

      await recorder.expectMatching(
        (msg) =>
          msg.includes(`"method":"getThemeMode"`) ||
          (msg.includes(`"id":2001`) &&
            (msg.includes(`"themeMode":"light"`) ||
              msg.includes(`"themeMode":"dark"`) ||
              msg.includes(`"themeMode":"system"`))),
        'message with "method":"getThemeMode" OR id:2001 with themeMode light/dark/system',
      );
    });

    test("setThemeMode changes theme to dark", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 2002,
            method: "setThemeMode",
            params: "dark",
          },
          "*",
        );
      });

      // Check that dark class is applied to the document
      await expect(frame.locator("html.dark")).toBeAttached();
      await recorder.expectContaining(`{"id":2002,"result":true}`);
    });

    test("setThemeMode changes theme to light", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      // First set to dark
      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 2003,
            method: "setThemeMode",
            params: "dark",
          },
          "*",
        );
      });

      await expect(frame.locator("html.dark")).toBeAttached();

      // Then set to light
      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 2004,
            method: "setThemeMode",
            params: "light",
          },
          "*",
        );
      });

      // Check that dark class is not present
      await expect(frame.locator("html.dark")).not.toBeAttached();
      await recorder.expectContaining(`{"id":2004,"result":true}`);
    });

    test("setThemeMode changes theme to system", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 2005,
            method: "setThemeMode",
            params: "system",
          },
          "*",
        );
      });

      await recorder.expectContaining(`{"id":2005,"result":true}`);
    });

    test("setThemeMode rejects invalid theme mode", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 2006,
            method: "setThemeMode",
            params: "invalid",
          },
          "*",
        );
      });

      await recorder.expectMatching(
        (msg) =>
          msg.includes(`"id":2006`) &&
          msg.includes(`"error"`) &&
          msg.includes(`themeMode`),
        'message with id:2006, "error", and "themeMode" (error response for invalid theme)',
      );
    });

    test.describe("embedded explore with initial state", () => {
      test.use({
        embeddedInitialState:
          "&tr=PT6H&compare_tr=rill-PP&f=advertiser_name+IN+('Instacart')",
      });

      test("init state is applied to dashboard", async ({ embedPage }) => {
        const recorder = new EmbedMessageRecorder(embedPage);
        await recorder.waitForReady();
        const frame = embedPage.frameLocator("iframe");

        await expect(
          frame.getByRole("button", {
            name: "Advertising Spend Overall $252.33",
          }),
        ).toContainText(
          /Advertising Spend Overall\s+\$252.33\s+-\$52.08\s+-17%/m,
        );

        await recorder.expectContaining(
          "tr=PT6H&compare_tr=rill-PP&f=advertiser_name+IN+%28%27Instacart%27%29",
        );
      });
    });
  });

  test.describe("embedded canvas", () => {
    test.use({
      embeddedResourceName: "bids_canvas",
      embeddedResourceType: "rill.runtime.v1.Canvas",
    });

    test("embeds should load", async ({ embedPage }) => {
      const frame = embedPage.frameLocator("iframe");

      await expect(frame.getByLabel("overall_spend KPI data")).toContainText(
        /Advertising Spend Overall\s+\$3,900\s+\+\$1,858 \+91%\s+vs previous period/m,
      );
    });

    test("state is emitted for embeds", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await frame
        .getByRole("row", { name: "Instacart $1.1k" })
        .scrollIntoViewIfNeeded();
      await frame.getByRole("row", { name: "Instacart $1.1k" }).click();

      await recorder.expectContaining(
        "tr=PT24H&compare_tr=rill-PP&f.bids_metrics=advertiser_name+IN+%28%27Instacart%27%29",
      );
    });

    test("getState returns from embed", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await frame
        .getByRole("row", { name: "Instacart $1.1k" })
        .scrollIntoViewIfNeeded();
      await frame.getByRole("row", { name: "Instacart $1.1k" }).click();
      // Wait for the click's state change to propagate before requesting it.
      await recorder.expectContaining(
        "f.bids_metrics=advertiser_name+IN+%28%27Instacart%27%29",
      );

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          { id: 1337, method: "getState" },
          "*",
        );
      });

      await recorder.expectContaining(
        `{"id":1337,"result":{"state":"tr=PT24H&compare_tr=rill-PP&f.bids_metrics=advertiser_name+IN+%28%27Instacart%27%29"}}`,
      );
    });

    test("setState changes embedded canvas", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      // Wait for canvas to load
      await expect(frame.getByLabel("overall_spend KPI data")).toContainText(
        /Advertising Spend Overall\s*\$3,900/,
      );

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1337,
            method: "setState",
            params:
              "tr=P7D&compare_tr=rill-PW&f.bids_metrics=advertiser_name+IN+%28%27Instacart%27%29",
          },
          "*",
        );
      });
      await expect(frame.getByLabel("overall_spend KPI data")).toContainText(
        /Advertising Spend Overall\s*\$2,066\s*\+\$1,926 \+1k%\s*vs previous week/,
      );
      await recorder.expectContaining(`{"id":1337,"result":true}`);

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 1338,
            method: "setState",
            params:
              "tr=2D+as+of+latest%2FD%2B1D&grain=day&compare_tr=rill-PP&f.bids_metrics=advertiser_name+IN+%28%27Instacart%27%29",
          },
          "*",
        );
      });
      await expect(frame.getByLabel("overall_spend KPI data")).toContainText(
        /Advertising Spend Overall\s*\$1,128\s*\+\$1,075 \+2k%\s*vs previous period/,
      );
      await recorder.expectContaining(`{"id":1338,"result":true}`);
    });

    test("getThemeMode returns current theme mode for canvas", async ({
      embedPage,
    }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          { id: 3001, method: "getThemeMode" },
          "*",
        );
      });

      await recorder.expectMatching(
        (msg) =>
          msg.includes(`"id":3001`) &&
          (msg.includes(`"themeMode":"light"`) ||
            msg.includes(`"themeMode":"dark"`) ||
            msg.includes(`"themeMode":"system"`)),
        "message with id:3001 and themeMode light/dark/system",
      );
    });

    test("setThemeMode works for canvas", async ({ embedPage }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      await embedPage.evaluate(() => {
        const iframe = document.querySelector("iframe");
        iframe?.contentWindow?.postMessage(
          {
            id: 3002,
            method: "setThemeMode",
            params: "dark",
          },
          "*",
        );
      });

      await expect(frame.locator("html.dark")).toBeAttached();
      await recorder.expectContaining(`{"id":3002,"result":true}`);
    });

    test.describe("embedded canvas with initial state", () => {
      test.use({
        embeddedInitialState:
          "&tr=PT6H&compare_tr=rill-PP&f=advertiser_name+IN+('Instacart')",
      });

      test("init state is applied to canvas", async ({ embedPage }) => {
        const recorder = new EmbedMessageRecorder(embedPage);
        await recorder.waitForReady();
        const frame = embedPage.frameLocator("iframe");

        await expect(frame.getByLabel("overall_spend KPI data")).toContainText(
          /Advertising Spend Overall\s+\$252.33\s+-\$52.08 -17%\s+vs previous period/m,
        );

        await recorder.expectContaining(
          "tr=PT6H&compare_tr=rill-PP&f=advertiser_name+IN+%28%27Instacart%27%29",
        );
      });
    });
  });

  test.describe("embedded canvas with a hidden navigation bar", () => {
    test.use({
      embeddedResourceName: "bids_canvas",
      embeddedResourceType: "rill.runtime.v1.Canvas",
      embeddedHideNavigationBar: true,
    });

    test("hides the navigation bar but keeps the drill-through to explore", async ({
      embedPage,
    }) => {
      const recorder = new EmbedMessageRecorder(embedPage);
      await recorder.waitForReady();
      const frame = embedPage.frameLocator("iframe");

      const kpi = frame.getByLabel("overall_spend KPI data");
      await expect(kpi).toContainText("Advertising Spend Overall");

      // The navigation bar is gone. Assert on DOM presence rather than
      // visibility, since Playwright's locators also match hidden elements.
      await expect(frame.locator("nav")).toHaveCount(0);
      await expect(frame.getByText("Home", { exact: true })).toHaveCount(0);

      // The component's drill-through to an explore dashboard is still offered.
      // Every explore-linkable component on this canvas renders its own toolbar,
      // so scope the link to the component being hovered rather than taking the
      // canvas's first one.
      const kpiComponent = frame
        .locator("article.component-card")
        .filter({ has: kpi });
      const exploreLink = kpiComponent.getByLabel(
        "Go to Programmatic Ads Bids",
      );
      await expect(exploreLink).toHaveCount(1);

      // The toolbar is revealed on hover.
      await kpiComponent.hover();
      await expect(exploreLink).toBeVisible();

      await exploreLink.click();

      // The explore dashboard renders, and the host is still notified of the
      // navigation even though the navigation bar is hidden.
      await recorder.expectContaining(
        `{"method":"navigation","params":{"from":"bids_canvas","to":"bids_explore"}}`,
      );
      await expect(frame.getByLabel("Select time range")).toBeVisible();

      // The navigation bar stays hidden on the dashboard we drilled into.
      await expect(frame.locator("nav")).toHaveCount(0);
    });
  });

  test("navigation works as expected", async ({ embedPage }) => {
    const recorder = new EmbedMessageRecorder(embedPage);
    await recorder.waitForReady();
    const frame = embedPage.frameLocator("iframe");
    // Clicking the current dashboard's breadcrumb opens the dashboard switcher.
    const openDashboardSwitcher = (currentDashboard: string) =>
      frame
        .getByRole("navigation")
        .getByRole("button", { name: currentDashboard, exact: true })
        .click();

    // Time range is the default
    await expect(frame.getByText("Last 7 days")).toBeVisible();

    // Select "Last 14 Days" as time range
    // Open the menu
    // (Note we cannot use the `interactWithTimeRangeMenu` helper here since its interface is to check the full page)
    await frame.getByLabel("Select time range").click();
    await frame.getByRole("menuitem", { name: "Last 14 days" }).click();
    // Wait for menu to close
    await expect(
      frame.getByRole("menu", { name: "Select time range" }),
    ).not.toBeVisible();

    // Go to the `Programmatic Ads Auction` dashboard using the breadcrumbs
    await openDashboardSwitcher("Programmatic Ads Bids");
    await frame
      .getByRole("menuitemcheckbox", {
        name: "Programmatic Ads Auction",
        exact: true,
      })
      .click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"bids_explore","to":"auction_explore"}}`,
    );
    // Time range is still the default
    await expect(frame.getByText("Last 7 days")).toBeVisible();

    // Go to the `Bids Canvas Dashboard` dashboard using the breadcrumbs
    await openDashboardSwitcher("Programmatic Ads Auction");
    await frame
      .getByRole("menuitemcheckbox", { name: "Bids Canvas Dashboard" })
      .first()
      .click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"auction_explore","to":"bids_canvas"}}`,
    );
    // Time range is still the default
    await expect(frame.getByText("Last 24 hours")).toBeVisible();

    // Select "Last 7 days" as time range
    // Open the menu
    // (Note we cannot use the `interactWithTimeRangeMenu` helper here since its interface is to check the full page)
    await frame.getByLabel("Select time range").click();
    await frame.getByRole("menuitem", { name: "Last 7 days" }).click();
    // Wait for menu to close
    await expect(
      frame.getByRole("menu", { name: "Select time range" }),
    ).not.toBeVisible();

    // Go back to the `Programmatic Ads Bids` dashboard using the breadcrumbs
    await openDashboardSwitcher("Bids Canvas Dashboard");
    await frame
      .getByRole("menuitemcheckbox", { name: "Programmatic Ads Bids" })
      .click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"bids_canvas","to":"bids_explore"}}`,
    );
    // Old selection has persisted
    await expect(frame.getByText("Last 14 days")).toBeVisible();

    // Go back to the `Bids Canvas Dashboard` dashboard using the breadcrumbs
    await openDashboardSwitcher("Programmatic Ads Bids");
    await frame
      .getByRole("menuitemcheckbox", { name: "Bids Canvas Dashboard" })
      .first()
      .click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"bids_explore","to":"bids_canvas"}}`,
    );

    // Old selection has persisted
    await expect(frame.getByText("Last 7 days")).toBeVisible();

    // Go to `Home` using the breadcrumbs
    await frame.getByText("Home").click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"bids_canvas","to":"dashboardListing"}}`,
    );
    // Check that the dashboards are listed
    await expect(
      frame.getByRole("link", { name: "Programmatic Ads Auction" }).first(),
    ).toBeVisible();
    await expect(
      frame.getByRole("link", { name: "Programmatic Ads Bids" }),
    ).toBeVisible();

    // Go to `Programmatic Ads Auction` using the links on home
    await frame.getByRole("link", { name: "Programmatic Ads Bids" }).click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"dashboardListing","to":"bids_explore"}}`,
    );
    // Old selection has persisted
    await expect(frame.getByText("Last 14 Days")).toBeVisible();

    // Go to `Home` using the breadcrumbs
    await frame.getByText("Home").click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"bids_explore","to":"dashboardListing"}}`,
    );
    // Go to `Bids Canvas Dashboard` using the links on home
    await frame
      .getByRole("link", { name: "Bids Canvas Dashboard" })
      .first()
      .click();

    await recorder.expectContaining(
      `{"method":"navigation","params":{"from":"dashboardListing","to":"bids_canvas"}}`,
    );
    // Old selection has persisted
    await expect(frame.getByText("Last 7 days")).toBeVisible();
  });
});
