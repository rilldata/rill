<!--
  Results of a test email sent through an SMTP connector:
  what the server answered, and the SPF and DMARC records of the From domain.
-->
<script lang="ts">
  import type { PartialMessage } from "@bufbuild/protobuf";
  import type { SendTestEmailResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { AlertTriangle, CheckCircle2, Info, XCircle } from "lucide-svelte";

  type Level = "ok" | "warn" | "error" | "info";
  type Row = { level: Level; text: string; fix?: string };

  let {
    result,
    to,
  }: { result: PartialMessage<SendTestEmailResponse>; to: string } = $props();

  let rows = $derived.by(() => buildRows(result, to));

  function buildRows(
    res: PartialMessage<SendTestEmailResponse>,
    recipient: string,
  ): Row[] {
    const host = res.host ?? "";
    const domain = res.fromDomain ?? "";
    const rows: Row[] = [];

    if (res.accepted) {
      rows.push({
        level: "ok",
        text: m.smtp_test_server_accepted({
          host,
          to: recipient,
          ms: String(Number(res.latencyMs ?? 0)),
        }),
      });
    } else {
      rows.push({
        level: "error",
        text: m.smtp_test_server_failed({
          host,
          error: res.errorMessage ?? "",
        }),
        fix: failedStepFix(res.failedStep ?? ""),
      });
    }

    if (!domain) return rows;

    const spf = res.spf;
    const include = spf?.expectedInclude ?? "";
    if (spf?.errorMessage) {
      rows.push({
        level: "warn",
        text: m.smtp_test_spf_lookup_failed({
          domain,
          error: spf.errorMessage,
        }),
      });
    } else if (!spf?.record) {
      rows.push({
        level: "warn",
        text: m.smtp_test_spf_missing({ domain }),
        fix: include ? m.smtp_test_spf_add_record({ domain, include }) : "",
      });
    } else if (!include) {
      rows.push({
        level: "info",
        text: m.smtp_test_spf_unknown_provider({ domain, record: spf.record }),
      });
    } else if (spf.includesExpected) {
      rows.push({
        level: "ok",
        text: m.smtp_test_spf_includes({ domain, include }),
      });
    } else {
      rows.push({
        level: "warn",
        text: m.smtp_test_spf_missing_include({ domain, include }),
        fix: m.smtp_test_spf_add_include({ domain, include }),
      });
    }

    const dmarc = res.dmarc;
    if (dmarc?.errorMessage) {
      rows.push({
        level: "warn",
        text: m.smtp_test_dmarc_lookup_failed({
          domain,
          error: dmarc.errorMessage,
        }),
      });
    } else if (!dmarc?.record) {
      rows.push({ level: "warn", text: m.smtp_test_dmarc_missing({ domain }) });
    } else {
      rows.push({
        level: "ok",
        text: m.smtp_test_dmarc_policy({
          domain: dmarc.domain || domain,
          policy: dmarc.policy || "none",
        }),
      });
    }

    rows.push({ level: "info", text: m.smtp_test_dkim_info() });
    return rows;
  }

  function failedStepFix(step: string): string {
    switch (step) {
      case "connect":
        return m.smtp_test_fix_connect();
      case "tls":
        return m.smtp_test_fix_tls();
      case "auth":
        return m.smtp_test_fix_auth();
      case "sender":
        return m.smtp_test_fix_sender();
      case "recipient":
        return m.smtp_test_fix_recipient();
      default:
        return "";
    }
  }
</script>

<div class="smtp-results">
  <div class="smtp-results-title">
    {#if result.accepted}
      <CheckCircle2 size="14px" class="text-green-600" />
      {m.smtp_test_title_accepted()}
    {:else}
      <XCircle size="14px" class="text-red-600" />
      {m.smtp_test_title_failed()}
    {/if}
  </div>
  {#each rows as row (row.text)}
    <div class="smtp-results-row">
      <span class="smtp-results-icon">
        {#if row.level === "ok"}
          <CheckCircle2 size="14px" class="text-green-600" />
        {:else if row.level === "error"}
          <XCircle size="14px" class="text-red-600" />
        {:else if row.level === "warn"}
          <AlertTriangle size="14px" class="text-yellow-600" />
        {:else}
          <Info size="14px" class="text-fg-muted" />
        {/if}
      </span>
      <span class="flex flex-col gap-y-0.5">
        <span class="break-words">{row.text}</span>
        {#if row.fix}
          <span class="text-fg-muted">{row.fix}</span>
        {/if}
      </span>
    </div>
  {/each}
</div>

<style lang="postcss">
  .smtp-results {
    @apply flex flex-col gap-y-1.5 rounded border p-3 text-xs text-fg-secondary;
  }

  .smtp-results-title {
    @apply flex items-center gap-x-1.5 text-sm font-medium text-fg-primary;
  }

  .smtp-results-row {
    @apply flex items-start gap-x-1.5;
  }

  .smtp-results-icon {
    @apply mt-px shrink-0;
  }
</style>
