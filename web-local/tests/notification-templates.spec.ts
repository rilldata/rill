import { expect } from "@playwright/test";
import { test } from "./setup/base";
import { putProjectFile } from "./utils/canvasBlockHelpers";
import { waitForReconciliation } from "./utils/wait-for-reconciliation";

const TEMPLATE = "/notification_templates/acme.yaml";

// rill.yaml makes the template the default for reports.
const RILL_YAML = `compiler: rillv1
display_name: Notification templates e2e
features:
  chat: false
reports:
  notify:
    template: acme
`;

const TEMPLATE_YAML = `type: notification_template
display_name: Acme
sender:
  from_name: Acme Analytics
brand:
  footer: Acme Media · 500 Market St
report:
  subject: "{{ .report.name }} for Acme"
alert:
  subject: "Acme alert: {{ .alert.name }}"
`;

test.describe("notification templates", () => {
  test.use({ project: "AdBids" });

  test("previews the emails of a template next to its YAML", async ({
    page,
  }) => {
    await putProjectFile(page, "/rill.yaml", RILL_YAML);
    await putProjectFile(page, TEMPLATE, TEMPLATE_YAML);
    await waitForReconciliation(page);
    // A full page load, so the flag just written to rill.yaml is in effect.
    await page.goto(new URL(`/files${TEMPLATE}`, page.url()).href);

    await expect(page.getByTestId("notification-template-default")).toHaveText(
      "Default for reports",
    );

    // The report email, with sample values
    const subject = page.getByTestId("notification-template-subject");
    await expect(subject).toHaveText("Weekly campaign spend for Acme");
    await expect(
      page.getByText("Acme Analytics", { exact: true }),
    ).toBeVisible();
    const email = page.frameLocator('iframe[title="Email preview"]');
    await expect(email.getByText("Acme Media · 500 Market St")).toBeVisible();

    // The alert emails use the alert copy
    await page.getByRole("tab", { name: "Alert" }).click();
    await expect(subject).toHaveText("Acme alert: Spend above daily budget");

    // Send test is for Rill Cloud
    await expect(
      page.getByRole("button", { name: "Send test" }),
    ).toBeDisabled();

    // The header's menu makes it the default for alerts too, in rill.yaml
    await page.getByTestId("notification-template-default").click();
    await page
      .getByRole("menuitemcheckbox", { name: "Default for alerts" })
      .click();
    await expect(page.getByTestId("notification-template-default")).toHaveText(
      "Default for reports and alerts",
    );

    // The starter file from the Add menu is a valid template
    await page.getByLabel("Add Asset").click();
    await page.getByRole("menuitem", { name: "More" }).hover();
    await page.getByRole("menuitem", { name: "Notification template" }).click();
    await page.waitForURL(
      "**/notification_templates/notification_template.yaml",
    );
    await page.getByRole("tab", { name: "Report" }).click();
    await expect(subject).toHaveText(/^Weekly campaign spend · /);
  });
});
