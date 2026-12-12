<script lang="ts">
  import { page } from "$app/stores";
  import {
    createAdminServiceDeleteEmbedUser,
    getAdminServiceListEmbedUsersInfiniteQueryKey,
    type V1EmbedUser,
  } from "@rilldata/web-admin/client";
  import EmbedUsersTable from "@rilldata/web-admin/features/embed-users/EmbedUsersTable.svelte";
  import { getEmbedUsersQueryOptions } from "@rilldata/web-admin/features/embed-users/selectors";
  import { AlertDialogConfirmation } from "@rilldata/web-common/components/alert-dialog";
  import { Button } from "@rilldata/web-common/components/button";
  import { Search } from "@rilldata/web-common/components/search";
  import RadixLarge from "@rilldata/web-common/components/typography/RadixLarge.svelte";
  import { debounce } from "@rilldata/web-common/lib/create-debouncer";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { createInfiniteQuery, useQueryClient } from "@tanstack/svelte-query";
  import { onDestroy } from "svelte";
  import { toStore } from "svelte/store";

  let organization = $derived($page.params.organization);
  let project = $derived($page.params.project);

  let searchText = $state("");
  let debouncedSearchText = $state("");
  const updateSearch = debounce((value: string) => {
    debouncedSearchText = value;
  }, 250);
  onDestroy(updateSearch.cancel);

  function setSearchText(value: string) {
    searchText = value;
    updateSearch(value);
  }

  // A store of the options keeps one query observer across searches, so the previous results stay visible while a new search loads.
  const usersQuery = createInfiniteQuery(
    toStore(() =>
      getEmbedUsersQueryOptions(organization, project, debouncedSearchText),
    ),
  );

  const queryClient = useQueryClient();
  const deleteEmbedUser = createAdminServiceDeleteEmbedUser();

  // The user to delete once confirmed. It's kept after the dialog closes, so the title doesn't change during the close animation.
  let userToDelete = $state.raw<V1EmbedUser | undefined>(undefined);
  let deleteDialogOpen = $state(false);

  function confirmDelete(user: V1EmbedUser) {
    userToDelete = user;
    deleteDialogOpen = true;
  }

  function confirmDeleteUser() {
    deleteDialogOpen = false;
    if (userToDelete) void deleteUser(userToDelete);
  }

  // Also retries a stuck deletion, since the API re-enqueues the job for a user that is already being deleted.
  async function deleteUser(user: V1EmbedUser) {
    if (!user.id) return;

    try {
      await $deleteEmbedUser.mutateAsync({
        org: organization,
        project,
        id: user.id,
      });
      eventBus.emit("notification", {
        message: m.embed_users_delete_started({
          user: user.externalUserId ?? "",
        }),
      });
    } catch {
      eventBus.emit("notification", {
        message: m.embed_users_delete_error(),
        type: "error",
      });
    }

    // Refetch even on failure, since the user may have been marked as deleting before the error.
    await queryClient.invalidateQueries({
      queryKey: getAdminServiceListEmbedUsersInfiniteQueryKey(
        organization,
        project,
      ),
    });
  }
</script>

<div class="flex flex-col gap-3 w-full overflow-hidden">
  <div class="flex flex-col">
    <RadixLarge>{m.embed_users_page_title()}</RadixLarge>
    <p class="text-sm text-fg-tertiary font-medium">
      {m.embed_users_page_description()}
      <a
        href="https://docs.rilldata.com/developers/embed/iframe"
        target="_blank"
        rel="noopener noreferrer"
        class="text-primary-600 hover:text-primary-700 active:text-primary-800"
      >
        {m.embed_users_learn_more()}
      </a>
    </p>
  </div>
  {#if $usersQuery.isError}
    <div class="flex flex-row items-center gap-x-3">
      <span class="grow text-red-500">{m.embed_users_error_loading()}</span>
      <Button
        type="secondary"
        loading={$usersQuery.isFetching}
        onClick={() => $usersQuery.refetch()}
      >
        {m.common_retry()}
      </Button>
    </div>
  {/if}
  <Search
    bind:value={() => searchText, setSearchText}
    placeholder={m.embed_users_search_placeholder()}
    large
    autofocus={false}
    showBorderOnFocus={false}
  />
  <!-- Without data, a failed request would render as an empty table, which reads as the project having no users. -->
  {#if !$usersQuery.isError || $usersQuery.data}
    <EmbedUsersTable
      {organization}
      {project}
      usersQuery={$usersQuery}
      isSearchPending={searchText !== debouncedSearchText}
      scrollToTopTrigger={debouncedSearchText}
      onDelete={confirmDelete}
      onRetryDelete={deleteUser}
    />
  {/if}
</div>

<AlertDialogConfirmation
  open={deleteDialogOpen}
  onOpenChange={(open) => (deleteDialogOpen = open)}
  title={m.embed_users_delete_title({
    user: userToDelete?.externalUserId ?? "",
  })}
  description={m.embed_users_delete_description()}
  confirmLabel={m.common_delete()}
  confirmType="destructive"
  onConfirm={confirmDeleteUser}
/>
