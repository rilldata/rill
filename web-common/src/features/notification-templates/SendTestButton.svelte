<!--
  Sends an email of a notification template to the signed-in person and reports where it went.
  After a test is sent, the button stays in its sent state until the template or the sample changes.
-->
<script lang="ts">
  import type { PartialMessage } from "@bufbuild/protobuf";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { extractErrorMessage } from "@rilldata/web-common/lib/errors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { NotificationSample } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { createRuntimeServiceSendTestNotificationMutation } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import { Check } from "lucide-svelte";

  let {
    template,
    sample,
    label,
    version,
    disabled = false,
  }: {
    /** Name of the template; empty for Rill's standard design. */
    template: string;
    sample: PartialMessage<NotificationSample>;
    label: string;
    /** Changes when the template is saved, so its new version can be sent again. */
    version?: string;
    disabled?: boolean;
  } = $props();

  const sendTest =
    createRuntimeServiceSendTestNotificationMutation(useRuntimeClient());

  // What the last test was sent with, so the same email isn't sent twice in a row.
  let sentKey = $state("");
  let key = $derived(JSON.stringify({ template, sample, version }));
  let sent = $derived(sentKey === key);

  async function onClick() {
    const sending = key;
    try {
      const res = await $sendTest.mutateAsync({ template, sample });
      sentKey = sending;
      eventBus.emit("notification", {
        message: m.notification_template_preview_test_sent({
          email: res.toEmail,
        }),
      });
    } catch (err) {
      eventBus.emit("notification", {
        type: "error",
        message: m.notification_template_preview_test_failed({
          error: extractErrorMessage(err),
        }),
      });
    }
  }
</script>

<Button
  type="secondary"
  {onClick}
  loading={$sendTest.isPending}
  disabled={disabled || sent}
>
  {#if sent}
    <Check size="16px" />
    {m.notification_template_test_sent_button()}
  {:else}
    {label}
  {/if}
</Button>
