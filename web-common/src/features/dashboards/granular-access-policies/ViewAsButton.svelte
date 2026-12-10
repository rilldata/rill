<script lang="ts">
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import { updateDevJWT } from "@rilldata/web-common/features/dashboards/granular-access-policies/updateDevJWT";
  import { Chip } from "../../../components/chip";
  import Add from "../../../components/icons/Add.svelte";
  import CaretDownIcon from "../../../components/icons/CaretDownIcon.svelte";
  import Check from "../../../components/icons/Check.svelte";
  import EyeIcon from "../../../components/icons/EyeIcon.svelte";
  import Spacer from "../../../components/icons/Spacer.svelte";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { selectedMockUserStore } from "./stores";
  import { useMockUsers, type MockUser } from "./useMockUsers";
  import type { CreateQueryResult } from "@tanstack/svelte-query";
  import type { ConnectError } from "@connectrpc/connect";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { getFileHref } from "@rilldata/web-common/layout/navigation/editor-routing";
  import { escapeHtml } from "@rilldata/web-common/lib/i18n";

  let {
    devJWTUpdater = updateDevJWT,
    mockUsersQuery,
  }: {
    devJWTUpdater?: typeof updateDevJWT;
    // For callers whose client loses access to rill.yaml while viewing as a mock user
    mockUsersQuery?: CreateQueryResult<MockUser[], ConnectError>;
  } = $props();

  let viewAsMenuOpen = $state(false);
  let open = $state(false);

  const client = useRuntimeClient();

  let mockUsers = $derived(mockUsersQuery ?? useMockUsers(client));
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      {#if $selectedMockUserStore === null}
        <button
          {...props}
          class="px-3 py-1.5 rounded flex flex-row gap-x-2 hover:bg-surface-hover items-center"
        >
          <EyeIcon size={"16px"} />
          <div class="flex items-center gap-x-1">
            <span>{m.dashboard_view_as()}</span><CaretDownIcon />
          </div>
        </button>
      {:else}
        <button {...props} class="appearance-none border-0 bg-transparent p-0">
          <Chip
            removable
            slideDuration={0}
            active={viewAsMenuOpen}
            removeTooltipText={m.dashboard_clear_view()}
            onRemove={() => {
              devJWTUpdater(queryClient, client, null);
            }}
          >
            <div slot="body">
              {@html m.dashboard_viewing_as({
                email: escapeHtml($selectedMockUserStore.email ?? ""),
              })}
            </div>
          </Chip>
        </button>
      {/if}
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="start">
    {#if !$mockUsers.data || $mockUsers.data?.length === 0}
      <DropdownMenu.Item disabled
        >{m.dashboard_no_mock_users()}</DropdownMenu.Item
      >
    {:else if $mockUsers.data?.length > 0}
      {#each $mockUsers.data as user (user?.email)}
        <DropdownMenu.Item
          onclick={() => {
            devJWTUpdater(queryClient, client, user);
          }}
          class="flex gap-x-2 items-center"
        >
          {#if $selectedMockUserStore?.email === user?.email}
            <Check size="16px" />
          {:else}
            <Spacer size="16px" />
          {/if}

          {user.email}
        </DropdownMenu.Item>
      {/each}
    {/if}
    <DropdownMenu.Separator />
    <DropdownMenu.Item
      href={`${getFileHref("/rill.yaml")}?addMockUser=true`}
      class="flex gap-x-2 items-center font-normal"
    >
      <Add size="16px" />
      {m.dashboard_add_mock_user()}
    </DropdownMenu.Item>
  </DropdownMenu.Content>
</DropdownMenu.Root>
