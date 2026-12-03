<script lang="ts">
  import {
    createAdminServiceDeleteSlackIntegration,
    createAdminServiceGetSlackIntegration,
    createAdminServiceUpdateSlackIntegration,
    getAdminServiceGetSlackIntegrationQueryKey,
  } from "@rilldata/web-admin/client";
  import SettingsContainer from "@rilldata/web-admin/features/organizations/settings/SettingsContainer.svelte";
  import AlertDialogConfirmation from "@rilldata/web-common/components/alert-dialog/alert-dialog-confirmation.svelte";
  import { Button } from "@rilldata/web-common/components/button";
  import Label from "@rilldata/web-common/components/forms/Label.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import DelayedCircleOutlineSpinner from "@rilldata/web-common/components/spinner/DelayedCircleOutlineSpinner.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";

  let {
    organization,
    installed = false,
    installError = null,
  }: {
    organization: string;
    // Set when Rill Cloud returns here after the app was installed in Slack.
    installed?: boolean;
    // Set when Rill Cloud returns here after installing the app failed.
    installError?: string | null;
  } = $props();

  let integration = $derived(
    createAdminServiceGetSlackIntegration(organization),
  );
  let available = $derived($integration.data?.available);
  let installation = $derived($integration.data?.installation);
  let installUrl = $derived($integration.data?.installUrl);

  const updateMutation = createAdminServiceUpdateSlackIntegration();
  const deleteMutation = createAdminServiceDeleteSlackIntegration();
  let confirmingUninstall = $state(false);

  let installErrorMessage = $derived.by(() => {
    switch (installError) {
      case null:
      case "":
        return "";
      case "cancelled":
        return m.settings_slack_error_cancelled();
      case "enterprise":
        return m.settings_slack_error_enterprise();
      case "workspace_taken":
        return m.settings_slack_error_workspace_taken();
      default:
        return m.settings_slack_error_failed();
    }
  });

  async function toggleEnabled() {
    await $updateMutation.mutateAsync({
      org: organization,
      data: { enabled: !installation?.enabled },
    });
    await refetch();
  }

  async function uninstall() {
    confirmingUninstall = false;
    await $deleteMutation.mutateAsync({ org: organization });
    await refetch();
  }

  function refetch() {
    return queryClient.refetchQueries({
      queryKey: getAdminServiceGetSlackIntegrationQueryKey(organization),
    });
  }
</script>

<SettingsContainer title={m.settings_slack_title()}>
  <div class="flex flex-col gap-y-3">
    <p>{m.settings_slack_description()}</p>

    {#if installed && installation}
      <p class="notice success">{m.settings_slack_installed_notification()}</p>
    {/if}
    {#if installErrorMessage}
      <p class="notice error">{installErrorMessage}</p>
    {/if}
    {#if $updateMutation.error || $deleteMutation.error}
      <p class="notice error">
        {$updateMutation.error?.message ?? $deleteMutation.error?.message}
      </p>
    {/if}

    {#if $integration.isLoading}
      <DelayedCircleOutlineSpinner isLoading />
    {:else if $integration.isError}
      <div class="notice error flex flex-row items-center gap-x-3">
        <span class="grow">{m.settings_slack_load_error()}</span>
        <Button type="secondary" onClick={() => $integration.refetch()}>
          {m.common_retry()}
        </Button>
      </div>
    {:else if !available}
      <p>{m.settings_slack_not_available()}</p>
    {:else if installation}
      <dl class="details">
        <dt>{m.settings_slack_workspace_label()}</dt>
        <dd>
          {#if installation.teamUrl}
            <a href={installation.teamUrl} target="_blank" rel="noopener">
              {installation.teamName}
            </a>
          {:else}
            {installation.teamName}
          {/if}
        </dd>
        {#if installation.installedByUserEmail}
          <dt>{m.settings_slack_installed_by_label()}</dt>
          <dd>{installation.installedByUserEmail}</dd>
        {/if}
        <dt>{m.settings_slack_connected_label()}</dt>
        <dd>{installation.connectedUsers ?? 0}</dd>
      </dl>

      {#if installation.missingScopes?.length}
        <div class="notice error flex flex-row items-center gap-x-3">
          <span class="grow">
            {m.settings_slack_missing_scopes({
              scopes: installation.missingScopes.join(", "),
            })}
          </span>
          <Button type="secondary" href={installUrl} preload={false}>
            {m.settings_slack_reinstall_button()}
          </Button>
        </div>
      {/if}

      <div class="flex flex-row items-center gap-x-2">
        <Label
          for="slack-enabled"
          class="font-normal text-fg-secondary text-sm"
        >
          {m.settings_slack_enabled_label()}
          {#if !installation.enabled}
            <span class="block text-fg-tertiary">
              {m.settings_slack_paused_description()}
            </span>
          {/if}
        </Label>
        <div class="grow"></div>
        <DelayedCircleOutlineSpinner isLoading={$updateMutation.isPending}>
          <Switch
            id="slack-enabled"
            checked={installation.enabled}
            onclick={toggleEnabled}
          />
        </DelayedCircleOutlineSpinner>
      </div>
    {/if}
  </div>

  {#snippet action()}
    {#if available && installation}
      <Button
        type="secondary"
        loading={$deleteMutation.isPending}
        onClick={() => (confirmingUninstall = true)}
      >
        {m.settings_slack_uninstall_button()}
      </Button>
    {:else if available && installUrl}
      <Button type="primary" href={installUrl} preload={false}>
        {m.settings_slack_add_button()}
      </Button>
    {/if}
  {/snippet}
</SettingsContainer>

<AlertDialogConfirmation
  open={confirmingUninstall}
  onOpenChange={(open) => (confirmingUninstall = open)}
  title={m.settings_slack_uninstall_confirm_title()}
  description={m.settings_slack_uninstall_confirm_description({
    workspace: installation?.teamName ?? "",
  })}
  confirmLabel={m.settings_slack_uninstall_button()}
  confirmType="destructive"
  onConfirm={uninstall}
/>

<style lang="postcss">
  .details {
    @apply grid gap-x-4 gap-y-1;
    grid-template-columns: max-content 1fr;
  }
  .details dt {
    @apply text-fg-tertiary;
  }
  .details dd {
    @apply text-fg-secondary;
  }
  .notice {
    @apply rounded-sm px-3 py-2 bg-surface-subtle;
  }
  .notice.success {
    @apply text-fg-primary;
  }
  .notice.error {
    @apply text-red-600;
  }
</style>
