<script lang="ts">
  import { Button } from "@rilldata/web-common/components/button";
  import AlertTriangle from "@rilldata/web-common/components/icons/AlertTriangle.svelte";
  import FormSection from "@rilldata/web-common/components/forms/FormSection.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import Checkbox from "@rilldata/web-common/components/forms/Checkbox.svelte";
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import MultiInput from "@rilldata/web-common/components/forms/MultiInput.svelte";
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import { AIConditionType } from "@rilldata/web-common/features/alerts/ai-alert-utils";
  import { getSnoozeOptions } from "@rilldata/web-common/features/alerts/delivery-tab/snooze";
  import type { AlertFormValues } from "@rilldata/web-common/features/alerts/form-utils";
  import ScheduleForm from "@rilldata/web-common/features/scheduled-reports/ScheduleForm.svelte";
  import { useExploreValidSpec } from "@rilldata/web-common/features/explores/selectors";
  import ExportFileOptions from "@rilldata/web-common/features/exports/ExportFileOptions.svelte";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import type { SuperForm } from "sveltekit-superforms/client";
  import type { AlertFormMetadataProvider } from "@rilldata/web-common/features/alerts/AlertFormMetadataProvider.ts";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store.ts";

  let {
    superFormInstance,
    exploreName,
    provider,
    showEmbedOwnerEmail,
    slackAllowed,
    webhookAllowed,
  }: {
    superFormInstance: SuperForm<AlertFormValues>;
    exploreName: string;
    provider: AlertFormMetadataProvider;
    // True if the form shows the field for the email of the embed user who created the alert (see AlertFormDataWrapper).
    showEmbedOwnerEmail: boolean;
    // False for alerts created from an embed (see AlertForm).
    slackAllowed: boolean;
    // False for alerts created from an embed (see AlertForm).
    webhookAllowed: boolean;
  } = $props();

  const isEmbedded = EmbedStore.isEmbedded();
  // The creator's email is locked if the embed was issued with a `user_email`, since the admin service uses it instead.
  // Outside of an embed, it's always locked, since only the creator can change it.
  const embedOwnerEmailLocked = $derived(!isEmbedded || !!provider.userEmail);

  const runtimeClient = useRuntimeClient();

  const { form, errors } = $derived(superFormInstance);
  const isAIAlert = $derived($form["conditionType"] === AIConditionType);
  // An AI alert is always checked on a schedule, since each check runs an analysis and data can refresh far more often; the parser allows at most one check an hour.
  const checksOnSchedule = $derived(
    isAIAlert || !$form["refreshWhenDataRefreshes"],
  );

  // Time zone options from the dashboard's spec
  const exploreSpecQuery = $derived(
    useExploreValidSpec(runtimeClient, exploreName),
  );
  const availableTimeZones = $derived(
    $exploreSpecQuery.data?.explore?.timeZones,
  );
</script>

<div class="flex flex-col gap-y-3">
  <FormSection title={m.alert_form_name_title()}>
    <Input
      alwaysShowError
      errors={$errors["name"]}
      id="name"
      title={m.alert_form_name_title()}
      placeholder={m.alert_form_name_placeholder()}
      bind:value={$form["name"]}
    />
  </FormSection>

  <FormSection
    title={m.alert_form_trigger()}
    description={isAIAlert ? m.alert_form_trigger_ai_desc() : ""}
  >
    <div class="grid grid-cols-2">
      <Button
        onClick={() => ($form["refreshWhenDataRefreshes"] = true)}
        selected={!checksOnSchedule}
        disabled={isAIAlert}
      >
        {m.alert_form_trigger_data_refresh()}
      </Button>
      <Button
        onClick={() => ($form["refreshWhenDataRefreshes"] = false)}
        selected={checksOnSchedule}
      >
        {m.alert_form_trigger_set_schedule()}
      </Button>
    </div>
    {#if checksOnSchedule}
      <ScheduleForm data={form} {availableTimeZones} />
    {/if}
  </FormSection>

  <FormSection
    description={m.alert_form_snooze_desc()}
    title={m.alert_form_snooze_title()}
  >
    <Select
      bind:value={$form["snooze"]}
      id="snooze"
      label=""
      options={getSnoozeOptions()}
    />
  </FormSection>
  {#if !slackAllowed}
    <!-- Alerts created from an embed can't be sent to Slack. -->
  {:else if provider.hasSlackNotifier}
    <FormSection
      bind:enabled={$form["enableSlackNotification"]}
      showSectionToggle
      title={m.alert_form_slack_title()}
    >
      <MultiInput
        id="slackChannels"
        placeholder={m.alert_form_slack_placeholder()}
        description={m.alert_form_slack_channels_desc()}
        contentClassName="relative"
        bind:values={$form.slackChannels}
        errors={$errors.slackChannels}
        singular="channel"
        plural="channels"
        preventFocus={true}
      />
      <MultiInput
        id="slackUsers"
        placeholder={m.alert_form_email_placeholder()}
        description={m.alert_form_slack_users_desc()}
        contentClassName="relative"
        bind:values={$form.slackUsers}
        errors={$errors.slackUsers}
        singular="user"
        plural="users"
        preventFocus={true}
      />
    </FormSection>
  {:else}
    <FormSection title={m.alert_form_slack_title()}>
      <svelte:fragment slot="description">
        <span class="text-sm text-fg-secondary">
          {@html m.alert_form_slack_not_configured({
            docsUrl:
              "https://docs.rilldata.com/guide/alerts#configuring-slack-targets",
          })}
        </span>
      </svelte:fragment>
    </FormSection>
  {/if}
  {#if !webhookAllowed}
    <!-- Alerts created from an embed can't be sent to webhooks. -->
  {:else if provider.hasWebhookNotifier}
    <FormSection
      bind:enabled={$form["enableWebhookNotification"]}
      showSectionToggle
      title={m.alert_form_webhook_title()}
    >
      <MultiInput
        id="webhookUrls"
        placeholder={m.alert_form_webhook_placeholder()}
        description={m.alert_form_webhook_urls_desc()}
        contentClassName="relative"
        bind:values={$form.webhookUrls}
        errors={$errors.webhookUrls}
        singular="URL"
        plural="URLs"
        preventFocus={true}
      />
    </FormSection>
  {:else}
    <FormSection title={m.alert_form_webhook_title()}>
      <svelte:fragment slot="description">
        <span class="text-sm text-fg-secondary">
          {@html m.alert_form_webhook_not_configured({
            docsUrl:
              "https://docs.rilldata.com/developers/build/connectors/services/webhook",
          })}
        </span>
      </svelte:fragment>
    </FormSection>
  {/if}
  {#if showEmbedOwnerEmail}
    <!-- Outside of the email notifications section, since the creator gets the alert even if that section is turned off. -->
    <FormSection
      title={isEmbedded
        ? m.report_form_embed_owner_email_label()
        : m.report_form_embed_creator_email_label()}
    >
      <Input
        bind:value={$form["embedOwnerEmail"]}
        errors={$errors["embedOwnerEmail"]}
        id="embedOwnerEmail"
        placeholder={m.alert_form_email_placeholder()}
        disabled={embedOwnerEmailLocked}
        optional={!embedOwnerEmailLocked}
        hint={!isEmbedded
          ? m.alert_form_embed_creator_email_hint()
          : embedOwnerEmailLocked
            ? m.alert_form_embed_owner_email_hint()
            : m.alert_form_embed_owner_email_optional_hint()}
        label={isEmbedded
          ? m.report_form_embed_owner_email_label()
          : m.report_form_embed_creator_email_label()}
      />
    </FormSection>
  {/if}
  <FormSection
    bind:enabled={$form["enableEmailNotification"]}
    description={isEmbedded
      ? m.alert_form_email_embed_desc()
      : m.alert_form_email_desc()}
    showSectionToggle
    title={m.alert_form_email_title()}
  >
    <MultiInput
      id="emailRecipients"
      placeholder={m.alert_form_email_placeholder()}
      contentClassName="relative"
      bind:values={$form.emailRecipients}
      errors={$errors.emailRecipients}
      singular="email"
      plural="emails"
      preventFocus={true}
    />
    <!-- An AI alert has no rows to attach. -->
    {#if !isAIAlert}
      <Checkbox
        bind:checked={$form["exportAttach"]}
        id="exportAttach"
        onCheckedChange={(checked) => {
          $form["exportAttach"] = Boolean(checked);
        }}
        inverse
        label={m.alert_form_attach_rows()}
        hint={m.alert_form_attach_rows_hint()}
      />
    {/if}
    {#if $form["exportAttach"] && !isAIAlert}
      <div
        class="flex items-start gap-x-2 rounded-sm border border-yellow-200 bg-yellow-50 px-3 py-2 text-xs text-yellow-800 dark:border-yellow-900/40 dark:bg-yellow-900/20 dark:text-yellow-300"
      >
        <AlertTriangle size="14px" className="mt-px flex-none" />
        <span>{m.alert_form_attach_rows_warning()}</span>
      </div>
      <ExportFileOptions
        bind:format={$form["exportFormat"]}
        bind:limit={$form["exportLimit"]}
        bind:includeHeader={$form["exportIncludeHeader"]}
        limitErrors={$errors["exportLimit"]}
      />
    {/if}
  </FormSection>
  {#if $errors.emailRecipients?._errors?.length}
    <div class="text-red-500 text-sm">{$errors.emailRecipients._errors[0]}</div>
  {/if}
</div>
