<!--
  Template field of the report and alert dialogs, with a preview of the email for the form's values.
  It's hidden unless the notification_templates flag is on and the project has a template for the kind,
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
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { createRuntimeServiceRenderNotificationTemplate } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import {
    formSample,
    type FormSampleValues,
    type PreviewTab,
  } from "./preview-state";
  import RenderedEmail from "./RenderedEmail.svelte";
  import SendTestButton from "./SendTestButton.svelte";
  import {
    hasTemplatesFor,
    templateChoice,
    type NotifiedKind,
  } from "./template-options";

  let {
    kind,
    value = $bindable(),
    sampleValues,
    canSendTest,
  }: {
    kind: NotifiedKind;
    /** Name of the template; empty for Rill's standard design. */
    value: string;
    sampleValues: FormSampleValues;
    /** True if the signed-in person's email is known, since test emails go to it. */
    canSendTest: boolean;
  } = $props();

  // Select treats an empty value as no selection, so the standard design has its own value in the field.
  const STANDARD = "__standard_design__";

  const runtimeClient = useRuntimeClient();
  const { notificationTemplates } = featureFlags;
  const templatesQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.NotificationTemplate,
  );
  const embedded = EmbedStore.isEmbedded();

  let templates = $derived($templatesQuery.data ?? []);
  // Waits for the templates, so an edited report or alert doesn't show its template as missing while they load.
  let visible = $derived(
    $notificationTemplates &&
      $templatesQuery.isSuccess &&
      (hasTemplatesFor(templates, kind) || !!value),
  );
  let choice = $derived(templateChoice(templates, kind, value, embedded));

  // The project's default is selected for new reports and alerts, which have no template yet.
  $effect(() => {
    if (visible && !value && choice.defaultTemplate) {
      value = choice.defaultTemplate;
    }
  });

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
    formSample(kind === "report" ? "report" : alertTab, sampleValues),
  );

  let renderQuery = $derived(
    createRuntimeServiceRenderNotificationTemplate(
      runtimeClient,
      { template: value, sample },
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
      value={value || STANDARD}
      options={choice.options.map((o) => ({
        ...o,
        value: o.value || STANDARD,
      }))}
      disabled={choice.readOnly}
      onChange={(v) => (value = v === STANDARD ? "" : v)}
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
              template={value}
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
