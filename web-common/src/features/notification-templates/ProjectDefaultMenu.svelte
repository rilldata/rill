<!--
  Menu in the template editor's header that makes the template the project's default for reports or alerts.
  Its button shows what the template is the default for, and each choice is saved to rill.yaml.
-->
<script lang="ts">
  import { Button } from "@rilldata/web-common/components/button";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { V1NotificationTemplateSpec } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { saveProjectDefault } from "./project-default";
  import {
    appliesTo,
    isDefaultFor,
    type NotifiedKind,
  } from "./template-options";

  let {
    templateName,
    spec,
  }: {
    templateName: string;
    spec: V1NotificationTemplateSpec | undefined;
  } = $props();

  const runtimeClient = useRuntimeClient();
  const templatesQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.NotificationTemplate,
  );

  const kindLabels: Record<NotifiedKind, () => string> = {
    report: m.notification_template_default_for_reports,
    alert: m.notification_template_default_for_alerts,
  };

  let saving = $state(false);

  let label = $derived(
    spec?.defaultForReports && spec?.defaultForAlerts
      ? m.notification_template_default_for_both()
      : spec?.defaultForReports
        ? m.notification_template_default_for_reports()
        : spec?.defaultForAlerts
          ? m.notification_template_default_for_alerts()
          : m.notification_template_set_default(),
  );

  // One choice for each kind the template applies to, with the template it would replace as the default.
  let choices = $derived(
    (["report", "alert"] as const)
      .filter((kind) => !!spec && appliesTo(spec, kind))
      .map((kind) => {
        const current = ($templatesQuery.data ?? []).find((r) => {
          const otherSpec = r.notificationTemplate?.spec;
          return (
            r.meta?.name?.name !== templateName &&
            !!otherSpec &&
            isDefaultFor(otherSpec, kind)
          );
        });
        return {
          kind,
          checked: !!spec && isDefaultFor(spec, kind),
          replaces: current
            ? current.notificationTemplate?.spec?.displayName ||
              current.meta?.name?.name ||
              ""
            : "",
        };
      }),
  );

  async function setDefault(kind: NotifiedKind, checked: boolean) {
    saving = true;
    try {
      await saveProjectDefault(
        runtimeClient,
        kind,
        checked ? templateName : "",
      );
    } catch (e) {
      eventBus.emit("notification", {
        message: m.notification_template_set_default_failed({
          error: e instanceof Error ? e.message : String(e),
        }),
        type: "error",
      });
    } finally {
      saving = false;
    }
  }
</script>

{#if choices.length > 0}
  <DropdownMenu.Root>
    <DropdownMenu.Trigger disabled={saving}>
      {#snippet child({ props })}
        <Button
          {...props}
          type="secondary"
          loading={saving}
          data-testid="notification-template-default"
        >
          {label}
          <CaretDownIcon />
        </Button>
      {/snippet}
    </DropdownMenu.Trigger>
    <DropdownMenu.Content align="end" class="w-64">
      <DropdownMenu.Group>
        <DropdownMenu.Label class="text-fg-secondary font-normal">
          {m.notification_template_default_menu_label()}
        </DropdownMenu.Label>
        {#each choices as choice (choice.kind)}
          <DropdownMenu.CheckboxItem
            checked={choice.checked}
            onCheckedChange={(checked: boolean) =>
              setDefault(choice.kind, checked)}
          >
            <div class="flex flex-col">
              <span>{kindLabels[choice.kind]()}</span>
              {#if choice.replaces && !choice.checked}
                <span class="text-fg-secondary">
                  {m.notification_template_default_replaces({
                    name: choice.replaces,
                  })}
                </span>
              {/if}
            </div>
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.Group>
    </DropdownMenu.Content>
  </DropdownMenu.Root>
{/if}
