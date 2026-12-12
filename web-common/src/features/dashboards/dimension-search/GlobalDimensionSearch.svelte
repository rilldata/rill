<script lang="ts">
  import { Button } from "@rilldata/web-common/components/button";
  import Cancel from "@rilldata/web-common/components/icons/Cancel.svelte";
  import SearchIcon from "@rilldata/web-common/components/icons/Search.svelte";
  import { Search } from "@rilldata/web-common/components/search";
  import GlobalDimensionSearchResults from "@rilldata/web-common/features/dashboards/dimension-search/GlobalDimensionSearchResults.svelte";
  import { DashboardShortcutAction } from "../shortcuts/dashboard-shortcuts";
  import { slideRight } from "@rilldata/web-common/lib/transitions";
  import { tick } from "svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  const shortcutDataAttributes = {
    "data-dashboard-shortcut":
      DashboardShortcutAction.OpenGlobalDimensionSearch,
  };

  let searchContainer: HTMLDivElement;
  let searchField: HTMLDivElement;
  let searchBarOpen = false;
  let searchText = "";

  async function openSearch() {
    searchBarOpen = true;
    await tick();
    if (searchBarOpen) searchField?.querySelector("input")?.focus();
  }

  function reset() {
    searchBarOpen = false;
  }

  async function closeSearch() {
    reset();
    await tick();
    if (!searchBarOpen) {
      searchContainer
        ?.querySelector<HTMLButtonElement>(
          ":scope > button[data-dashboard-shortcut]",
        )
        ?.focus();
    }
  }

  let submittedSearchText = "";
  let searchResultsOpen = false;
  function onSubmit() {
    submittedSearchText = searchText;
    searchResultsOpen = true;
  }
</script>

<div bind:this={searchContainer} class="relative flex flex-row">
  {#if searchBarOpen}
    <div
      bind:this={searchField}
      transition:slideRight={{}}
      class="flex items-center gap-x-2 pr-2 w-60 bg-surface-background border border-primary-300"
    >
      <Search
        bind:value={searchText}
        {onSubmit}
        placeholder={m.dashboard_search_dimensions()}
        label={m.dashboard_search_dimensions()}
        focusButtonDataAttributes={shortcutDataAttributes}
        autofocus={false}
        border={false}
        background={false}
      />
      <button
        type="button"
        class="text-fg-secondary"
        aria-label={m.common_close()}
        onclick={closeSearch}
      >
        <Cancel size="16px" />
      </button>
    </div>
  {:else}
    <Button
      class="flex items-center gap-x-2 p-1.5 text-fg-primary"
      label={m.dashboard_shortcut_open_global_dimension_search()}
      dataAttributes={shortcutDataAttributes}
      onClick={openSearch}
      type="secondary"
      compact
    >
      <SearchIcon size="16px" />
    </Button>
  {/if}

  <GlobalDimensionSearchResults
    searchText={submittedSearchText}
    onSelect={reset}
    bind:open={searchResultsOpen}
  />
</div>
