<script lang="ts">
  import {
    createAdminServiceListEmbedUserResources,
    type V1EmbedUser,
    type V1EmbedUserResource,
  } from "@rilldata/web-admin/client";
  import * as Dropdown from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import CaretUpIcon from "@rilldata/web-common/components/icons/CaretUpIcon.svelte";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let {
    organization,
    project,
    user,
  }: { organization: string; project: string; user: V1EmbedUser } = $props();

  let open = $state(false);

  let total = $derived(
    (user.reportsCount ?? 0) +
      (user.alertsCount ?? 0) +
      (user.canvasesCount ?? 0) +
      (user.bookmarksCount ?? 0),
  );

  // Only load the resources once the dropdown is opened.
  let resourcesQuery = $derived(
    createAdminServiceListEmbedUserResources(
      organization,
      project,
      user.id ?? "",
      { query: { enabled: open && !!user.id } },
    ),
  );
  let resources = $derived($resourcesQuery.data?.resources ?? []);
  let bookmarks = $derived($resourcesQuery.data?.bookmarks ?? []);

  let sections = $derived(
    [
      {
        label: m.embed_users_reports(),
        items: resources.filter((r) => r.kind === ResourceKind.Report),
      },
      {
        label: m.embed_users_alerts(),
        items: resources.filter((r) => r.kind === ResourceKind.Alert),
      },
      {
        label: m.embed_users_canvases(),
        items: resources.filter((r) => r.kind === ResourceKind.Canvas),
      },
    ].filter((s) => s.items.length > 0),
  );

  function resourceHref(resource: V1EmbedUserResource) {
    const base = `/${organization}/${project}/-`;
    switch (resource.kind) {
      case ResourceKind.Report:
        return `${base}/reports/${resource.name}`;
      case ResourceKind.Alert:
        return `${base}/alerts/${resource.name}`;
      case ResourceKind.Canvas:
        return `${base}/personal/${resource.name}`;
      default:
        return undefined;
    }
  }
</script>

{#if user.deleting}
  <!-- The resources of a user that is being deleted can't be listed. -->
  <div class="px-2 py-1 text-fg-secondary">
    {m.embed_users_resource_count({ count: total })}
  </div>
{:else if total > 0}
  <Dropdown.Root bind:open>
    <Dropdown.Trigger
      class={[
        "flex flex-row gap-1 items-center rounded-sm px-2 py-1",
        open ? "bg-gray-200" : "hover:bg-surface-hover",
      ]}
    >
      <span>{m.embed_users_resource_count({ count: total })}</span>
      {#if open}
        <CaretUpIcon size="12px" />
      {:else}
        <CaretDownIcon size="12px" />
      {/if}
    </Dropdown.Trigger>
    <Dropdown.Content align="start" class="max-h-80 overflow-y-auto">
      {#if $resourcesQuery.isPending}
        <div class="px-2 py-1 text-fg-secondary">{m.common_loading()}</div>
      {:else if $resourcesQuery.isError}
        <div class="px-2 py-1 text-red-500">
          {m.embed_users_resources_error()}
        </div>
      {:else}
        <!-- Labels are group headings, so each section must be a Dropdown.Group. -->
        {#each sections as section (section.label)}
          <Dropdown.Group>
            <Dropdown.Label>{section.label}</Dropdown.Label>
            {#each section.items as resource (resource.name)}
              <Dropdown.Item href={resourceHref(resource)}>
                {resource.displayName || resource.name}
              </Dropdown.Item>
            {/each}
          </Dropdown.Group>
        {/each}
        {#if bookmarks.length > 0}
          <Dropdown.Group>
            <Dropdown.Label>{m.embed_users_bookmarks()}</Dropdown.Label>
            {#each bookmarks as bookmark (bookmark.id)}
              <div class="px-2 py-1 text-sm">
                {bookmark.displayName}
                <span class="text-fg-secondary">
                  · {bookmark.resourceName}
                </span>
              </div>
            {/each}
          </Dropdown.Group>
        {/if}
      {/if}
    </Dropdown.Content>
  </Dropdown.Root>
{:else}
  <div class="px-2 py-1 text-fg-secondary">
    {m.embed_users_no_resources()}
  </div>
{/if}
