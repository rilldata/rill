<!--
  The notification template of a report or alert, for their pages.
  It's hidden unless the notification_templates flag is on and the report or alert has a template or the project has one for the kind.
-->
<script lang="ts">
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import {
    hasTemplatesFor,
    type NotifiedKind,
  } from "@rilldata/web-common/features/notification-templates/template-options";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import MetadataLabel from "./MetadataLabel.svelte";
  import MetadataValue from "./MetadataValue.svelte";

  let {
    kind,
    template,
  }: {
    kind: NotifiedKind;
    /** Name of the template in the report's or alert's spec; empty for Rill's standard design. */
    template: string;
  } = $props();

  const { notificationTemplates } = featureFlags;
  const templatesQuery = useFilteredResources(
    useRuntimeClient(),
    ResourceKind.NotificationTemplate,
  );

  let templates = $derived($templatesQuery.data ?? []);
  let spec = $derived(
    templates.find((r) => r.meta?.name?.name === template)?.notificationTemplate
      ?.state?.validSpec,
  );
  // A template without a valid version, or that doesn't apply to the kind, isn't used, like one that no longer exists.
  let usable = $derived(
    !!spec &&
      (kind === "report" ? !!spec.appliesToReports : !!spec.appliesToAlerts),
  );
  let isDefault = $derived(
    kind === "report" ? !!spec?.defaultForReports : !!spec?.defaultForAlerts,
  );
  let label = $derived(
    !template
      ? m.notification_template_option_standard()
      : spec?.displayName || template,
  );
  let visible = $derived(
    $notificationTemplates &&
      $templatesQuery.isSuccess &&
      (!!template || hasTemplatesFor(templates, kind)),
  );
</script>

{#if visible}
  <div class="flex flex-col gap-y-3" data-testid="notification-template">
    <MetadataLabel>{m.notification_template_metadata_label()}</MetadataLabel>
    <MetadataValue>
      {isDefault
        ? m.notification_template_option_project_default({ name: label })
        : label}
      {#if spec?.sender?.fromName}
        <span class="text-fg-secondary font-normal">
          · {spec.sender.fromName}
        </span>
      {/if}
    </MetadataValue>
    {#if template && !usable}
      <div class="text-sm text-yellow-700 max-w-[320px]">
        {m.notification_template_metadata_missing()}
      </div>
    {/if}
  </div>
{/if}
