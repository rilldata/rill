<script lang="ts">
  import {
    createAdminServiceListEmbedUserResources,
    type V1EmbedUser,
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

  type SectionItem = {
    key: string;
    label: string;
    description?: string;
    href?: string;
  };

  let sections = $derived(
    [
      {
        label: m.embed_users_reports(),
        items: resourceItems(ResourceKind.Report, "reports"),
      },
      {
        label: m.embed_users_alerts(),
        items: resourceItems(ResourceKind.Alert, "alerts"),
      },
      {
        label: m.embed_users_canvases(),
        // Admins can't open an embed user's personal canvas, so there's no link.
        items: resourceItems(ResourceKind.Canvas),
      },
      {
        label: m.embed_users_bookmarks(),
        items: bookmarks.map(
          (b): SectionItem => ({
            key: b.id ?? "",
            label: b.displayName ?? "",
            description: b.resourceName,
          }),
        ),
      },
    ].filter((s) => s.items.length > 0),
  );

  function resourceItems(kind: string, path?: string): SectionItem[] {
    return resources
      .filter((r) => r.kind === kind)
      .map((r) => ({
        key: r.name ?? "",
        label: r.displayName || (r.name ?? ""),
        href: path
          ? `/${organization}/${project}/-/${path}/${r.name}`
          : undefined,
      }));
  }
</script>

{#snippet itemContent(item: SectionItem)}
  <span>
    {item.label}
    {#if item.description}
      <span class="text-fg-secondary">· {item.description}</span>
    {/if}
  </span>
{/snippet}

{#if total === 0}
  <div class="px-2 py-1 text-fg-secondary">
    {m.embed_users_no_resources()}
  </div>
{:else if user.deleting}
  <!-- The resources of a user that is being deleted can't be listed. -->
  <div class="px-2 py-1 text-fg-secondary">
    {m.embed_users_resource_count({ count: total })}
  </div>
{:else}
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
            {#each section.items as item (item.key)}
              {#if item.href}
                <Dropdown.Item href={item.href}>
                  {@render itemContent(item)}
                </Dropdown.Item>
              {:else}
                <div class="px-2 py-1.5 text-xs">
                  {@render itemContent(item)}
                </div>
              {/if}
            {/each}
          </Dropdown.Group>
        {:else}
          <div class="px-2 py-1 text-fg-secondary">
            {m.embed_users_no_resources()}
          </div>
        {/each}
      {/if}
    </Dropdown.Content>
  </Dropdown.Root>
{/if}
