<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import type { SearchableFilterSelectableGroup } from "@rilldata/web-common/components/searchable-filter-menu/SearchableFilterSelectableItem";
  import { matchSorter } from "match-sorter";
  import { PencilIcon } from "lucide-svelte";
  import Button from "../button/Button.svelte";
  import { Search } from "../search";

  const voidFn = () => {};
  let searchContainer: HTMLDivElement | null = null;

  function handleSearchKeydown(event: KeyboardEvent) {
    if (event.key === "Escape" || event.key === "Tab") return;
    event.stopPropagation();
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    event.preventDefault();
    const items = searchContainer
      ?.closest('[role="menu"]')
      ?.querySelectorAll<HTMLElement>(
        '[role="menuitem"]:not([data-disabled]), [role="menuitemcheckbox"]:not([data-disabled])',
      );
    if (!items?.length) return;
    items[event.key === "ArrowDown" ? 0 : items.length - 1]?.focus();
  }

  export let selectableGroups: SearchableFilterSelectableGroup[];
  export let selectedItems: string[][];
  export let allowMultiSelect = false;
  export let requireSelection = false;
  export let fadeUnselected = false;
  export let showXForSelected = false;
  export let showSelection = false;
  export let allowSelectAll = true;
  export let searchText = "";
  export let showHiddenSelectionsCount = false;
  export let side: "top" | "right" | "bottom" | "left" = "bottom";
  export let onSelect: (name: string) => void;
  export let onCloseAutoFocus: ((event: Event) => void) | undefined = undefined;
  export let onToggleSelectAll: () => void = voidFn;
  // When set, items flagged `ephemeral` get an edit button invoking this.
  export let onEditItem: ((name: string) => void) | undefined = undefined;

  $: allSelected = selectableGroups.every((g, i) => {
    return (
      selectedItems[i]?.length && g.items.length === selectedItems[i].length
    );
  });

  $: selectedCount = selectedItems.flat().length;

  $: singleSelection = selectedCount === 1;

  $: numSelectedShown = selectableGroups.reduce(
    (sel, { items }, groupIndex) => {
      return (
        sel +
        items.filter(({ name }) => selectedItems[groupIndex]?.includes(name))
          .length
      );
    },
    0,
  );

  $: numSelectedNotShown = selectedCount - numSelectedShown;

  $: filteredGroups = filterGroups(selectableGroups, searchText);

  function filterGroups(
    selectableGroups: SearchableFilterSelectableGroup[],

    searchText: string,
  ) {
    if (!searchText) return selectableGroups;

    return selectableGroups.map((group) => {
      return {
        ...group,
        items: matchSorter(group.items, searchText, { keys: ["label"] }),
      };
    });
  }
</script>

<DropdownMenu.Content
  {onCloseAutoFocus}
  align="start"
  {side}
  class="flex flex-col max-h-96 w-72 overflow-hidden p-0"
>
  <!-- Wraps so an action's full-width note can sit below the search. -->
  <div
    class="flex flex-wrap items-center gap-2 px-3 pt-3 pb-1"
    bind:this={searchContainer}
  >
    <div class="flex-1 min-w-[140px]">
      <Search
        onKeyDown={handleSearchKeydown}
        bind:value={searchText}
        label={m.common_search_list()}
        showBorderOnFocus={false}
      />
    </div>
    <slot name="action" />
  </div>

  <div class="flex flex-col flex-1 overflow-y-auto w-full h-fit pb-1">
    {#each filteredGroups as { name, label, items }, index (name)}
      <DropdownMenu.Group class="px-1">
        {#if filteredGroups.length > 1}
          <DropdownMenu.Label>
            {label ?? name}
          </DropdownMenu.Label>
        {/if}
        {#each items as { name, label, description, ephemeral } (name)}
          {@const selected = selectedItems[index]?.includes(name)}

          {#if allowMultiSelect || showSelection}
            <DropdownMenu.CheckboxItem
              checked={selected}
              {showXForSelected}
              closeOnSelect={!allowMultiSelect}
              class="text-xs cursor-pointer"
              disabled={requireSelection && singleSelection && selected}
              aria-disabled={requireSelection && singleSelection && selected}
              onCheckedChange={() => {
                if (requireSelection && singleSelection && selected) return;

                onSelect(name);
              }}
            >
              <span
                class="inline-flex items-center gap-x-1"
                class:text-fg-disabled={fadeUnselected &&
                  !selected &&
                  allowMultiSelect}
                title={description}
              >
                {#if label.length > 240}
                  {label.slice(0, 240)}...
                {:else}
                  {label}
                {/if}
                {#if ephemeral}
                  <span class="text-[10px] font-semibold italic">ƒx</span>
                {/if}
              </span>
              {#if ephemeral && onEditItem}
                <button
                  class="ml-auto flex-none text-fg-secondary hover:text-fg-primary"
                  type="button"
                  aria-label={m.dashboard_pivot_ephemeral_edit_title()}
                  onpointerdown={(e) => e.stopPropagation()}
                  onpointerup={(e) => e.stopPropagation()}
                  onclick={(e) => {
                    e.stopPropagation();
                    onEditItem?.(name);
                  }}
                >
                  <PencilIcon size="12px" />
                </button>
              {/if}
            </DropdownMenu.CheckboxItem>
          {:else}
            <DropdownMenu.Item
              class="text-xs cursor-pointer"
              disabled={requireSelection && singleSelection && selected}
              aria-disabled={requireSelection && singleSelection && selected}
              onclick={() => {
                if (requireSelection && singleSelection && selected) return;

                onSelect(name);
              }}
            >
              <span
                class="inline-flex items-center gap-x-1"
                title={description}
              >
                {#if label.length > 240}
                  {label.slice(0, 240)}...
                {:else}
                  {label}
                {/if}
                {#if ephemeral}
                  <span class="text-[10px] font-semibold italic">ƒx</span>
                {/if}
              </span>
              {#if ephemeral && onEditItem}
                <button
                  class="ml-auto flex-none text-fg-secondary hover:text-fg-primary"
                  type="button"
                  aria-label={m.dashboard_pivot_ephemeral_edit_title()}
                  onpointerdown={(e) => e.stopPropagation()}
                  onpointerup={(e) => e.stopPropagation()}
                  onclick={(e) => {
                    e.stopPropagation();
                    onEditItem?.(name);
                  }}
                >
                  <PencilIcon size="12px" />
                </button>
              {/if}
            </DropdownMenu.Item>
          {/if}
        {:else}
          <div
            data-testid="searchable-menu-no-results"
            class="text-fg-disabled text-center p-2 w-full"
          >
            {m.common_no_results()}
          </div>
        {/each}

        {#if index !== filteredGroups.length - 1}
          <DropdownMenu.Separator />
        {/if}
      </DropdownMenu.Group>
    {/each}
  </div>

  <!-- Items that follow the list whatever it holds, such as an action for the whole input. -->
  <slot name="after" />

  {#if allowSelectAll && allowMultiSelect}
    <footer>
      <Button onClick={onToggleSelectAll} type="tertiary">
        {#if allSelected}
          {m.common_deselect_all()}
        {:else}
          {m.common_select_all()}
        {/if}
      </Button>

      {#if numSelectedNotShown && showHiddenSelectionsCount}
        <div class="ui-label">
          {m.common_other_values_selected({ count: numSelectedNotShown })}
        </div>
      {/if}
    </footer>
  {/if}
</DropdownMenu.Content>

<style lang="postcss">
  footer {
    height: 42px;
    @apply border-t border-gray-300;
    @apply bg-gray-100;
    @apply flex flex-row flex-none items-center justify-end;
    @apply gap-x-2 p-2 px-3.5;
  }
</style>
