import {
  deliveryDisplay,
  failedEmailDelivery,
  runErrorBeyondDeliveries,
} from "@rilldata/web-admin/features/notifications/deliveries";
import type { V1NotificationDelivery } from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";

const authError = `failed to send email to "b@acme.com" through "acme_smtp": 535 Authentication failed`;

describe("deliveryDisplay", () => {
  const cases: {
    name: string;
    delivery: V1NotificationDelivery;
    label: string;
    tooltip: string;
  }[] = [
    {
      name: "emails sent to every recipient",
      delivery: {
        channel: "email",
        connector: "acme_smtp",
        recipientCount: 2,
        sentCount: 2,
        errorMessage: "",
      },
      label: "Emailed 2 recipients",
      tooltip: "",
    },
    {
      name: "one email sent",
      delivery: { channel: "email", recipientCount: 1, sentCount: 1 },
      label: "Emailed 1 recipient",
      tooltip: "",
    },
    {
      name: "emails that stopped partway through an SMTP connector",
      delivery: {
        channel: "email",
        connector: "acme_smtp",
        recipientCount: 3,
        sentCount: 1,
        errorMessage: authError,
      },
      label: "Email failed (acme_smtp)",
      tooltip: `${authError} It went to 1 of 3 recipients before the failure.`,
    },
    {
      name: "emails that failed through Rill's sender",
      delivery: {
        channel: "email",
        recipientCount: 1,
        sentCount: 0,
        errorMessage: "failed to send email",
      },
      label: "Email failed",
      tooltip: "failed to send email",
    },
    {
      name: "a Slack post",
      delivery: { channel: "slack", connector: "slack", errorMessage: "" },
      label: "Posted to Slack",
      tooltip: "",
    },
    {
      name: "a failed Slack post",
      delivery: {
        channel: "slack",
        connector: "slack",
        errorMessage: "invalid_auth",
      },
      label: "Slack failed",
      tooltip: "invalid_auth",
    },
  ];
  for (const { name, delivery, label, tooltip } of cases) {
    it(name, () => {
      const display = deliveryDisplay(delivery);
      expect(display.label).toBe(label);
      expect(display.failed).toBe(!!delivery.errorMessage);
      expect(display.tooltip).toBe(tooltip);
    });
  }
});

describe("failedEmailDelivery", () => {
  it("finds the failed email delivery", () => {
    const failed = {
      channel: "email",
      connector: "acme_smtp",
      errorMessage: authError,
    };
    expect(
      failedEmailDelivery([{ channel: "slack", errorMessage: "" }, failed]),
    ).toBe(failed);
  });

  it("ignores sent emails and other channels' failures", () => {
    expect(
      failedEmailDelivery([
        { channel: "email", errorMessage: "" },
        { channel: "slack", errorMessage: "invalid_auth" },
      ]),
    ).toBeUndefined();
    expect(failedEmailDelivery(undefined)).toBeUndefined();
  });
});

describe("runErrorBeyondDeliveries", () => {
  const emailFailed: V1NotificationDelivery = {
    channel: "email",
    errorMessage: authError,
  };
  const slackSent: V1NotificationDelivery = { channel: "slack" };

  it("hides an error that repeats the channels' errors", () => {
    expect(
      runErrorBeyondDeliveries(`Report run failed: ${authError}`, [
        emailFailed,
        slackSent,
      ]),
    ).toBe("");
  });

  it("shows an error that says more than the channels' errors", () => {
    const interrupted =
      "Report run was interrupted after some notifications were sent. The report will not automatically retry.";
    expect(
      runErrorBeyondDeliveries(interrupted, [
        { channel: "email", errorMessage: "context canceled" },
      ]),
    ).toBe(interrupted);
  });

  it("shows an error when no channel failed", () => {
    expect(runErrorBeyondDeliveries("export failed", [slackSent])).toBe(
      "export failed",
    );
  });

  it("returns nothing for a run without an error", () => {
    expect(runErrorBeyondDeliveries("", [slackSent])).toBe("");
  });
});
