<!--
  Sends a test email through an SMTP connector and shows the results.
  Pass `connector` for a saved connector, or `properties` for one that isn't saved yet.
-->
<script lang="ts">
  import type { PartialMessage, Struct } from "@bufbuild/protobuf";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { SendTestEmailResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { runtimeServiceSendTestEmail } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import SmtpTestResults from "./SmtpTestResults.svelte";

  let {
    connector = "",
    properties = undefined,
    disabled = false,
  }: {
    connector?: string;
    properties?: Record<string, string | number>;
    disabled?: boolean;
  } = $props();

  const runtimeClient = useRuntimeClient();
  // The dialog and the connector panel can both show this form, so its ids must be unique.
  const uid = $props.id();
  const formId = `smtp-test-${uid}`;
  const inputId = `smtp-test-to-${uid}`;

  let to = $state("");
  let sending = $state(false);
  let error = $state("");
  let result = $state.raw<PartialMessage<SendTestEmailResponse> | null>(null);
  let sentTo = $state("");

  let canSend = $derived(!disabled && !sending && /^\S+@\S+\.\S+$/.test(to));

  async function send() {
    if (!canSend) return;
    sending = true;
    error = "";
    result = null;
    try {
      const recipient = to.trim();
      result = await runtimeServiceSendTestEmail(runtimeClient, {
        connector: connector || undefined,
        properties: properties as unknown as PartialMessage<Struct>,
        to: recipient,
      });
      sentTo = recipient;
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      sending = false;
    }
  }
</script>

<div class="flex flex-col gap-y-2">
  <form
    id={formId}
    class="flex items-center gap-x-2"
    onsubmit={(e) => {
      e.preventDefault();
      void send();
    }}
  >
    <label class="shrink-0 text-sm text-fg-secondary" for={inputId}>
      {m.smtp_test_send_to()}
    </label>
    <input
      id={inputId}
      type="email"
      class="h-8 min-w-0 flex-1 rounded-[2px] border bg-transparent px-2 text-sm focus:border-primary-400 focus:outline-none"
      placeholder={m.smtp_test_send_to_placeholder()}
      bind:value={to}
    />
    <Button type="secondary" submitForm form={formId} disabled={!canSend}>
      {sending ? m.smtp_test_sending() : m.smtp_test_send()}
    </Button>
  </form>
  {#if error}
    <p class="text-sm text-red-500">{error}</p>
  {/if}
  {#if result}
    <SmtpTestResults {result} to={sentTo} />
  {/if}
</div>
