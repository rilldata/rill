import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type { V1NotificationDelivery } from "@rilldata/web-common/runtime-client";

/** How a run history row shows the notifications of one channel. */
export interface DeliveryDisplay {
  label: string;
  failed: boolean;
  /** Why the channel failed, or empty if it didn't. */
  tooltip: string;
}

/**
 * Labels the notifications of one channel in a run history row:
 * how many recipients got the email or that the Slack post went out, or that it failed and why.
 */
export function deliveryDisplay(
  delivery: V1NotificationDelivery,
): DeliveryDisplay {
  const channel = delivery.channel ?? "";
  const connector = delivery.connector ?? "";
  const error = delivery.errorMessage ?? "";
  const failed = error !== "";

  let label: string;
  if (channel === "email") {
    if (!failed) {
      label = m.notifications_email_sent({
        count: Number(delivery.sentCount ?? 0),
      });
    } else if (connector) {
      label = m.notifications_email_failed_connector({ connector });
    } else {
      label = m.notifications_email_failed();
    }
  } else if (channel === "slack") {
    label = failed
      ? m.notifications_slack_failed()
      : m.notifications_slack_sent();
  } else {
    label = failed
      ? m.notifications_channel_failed({ channel })
      : m.notifications_channel_sent({ channel });
  }

  let tooltip = error;
  const sent = Number(delivery.sentCount ?? 0);
  if (failed && channel === "email" && sent > 0) {
    tooltip = `${error} ${m.notifications_email_partially_sent({
      sent,
      count: Number(delivery.recipientCount ?? 0),
    })}`;
  }

  return { label, failed, tooltip };
}

/** Returns the email delivery of a run if it failed. */
export function failedEmailDelivery(
  deliveries: V1NotificationDelivery[] | undefined,
): V1NotificationDelivery | undefined {
  return deliveries?.find((d) => d.channel === "email" && !!d.errorMessage);
}
