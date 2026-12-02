<!--
  Sends an email of a notification template to the signed-in person and reports where it went.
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

  let {
    template,
    sample,
    label,
    disabled = false,
  }: {
    /** Name of the template; empty for Rill's standard design. */
    template: string;
    sample: PartialMessage<NotificationSample>;
    label: string;
    disabled?: boolean;
  } = $props();

  const sendTest =
    createRuntimeServiceSendTestNotificationMutation(useRuntimeClient());

  async function onClick() {
    try {
      const res = await $sendTest.mutateAsync({ template, sample });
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

<Button type="secondary" {onClick} loading={$sendTest.isPending} {disabled}>
  {label}
</Button>
