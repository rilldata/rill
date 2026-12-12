<script lang="ts">
  import DraggableList from "@rilldata/web-common/components/draggable-list";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import DragHandle from "@rilldata/web-common/components/icons/DragHandle.svelte";
  import EyeIcon from "@rilldata/web-common/components/icons/Eye.svelte";
  import EyeOffIcon from "@rilldata/web-common/components/icons/EyeInvisible.svelte";
  import * as Popover from "@rilldata/web-common/components/popover";
  import type {
    MetricsViewSpecDimension,
    MetricsViewSpecMeasure,
  } from "@rilldata/web-common/runtime-client";
  import * as Tooltip from "@rilldata/web-common/components/tooltip-v2";
  import Resizer from "@rilldata/web-common/layout/Resizer.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { Button } from "../button";
  import Search from "../search/Search.svelte";
  import DashboardMetricsItemLabel from "./DashboardMetricsItemLabel.svelte";
  import DashboardMetricsTagRow from "./DashboardMetricsTagRow.svelte";
  import TagFilterBanner from "./TagFilterBanner.svelte";
  import {
    exploreTagColumnWidth,
    TAG_COLUMN,
  } from "@rilldata/web-common/features/dashboards/workspace/dashboard-layout-store";
  import {
    applyHideAllInTag,
    applyOnlyShowTag,
    applyShowAllInTag,
    computeTagVisibility,
    type TagIndex,
  } from "./tag-utils";
  import { DashboardShortcutAction } from "@rilldata/web-common/features/dashboards/shortcuts/dashboard-shortcuts";

  import { tick } from "svelte";

  type PickerColumn = "items" | "tags";
  type SelectableItem = MetricsViewSpecMeasure | MetricsViewSpecDimension;

  export let selectedItems: string[];
  export let allItems: SelectableItem[] = [];
  export let tagIndex: TagIndex;
  export let type: "measure" | "dimension" = "measure";
  // ephemeral measures: marks their rows with an fx icon; their
  // description tooltip carries the calculation.
  export let ephemeralNames: Set<string> = new Set();
  // When set, ephemeral rows get an edit button that closes the menu and
  // invokes this with the measure name.
  export let onEditEphemeral: ((name: string) => void) | undefined = undefined;
  export let onSelectedChange: (items: string[]) => void;

  let pickerElement: HTMLDivElement | null = null;
  function editEphemeral(e: Event, name: string) {
    e.stopPropagation();
    active = false;
    onEditEphemeral?.(name);
  }

  let searchText = "";

  function pickerTargets(column: PickerColumn, section?: string) {
    return Array.from(
      pickerElement?.querySelectorAll<HTMLButtonElement>(
        `[data-picker-column="${column}"]${section ? `[data-picker-section="${section}"]` : ""}`,
      ) ?? [],
    );
  }

  function focusPickerTarget(
    column: PickerColumn,
    index: number,
    section?: string,
  ) {
    const targets = pickerTargets(column, section);
    const target = targets[Math.max(0, Math.min(index, targets.length - 1))];
    target?.focus();
    target?.scrollIntoView({ block: "nearest" });
  }

  async function handlePickerKeydown(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.ctrlKey ||
      event.metaKey ||
      event.altKey
    )
      return;
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;
    const search = pickerElement?.querySelector<HTMLInputElement>(
      'input[role="textbox"]',
    );
    if (target === search) {
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
      event.preventDefault();
      event.stopPropagation();
      const column = pickerTargets("items").length ? "items" : "tags";
      focusPickerTarget(
        column,
        event.key === "ArrowDown" ? 0 : pickerTargets(column).length - 1,
      );
      return;
    }

    const button = target.closest<HTMLButtonElement>("[data-picker-column]");
    const column = button?.dataset.pickerColumn;
    if (!button || (column !== "items" && column !== "tags")) return;
    const index = pickerTargets(column).indexOf(button);
    const section = button.dataset.pickerSection;
    const otherSection = section === "shown" ? "hidden" : "shown";
    if (
      ["ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Tab"].includes(
        event.key,
      )
    ) {
      if (
        event.key === "Tab" &&
        (column !== "items" || !pickerTargets("items", otherSection).length)
      )
        return;
      event.preventDefault();
      event.stopPropagation();
      if (event.key === "ArrowUp" && index === 0) search?.focus();
      else if (event.key === "ArrowUp") focusPickerTarget(column, index - 1);
      else if (event.key === "ArrowDown") focusPickerTarget(column, index + 1);
      else if (
        column === "items" &&
        (event.key === "Tab" ||
          (event.key === "ArrowRight" && section === "shown") ||
          (event.key === "ArrowLeft" && section === "hidden"))
      )
        focusPickerTarget("items", 0, otherSection);
      else if (event.key === "ArrowLeft" && column === "items")
        focusPickerTarget("tags", index);
      else if (event.key === "ArrowRight" && column === "tags")
        focusPickerTarget("items", index);
    } else if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      event.stopPropagation();
      const id = button.dataset.pickerId;
      const sectionIndex = pickerTargets(column, section).indexOf(button);
      button.click();
      await tick();
      const movedItem = pickerTargets(column).find(
        (item) => item.dataset.pickerId === id,
      );
      if (column === "items" && movedItem?.dataset.pickerSection !== section) {
        const remaining = pickerTargets(column, section);
        if (remaining.length) focusPickerTarget(column, sectionIndex, section);
        else movedItem?.focus();
      } else movedItem?.focus();
    }
  }
  let active = false;
  let selectedTag: string | null = null;
  // Rendered width of the auto-sized tags column; seeds the resizer until the
  // user drags it to an explicit width.
  let tagsColMeasured: number = TAG_COLUMN.explore.MIN;

  const toggleButtonBaseClass =
    "flex h-[26px] w-[42px] items-center justify-center rounded-sm text-icon-muted focus-visible:outline-none transition-colors hover:bg-surface-hover hover:text-fg-primary active:bg-gray-300 disabled:text-gray-300 disabled:cursor-not-allowed";

  $: allItemsMap = new Map(allItems.map((item) => [item.name, item]));
  $: numAvailable = allItems?.length ?? 0;
  $: numShown = selectedItems?.filter((x) => x).length ?? 0;
  $: buttonLabel =
    numAvailable === numShown
      ? type === "measure"
        ? m.explore_all_measures()
        : m.explore_all_dimensions()
      : type === "measure"
        ? m.explore_measures_count({
            count: String(numShown),
            total: String(numAvailable),
          })
        : m.explore_dimensions_count({
            count: String(numShown),
            total: String(numAvailable),
          });
  $: tooltipText =
    type === "measure"
      ? m.explore_choose_measures()
      : m.explore_choose_dimensions();

  $: tags = tagIndex.tags;

  $: hasTags = tags.length > 0;
  $: visibleSet = new Set(selectedItems.filter((id) => id));
  $: searchActive = searchText.trim().length > 0;
  $: filterActive = !!selectedTag;
  $: dragEnabled = !searchActive && !filterActive;

  $: filteredTags = searchActive
    ? tags.filter((t) =>
        t.name.toLowerCase().includes(searchText.trim().toLowerCase()),
      )
    : tags;

  // Items visible in the right column, filtered by the selected tag if any.
  $: itemsForRightColumn = filterActive
    ? (tagIndex.itemsByTag.get(selectedTag!) ?? [])
    : allItems;

  // Reset all transient state whenever the popover closes.
  $: if (!active) {
    selectedTag = null;
    searchText = "";
  }

  // If the active tag disappears (e.g. spec changes), drop the filter.
  $: if (selectedTag && !tags.some((t) => t.name === selectedTag)) {
    selectedTag = null;
  }

  function handleSelectedReorder(data: {
    items: Array<{ id: string }>;
    fromIndex: number;
    toIndex: number;
  }) {
    onSelectedChange(data.items.map((item) => item.id));
  }

  function handleHiddenItemClick(data: { item: { id: string } }) {
    onSelectedChange([...selectedItems, data.item.id]);
  }

  function removeSelectedItem(id: string) {
    if (selectedItems.length <= 1) return;
    onSelectedChange(selectedItems.filter((i) => i !== id));
  }

  function showAllItems() {
    onSelectedChange(allItems.map((item) => item.name ?? "").filter(Boolean));
  }

  function hideAllItems() {
    onSelectedChange([selectedItems[0]]);
  }

  function showAllInTag(tagName: string) {
    onSelectedChange(applyShowAllInTag(selectedItems, tagIndex, tagName));
  }

  function hideAllInTag(tagName: string) {
    onSelectedChange(applyHideAllInTag(selectedItems, tagIndex, tagName));
  }

  function showOnlyTag(tagName: string) {
    onSelectedChange(applyOnlyShowTag(selectedItems, tagIndex, tagName));
  }

  function toggleTagFilter(tagName: string) {
    selectedTag = selectedTag === tagName ? null : tagName;
  }

  function clearTagFilter() {
    selectedTag = null;
  }
</script>

<Popover.Root bind:open={active}>
  <Popover.Trigger>
    {#snippet child({ props })}
      <Button
        {...props}
        type="text"
        theme
        label={tooltipText}
        dataAttributes={{
          "data-dashboard-shortcut":
            type === "measure"
              ? DashboardShortcutAction.OpenMetricPicker
              : DashboardShortcutAction.OpenDimensionPicker,
        }}
      >
        <div class="flex items-center gap-x-0.5 px-1">
          <strong>{buttonLabel}</strong>
          <span class="transition-transform" class:-rotate-180={active}>
            <CaretDownIcon />
          </span>
        </div>
      </Button>
    {/snippet}
  </Popover.Trigger>
  <Popover.Content
    class={hasTags
      ? "p-0 z-popover text-fg-primary w-[600px]"
      : $$slots.action
        ? "p-0 z-popover text-fg-primary min-w-[340px]"
        : "p-0 z-popover text-fg-primary"}
    align="start"
    strategy="absolute"
    overflowY="auto"
    overflowX="hidden"
    minHeight="100px"
    onOpenAutoFocus={(event) => {
      event.preventDefault();
      pickerElement
        ?.querySelector<HTMLInputElement>('input[role="textbox"]')
        ?.focus();
    }}
  >
    <div
      class="flex flex-col"
      data-dashboard-picker
      role="presentation"
      bind:this={pickerElement}
      onkeydown={handlePickerKeydown}
    >
      <!-- Wraps so an action's full-width note can sit below the search. -->
      <div
        class="flex flex-wrap items-center gap-2 px-3 pt-3 pb-2 border-b border-border"
      >
        <div class="flex-1 min-w-[140px]">
          <Search
            autofocus={false}
            onKeyDown={handlePickerKeydown}
            bind:value={searchText}
            label={m.explore_search_list()}
            placeholder={hasTags
              ? type === "measure"
                ? m.explore_search_measures_or_tags()
                : m.explore_search_dimensions_or_tags()
              : type === "measure"
                ? m.explore_search_measures()
                : m.explore_search_dimensions()}
            showBorderOnFocus={false}
          />
        </div>
        <slot name="action" close={() => (active = false)} />
      </div>

      <div class="flex flex-row" class:divide-x={hasTags}>
        {#if hasTags}
          <!-- Left column: tags. Auto-fits to content (capped) until the user
               drags the divider to an explicit width. -->
          <div
            class="flex flex-col flex-none p-1.5 relative"
            data-testid="tags-section"
            bind:clientWidth={tagsColMeasured}
            style="width: {$exploreTagColumnWidth !== null
              ? `${$exploreTagColumnWidth}px`
              : 'fit-content'}; min-width: {TAG_COLUMN.explore
              .MIN}px; max-width: {$exploreTagColumnWidth !== null
              ? TAG_COLUMN.explore.DRAG_MAX
              : TAG_COLUMN.explore.CAP}px;"
          >
            <Resizer
              direction="EW"
              side="right"
              min={TAG_COLUMN.explore.MIN}
              max={TAG_COLUMN.explore.DRAG_MAX}
              basis={0}
              dimension={$exploreTagColumnWidth ?? tagsColMeasured}
              onUpdate={(d) => exploreTagColumnWidth.set(d === 0 ? null : d)}
            />
            <h3
              class="uppercase font-semibold text-[11px] text-fg-secondary px-2 pt-1 pb-1"
            >
              {m.explore_tags()}
            </h3>
            {#if filteredTags.length === 0}
              <div class="px-2 py-2 text-xs text-fg-secondary">
                {m.explore_no_matching_tags()}
              </div>
            {:else}
              {#each filteredTags as tag (tag.name)}
                <DashboardMetricsTagRow
                  {tag}
                  visibility={computeTagVisibility(
                    tagIndex,
                    visibleSet,
                    tag.name,
                  )}
                  selected={selectedTag === tag.name}
                  onSelect={() => toggleTagFilter(tag.name)}
                  onShowAll={() => showAllInTag(tag.name)}
                  onHideAll={() => hideAllInTag(tag.name)}
                  onShowOnly={() => showOnlyTag(tag.name)}
                />
              {/each}
            {/if}
          </div>
        {/if}

        <!-- Right column: shown/hidden lists. A min width keeps the list usable
             as the tags column is dragged wider within the fixed-width popover. -->
        <div
          class="flex flex-col flex-1 {hasTags ? 'min-w-[240px]' : 'min-w-0'}"
        >
          {#if filterActive && selectedTag}
            <TagFilterBanner tagName={selectedTag} onClear={clearTagFilter} />
          {/if}

          {#key selectedTag}
            {@const shownFiltered = selectedItems
              .filter((id) => id)
              .filter((id) => {
                if (!filterActive) return true;
                const data = allItemsMap.get(id);
                return data?.tags?.includes(selectedTag!) ?? false;
              })
              .map((id) => ({
                id,
                displayName: allItemsMap.get(id)?.displayName ?? id,
              }))}
            {@const hiddenFiltered = itemsForRightColumn
              .map((i) => i.name)
              .filter((id): id is string => !!id && !selectedItems.includes(id))
              .map((id) => ({
                id,
                displayName: allItemsMap.get(id)?.displayName ?? id,
              }))}

            <!-- Shown items -->
            <div class="p-1.5" data-testid="shown-section">
              <DraggableList
                items={shownFiltered}
                bind:searchValue={searchText}
                minHeight="auto"
                maxHeight="300px"
                draggable={dragEnabled}
                onReorder={handleSelectedReorder}
              >
                {#snippet header()}
                  <div
                    class="flex-none flex w-full py-1.5 pb-1 justify-between px-2 sticky top-0 from-popover from-80% to-transparent bg-gradient-to-b z-10"
                  >
                    <h3
                      class="uppercase font-semibold text-[11px] text-fg-secondary"
                    >
                      {type === "measure"
                        ? m.explore_shown_measures()
                        : m.explore_shown_dimensions()}
                    </h3>
                    {#if shownFiltered.length > 1 && !filterActive}
                      <button
                        class="text-theme-500 pointer-events-auto hover:text-theme-600 font-medium text-xs"
                        onclick={hideAllItems}
                      >
                        {m.explore_hide_all()}
                      </button>
                    {/if}
                  </div>
                {/snippet}

                {#snippet empty()}
                  {searchActive && hasTags && filteredTags.length === 0
                    ? type === "measure"
                      ? m.explore_no_measures_or_tags()
                      : m.explore_no_dimensions_or_tags()
                    : filterActive
                      ? type === "measure"
                        ? m.explore_no_measures_from_tag()
                        : m.explore_no_dimensions_from_tag()
                      : searchActive
                        ? type === "measure"
                          ? m.explore_no_matching_measures_shown()
                          : m.explore_no_matching_dimensions_shown()
                        : type === "measure"
                          ? m.explore_no_measures_shown()
                          : m.explore_no_dimensions_shown()}
                {/snippet}

                {#snippet item({ item })}
                  {@const itemData = allItemsMap.get(item.id)}
                  {@const displayName =
                    itemData?.displayName ??
                    (type === "measure"
                      ? m.explore_unknown_measure()
                      : m.explore_unknown_dimension())}
                  <div
                    class="w-full flex gap-x-1 items-center py-1 rounded-sm focus-within:bg-popover-accent focus-within:ring-2 focus-within:ring-inset focus-within:ring-theme-500"
                  >
                    {#if itemData?.description || selectedItems.length === 1}
                      <Tooltip.Root delayDuration={200}>
                        <Tooltip.Trigger
                          class="w-full flex gap-x-1 items-center"
                        >
                          {#if dragEnabled}
                            <DragHandle
                              size="16px"
                              className="fill-icon pointer-events-none"
                            />
                          {/if}
                          <DashboardMetricsItemLabel
                            {displayName}
                            class="text-fg-primary"
                            ephemeral={ephemeralNames.has(item.id)}
                            onEdit={onEditEphemeral
                              ? (e) => editEphemeral(e, item.id)
                              : undefined}
                            buttonClass={toggleButtonBaseClass}
                          />
                          <button
                            class="{toggleButtonBaseClass} ml-auto"
                            data-picker-column="items"
                            data-picker-section="shown"
                            data-picker-id={item.id}
                            onclick={(e) => {
                              e.stopPropagation();
                              removeSelectedItem(item.id);
                            }}
                            onmousedown={(e) => e.stopPropagation()}
                            aria-disabled={selectedItems.length === 1}
                            class:pointer-events-none={selectedItems.length ===
                              1}
                            class:opacity-50={selectedItems.length === 1}
                            aria-label={m.explore_hide_item({
                              name: displayName,
                            })}
                            data-testid="toggle-visibility-button"
                            type="button"
                          >
                            <EyeIcon size="18px" color="currentColor" />
                          </button>
                        </Tooltip.Trigger>
                        <Tooltip.Content
                          side="right"
                          sideOffset={18}
                          class="bg-popover text-fg-primary z-popover"
                        >
                          {#if selectedItems.length === 1}
                            {type === "measure"
                              ? m.explore_must_show_one_measure()
                              : m.explore_must_show_one_dimension()}
                          {:else}
                            {itemData?.description}
                          {/if}
                        </Tooltip.Content>
                      </Tooltip.Root>
                    {:else}
                      {#if dragEnabled}
                        <DragHandle
                          size="16px"
                          className="fill-icon pointer-events-none"
                        />
                      {/if}
                      <DashboardMetricsItemLabel
                        {displayName}
                        ephemeral={ephemeralNames.has(item.id)}
                        onEdit={onEditEphemeral
                          ? (e) => editEphemeral(e, item.id)
                          : undefined}
                        buttonClass={toggleButtonBaseClass}
                      />
                      <button
                        class="{toggleButtonBaseClass} ml-auto"
                        data-picker-column="items"
                        data-picker-section="shown"
                        data-picker-id={item.id}
                        onclick={(e) => {
                          e.stopPropagation();
                          removeSelectedItem(item.id);
                        }}
                        onmousedown={(e) => e.stopPropagation()}
                        aria-disabled={selectedItems.length === 1}
                        class:pointer-events-none={selectedItems.length === 1}
                        class:opacity-50={selectedItems.length === 1}
                        aria-label={m.explore_hide_item({ name: displayName })}
                        type="button"
                      >
                        <EyeIcon size="18px" color="currentColor" />
                      </button>
                    {/if}
                  </div>
                {/snippet}
              </DraggableList>
            </div>

            <!-- Hidden items -->
            {#if hiddenFiltered.length > 0}
              <span class="flex-none h-px bg-border w-full"></span>
              <div class="p-1.5">
                <DraggableList
                  items={hiddenFiltered}
                  bind:searchValue={searchText}
                  minHeight="auto"
                  maxHeight="200px"
                  draggable={false}
                >
                  {#snippet header()}
                    <div
                      class="flex-none flex py-1.5 pb-1 justify-between px-2 sticky top-0 from-popover from-80% to-transparent bg-gradient-to-b"
                    >
                      <h3
                        class="uppercase text-[11px] font-semibold text-fg-secondary"
                      >
                        {type === "measure"
                          ? m.explore_hidden_measures()
                          : m.explore_hidden_dimensions()}
                      </h3>
                      {#if !filterActive}
                        <button
                          class="pointer-events-auto text-theme-500 text-xs font-medium hover:text-theme-600"
                          onclick={showAllItems}
                        >
                          {m.explore_show_all()}
                        </button>
                      {:else}
                        <button
                          class="pointer-events-auto text-theme-500 text-xs font-medium hover:text-theme-600"
                          onclick={() => showAllInTag(selectedTag!)}
                        >
                          {m.explore_show_all_in_tag()}
                        </button>
                      {/if}
                    </div>
                  {/snippet}

                  {#snippet empty()}
                    {searchActive
                      ? type === "measure"
                        ? m.explore_no_matching_hidden_measures()
                        : m.explore_no_matching_hidden_dimensions()
                      : type === "measure"
                        ? m.explore_no_hidden_measures()
                        : m.explore_no_hidden_dimensions()}
                  {/snippet}

                  {#snippet item({ item })}
                    {@const itemData = allItemsMap.get(item.id)}
                    {@const displayName =
                      itemData?.displayName ??
                      (type === "measure"
                        ? m.explore_unknown_measure()
                        : m.explore_unknown_dimension())}
                    <div
                      class="w-full flex gap-x-1 justify-between items-center py-1 rounded-sm focus-within:bg-popover-accent focus-within:ring-2 focus-within:ring-inset focus-within:ring-theme-500"
                    >
                      {#if itemData?.description}
                        <Tooltip.Root delayDuration={200}>
                          <Tooltip.Trigger
                            class="w-full flex gap-x-1 justify-between items-center"
                          >
                            <DashboardMetricsItemLabel
                              {displayName}
                              ephemeral={ephemeralNames.has(item.id)}
                              onEdit={onEditEphemeral
                                ? (e) => editEphemeral(e, item.id)
                                : undefined}
                              buttonClass={toggleButtonBaseClass}
                            />
                            <button
                              class="{toggleButtonBaseClass} ml-auto"
                              data-picker-column="items"
                              data-picker-section="hidden"
                              data-picker-id={item.id}
                              onclick={(e) => {
                                e.stopPropagation();
                                handleHiddenItemClick({ item });
                              }}
                              aria-label={m.explore_show_item({
                                name: displayName,
                              })}
                              data-testid="toggle-visibility-button"
                              type="button"
                            >
                              <EyeOffIcon size="18px" color="currentColor" />
                            </button>
                          </Tooltip.Trigger>
                          <Tooltip.Content
                            side="right"
                            sideOffset={18}
                            class="bg-popover text-fg-primary z-popover"
                          >
                            {itemData.description}
                          </Tooltip.Content>
                        </Tooltip.Root>
                      {:else}
                        <DashboardMetricsItemLabel
                          {displayName}
                          ephemeral={ephemeralNames.has(item.id)}
                          onEdit={onEditEphemeral
                            ? (e) => editEphemeral(e, item.id)
                            : undefined}
                          buttonClass={toggleButtonBaseClass}
                        />
                        <button
                          class="{toggleButtonBaseClass} ml-auto"
                          data-picker-column="items"
                          data-picker-section="hidden"
                          data-picker-id={item.id}
                          onclick={(e) => {
                            e.stopPropagation();
                            handleHiddenItemClick({ item });
                          }}
                          aria-label={m.explore_show_item({
                            name: displayName,
                          })}
                          data-testid="toggle-visibility-button"
                          type="button"
                        >
                          <EyeOffIcon size="18px" color="currentColor" />
                        </button>
                      {/if}
                    </div>
                  {/snippet}
                </DraggableList>
              </div>
            {/if}
          {/key}
        </div>
      </div>

      {#if filterActive}
        <div
          class="px-3 py-1.5 text-xs text-fg-secondary border-t border-border"
        >
          {type === "measure"
            ? m.explore_clear_tag_filter_to_reorder_measures()
            : m.explore_clear_tag_filter_to_reorder_dimensions()}
        </div>
      {:else if searchActive && !filterActive}
        <div
          class="px-3 py-1.5 text-xs text-fg-secondary border-t border-border"
        >
          {type === "measure"
            ? m.explore_clear_search_to_reorder_measures()
            : m.explore_clear_search_to_reorder_dimensions()}
        </div>
      {/if}
    </div>
  </Popover.Content>
</Popover.Root>
