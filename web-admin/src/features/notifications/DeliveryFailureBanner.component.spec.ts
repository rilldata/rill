import "@testing-library/jest-dom/vitest";
import DeliveryFailureBanner from "@rilldata/web-admin/features/notifications/DeliveryFailureBanner.svelte";
import { render, screen } from "@testing-library/svelte";
import { describe, expect, it } from "vitest";

const error = `failed to send email to "b@acme.com" through "acme_smtp": 535 Authentication failed`;

describe("DeliveryFailureBanner", () => {
  it("names the connector, the error and who missed a report's email", () => {
    render(DeliveryFailureBanner, {
      props: {
        kind: "report",
        runTime: "2026-12-01T09:00:00Z",
        timeZone: "UTC",
        nextRunOn: "2026-12-08T09:00:00Z",
        deliveries: [
          { channel: "slack", connector: "slack", errorMessage: "" },
          {
            channel: "email",
            connector: "acme_smtp",
            recipientCount: 12,
            sentCount: 1,
            errorMessage: error,
          },
        ],
      },
    });
    const banner = screen.getByRole("alert");
    expect(banner).toHaveTextContent(
      "The Dec 01, 2026, 9:00 AM UTC email wasn't sent.",
    );
    expect(banner).toHaveTextContent(
      `The acme_smtp connector failed: ${error}`,
    );
    expect(banner).toHaveTextContent("11 of 12 recipients didn't get it.");
    expect(banner).toHaveTextContent("use Run now to send the report again");
    expect(banner).toHaveTextContent("Otherwise it runs next on December 8");
  });

  it("tells an alert's owner when the email goes out again", () => {
    render(DeliveryFailureBanner, {
      props: {
        kind: "alert",
        runTime: "2026-12-01T09:00:00Z",
        timeZone: "UTC",
        deliveries: [
          {
            channel: "email",
            recipientCount: 3,
            sentCount: 0,
            errorMessage: "failed to send email",
          },
        ],
      },
    });
    const banner = screen.getByRole("alert");
    expect(banner).toHaveTextContent("failed to send email");
    expect(banner).not.toHaveTextContent("connector failed");
    expect(banner).toHaveTextContent("None of the 3 recipients got it.");
    expect(banner).toHaveTextContent(
      "the next check sends the email again if the alert is still triggered",
    );
  });

  it("stays hidden when the emails went out", () => {
    render(DeliveryFailureBanner, {
      props: {
        kind: "report",
        runTime: "2026-12-01T09:00:00Z",
        timeZone: "UTC",
        deliveries: [
          { channel: "email", recipientCount: 2, sentCount: 2 },
          { channel: "slack", errorMessage: "invalid_auth" },
        ],
      },
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
