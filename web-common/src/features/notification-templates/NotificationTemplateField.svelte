<!--
  Template field of the report and alert dialogs, with a preview of the email for the form's values.
  It's hidden unless the project has a template for the kind or the report or alert names one,
  so dialogs of projects without templates look as they did before.
-->
<script lang="ts">
  import { keepPreviousData } from "@tanstack/svelte-query";
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import {
    Tabs,
    UnderlineTabsList,
    UnderlineTabsTrigger,
  } from "@rilldata/web-common/components/tabs";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store";
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { createRuntimeServiceRenderNotificationTemplate } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import {
    makeFormSample,
    type FormSampleValues,
    type PreviewTab,
  } from "./preview-state";
  import RenderedEmail from "./RenderedEmail.svelte";
  import SendTestButton from "./SendTestButton.svelte";
  import {
    hasTemplatesFor,
    makeTemplateValidOptions,
    type NotifiedKind,
  } from "./template-options";

  let {
    kind,
    value = $bindable(),
    sampleValues,
    canSendTest,
  }: {
    kind: NotifiedKind;
    /**
     * Name of the template; empty for the project's default, or Rill's standard design when there's no default.
     * An edited report's or alert's spec names the default when it inherits it, so the dialogs save it with templateToSave.
     */
    value: string;
    sampleValues: FormSampleValues;
    /** True if the signed-in person's email is known, since test emails go to it. */
    canSendTest: boolean;
  } = $props();

  // Select treats an empty value as no selection, so the project default or standard design has its own value in the field.
  const EMPTY = "__project_default__";

  const runtimeClient = useRuntimeClient();
  const templatesQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.NotificationTemplate,
  );
  const embedded = EmbedStore.isEmbedded();

  let templates = $derived($templatesQuery.data ?? []);
  // Waits for the templates, so an edited report or alert doesn't show its template as missing while they load.
  let visible = $derived(
    $templatesQuery.isSuccess && (hasTemplatesFor(templates, kind) || !!value),
  );
  let validOptions = $derived(
    makeTemplateValidOptions(templates, kind, value, embedded),
  );
  // The template that the emails use, which the preview and test emails render
  let template = $derived(value || validOptions.defaultTemplate);

  const alertTabs: { value: PreviewTab; label: () => string }[] = [
    { value: "alert", label: m.notification_template_preview_tab_alert },
    {
      value: "recovered",
      label: m.notification_template_preview_tab_recovered,
    },
    { value: "error", label: m.notification_template_preview_tab_error },
  ];
  let previewOpen = $state(false);
  let alertTab = $state<PreviewTab>("alert");
  let sample = $derived(
    makeFormSample(kind === "report" ? "report" : alertTab, sampleValues),
  );

  let renderQuery = $derived(
    createRuntimeServiceRenderNotificationTemplate(
      runtimeClient,
      { template, sample },
      { query: { enabled: previewOpen, placeholderData: keepPreviousData } },
    ),
  );
</script>

{#if visible}
  <div class="flex flex-col gap-y-2">
    <Select
      id="notificationTemplate"
      label={m.notification_template_field_label()}
      tooltip={m.notification_template_field_hint()}
      value={value && value !== validOptions.defaultTemplate ? value : EMPTY}
      options={validOptions.options.map((o) => ({
        ...o,
        value: o.value || EMPTY,
      }))}
      disabled={validOptions.readOnly}
      onChange={(v) => (value = v === EMPTY ? "" : v)}
      dropdownWidth="w-[400px]"
    />
    <button
      type="button"
      class="self-start text-sm text-primary-600 hover:underline"
      aria-expanded={previewOpen}
      onclick={() => (previewOpen = !previewOpen)}
    >
      {previewOpen
        ? m.notification_template_field_hide_preview()
        : m.notification_template_field_preview()}
    </button>
    {#if previewOpen}
      <div class="preview">
        {#if kind === "alert"}
          <Tabs
            value={alertTab}
            onValueChange={(v) => (alertTab = v as PreviewTab)}
          >
            <UnderlineTabsList>
              {#each alertTabs as t (t.value)}
                <UnderlineTabsTrigger value={t.value}>
                  {t.label()}
                </UnderlineTabsTrigger>
              {/each}
            </UnderlineTabsList>
          </Tabs>
        {/if}
        <RenderedEmail
          rendered={$renderQuery.data}
          error={$renderQuery.error}
        />
        {#if canSendTest}
          <div class="self-end">
            <SendTestButton
              {template}
              {sample}
              label={m.notification_template_field_send_test()}
            />
          </div>
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style lang="postcss">
  .preview {
    @apply flex flex-col gap-y-2 h-[520px] flex-none;
  }
</style>
