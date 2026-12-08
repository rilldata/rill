<!--
  An email rendered by `RenderNotificationTemplate`: its sender, subject and warnings above the email itself.
-->
<script lang="ts">
  import { extractErrorMessage } from "@rilldata/web-common/lib/errors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { RenderNotificationTemplateResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { AlertTriangle } from "lucide-svelte";

  let {
    rendered,
    error,
  }: {
    rendered: RenderNotificationTemplateResponse | undefined;
    error: unknown;
  } = $props();
</script>

{#if error}
  <div class="message text-red-600">
    {extractErrorMessage(error)}
  </div>
{:else if rendered}
  <dl class="envelope">
    <dt>{m.notification_template_preview_from()}</dt>
    <dd>
      {rendered.fromName || m.notification_template_preview_default_sender()}
      {#if rendered.replyTo}
        <span class="text-fg-secondary">
          {m.notification_template_preview_reply_to({
            email: rendered.replyTo,
          })}
        </span>
      {/if}
    </dd>
    <dt>{m.notification_template_preview_subject()}</dt>
    <dd class="font-medium" data-testid="notification-template-subject">
      {rendered.subject}
    </dd>
  </dl>
  {#if rendered.warnings.length > 0}
    <ul
      class="warnings"
      aria-label={m.notification_template_preview_warnings()}
    >
      {#each rendered.warnings as warning (warning)}
        <li>
          <AlertTriangle size="14px" class="flex-none mt-0.5" />
          <span>{warning}</span>
        </li>
      {/each}
    </ul>
  {/if}
  <!-- The email's HTML comes from the runtime; the sandbox keeps it from running scripts or navigating the page. -->
  <iframe
    class="email"
    title={m.notification_template_preview_email_title()}
    sandbox="allow-popups allow-popups-to-escape-sandbox"
    srcdoc={rendered.html}
  ></iframe>
{:else}
  <div class="message">{m.common_loading()}</div>
{/if}

<style lang="postcss">
  .message {
    @apply text-sm text-fg-secondary p-4;
  }

  .envelope {
    @apply grid gap-x-3 gap-y-1 text-sm;
    grid-template-columns: max-content 1fr;
  }

  .envelope dt {
    @apply text-fg-secondary;
  }

  .warnings {
    @apply flex flex-col gap-y-1 text-xs text-yellow-800 bg-yellow-50 border border-yellow-200 rounded-sm p-2;
  }

  .warnings li {
    @apply flex gap-x-1.5;
  }

  .email {
    @apply w-full flex-1 min-h-0 border rounded-sm bg-white;
  }
</style>
