<script lang="ts">
  import { fly } from "svelte/transition";
  import { Chip } from "@rilldata/web-common/components/chip";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import LoadingSpinner from "@rilldata/web-common/components/icons/LoadingSpinner.svelte";
  import { Search } from "@rilldata/web-common/components/search";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import TooltipTitle from "@rilldata/web-common/components/tooltip/TooltipTitle.svelte";
  import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants.ts";
  import {
    getEffectiveSelectedValues,
    getItemLists,
    getSearchPlaceholder,
    shouldDisableApplyButton,
  } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/helpers.ts";
  import {
    mergeDimensionSearchValues,
    splitDimensionSearchText,
  } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-search-text-utils.ts";
  import DimensionFilterChipBody from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterChipBody.svelte";
  import DimensionFilterFooter from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterFooter.svelte";
  import DimensionFilterModeSelector from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterModeSelector.svelte";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import PinButton from "../PinButton.svelte";
  import RequiredButton from "../RequiredButton.svelte";
  import { DimensionFilterManager } from "./DimensionFilterManager.svelte.ts";
  import {
    createDimensionSearchCountQuery,
    createDimensionSearchQuery,
    type DimensionSearchContext,
  } from "./queries.svelte.ts";
  import { onMount, tick } from "svelte";
  import type { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
  import {
    dedupe,
    getMissingValues,
  } from "@rilldata/web-common/lib/arrayUtils.ts";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let {
    manager,
    dimensionManager,
    yamlConfigProvider,
    openOnMount = true,
    timeStart = undefined,
    timeEnd = undefined,
    timeDimension = undefined,
    timeControlsReady,
    smallChip = false,
    removable = true,
    onRemove = () => dimensionManager.clear(),
    side = "bottom",
    isUrlTooLongAfterInListFilter = () => false,
  }: {
    // The filter bar's manager, or what stands in for it where the chip is used on its own.
    manager: DimensionSearchContext;
    dimensionManager: DimensionFilterManager;
    yamlConfigProvider: Pick<
      YAMLConfigProvider,
      | "editable"
      | "isPinnedFilter"
      | "isRequiredFilter"
      | "togglePinnedFilter"
      | "toggleRequiredFilter"
    >;
    openOnMount?: boolean;
    timeStart?: string | undefined;
    timeEnd?: string | undefined;
    timeDimension?: string | undefined;
    timeControlsReady: boolean | undefined;
    smallChip?: boolean;
    removable?: boolean;
    onRemove?: () => void;
    side?: "top" | "right" | "bottom" | "left";
    isUrlTooLongAfterInListFilter?: (values: string[]) => boolean;
  } = $props();

  let proxyDimensionManager = $derived(dimensionManager.clone());

  let open = $state(false);
  let searchControls: HTMLDivElement | null = $state(null);

  function getSearchInput() {
    return searchControls?.querySelector<
      HTMLInputElement | HTMLTextAreaElement
    >("input, textarea");
  }

  function getValueItems() {
    return Array.from(
      searchControls
        ?.closest('[role="menu"]')
        ?.querySelectorAll<HTMLElement>(
          "[data-filter-value]:not([data-disabled])",
        ) ?? [],
    );
  }

  function focusSearchOnOpen(event: Event) {
    event.preventDefault();
    getSearchInput()?.focus();
  }

  function handleEscapeKeydown(event: KeyboardEvent) {
    if (
      dimensionManager.expr ||
      proxyDimensionManager.selectedValues.length ||
      pinned ||
      required ||
      curPinned ||
      curRequired
    )
      return;
    event.preventDefault();
    event.stopPropagation();
    open = false;
    onRemove();
  }

  function handleSearchKeydown(event: KeyboardEvent) {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (
      proxyDimensionManager.mode === DimensionFilterMode.Select &&
      (event.key === "ArrowDown" || event.key === "ArrowUp")
    ) {
      event.preventDefault();
      event.stopPropagation();
      const items = getValueItems();
      items[event.key === "ArrowDown" ? 0 : items.length - 1]?.focus();
    }
  }

  async function handleValueKeydown(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.ctrlKey ||
      event.metaKey ||
      event.altKey
    )
      return;
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;
    const search = getSearchInput();
    const item = target.closest<HTMLElement>("[data-filter-value]");
    if (event.key === "Tab") {
      const menu = target.closest('[role="menu"]');
      const controls = Array.from(
        menu?.querySelectorAll<HTMLElement>(
          "[data-filter-header] :is(button, input, textarea), footer button",
        ) ?? [],
      ).filter(
        (control) =>
          control.tabIndex >= 0 &&
          !control.matches(
            ':disabled, [aria-disabled="true"], [data-disabled]',
          ),
      );
      // Arrow keys handle results. Tab moves between the header and footer.
      const index = controls.indexOf(item ? (search ?? target) : target);
      const next =
        item && event.shiftKey
          ? search
          : index >= 0
            ? controls[index + (event.shiftKey ? -1 : 1)]
            : undefined;
      if (next) {
        event.preventDefault();
        event.stopPropagation();
        next.focus();
      }
      return;
    }
    if (!item || item.hasAttribute("data-disabled")) return;
    const items = getValueItems();
    const index = items.indexOf(item);
    if (
      ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(event.key)
    ) {
      event.preventDefault();
      event.stopPropagation();
      if (event.key === "ArrowUp") {
        if (index > 0) items[index - 1]?.focus();
        else search?.focus();
      } else if (event.key === "ArrowDown") {
        items[Math.min(index + 1, items.length - 1)]?.focus();
      }
    } else if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      event.stopPropagation();
      const value = item.dataset.filterValue;
      item.click();
      await tick();
      getValueItems()
        .find((candidate) => candidate.dataset.filterValue === value)
        ?.focus();
    }
  }
  let curSearchText = $state("");

  const client = useRuntimeClient();

  let pinned = $derived(
    yamlConfigProvider.isPinnedFilter(dimensionManager.name),
  );
  let required = $derived(
    yamlConfigProvider.isRequiredFilter(dimensionManager.name),
  );
  let missingRequired = $derived(Boolean(required && !dimensionManager.expr));
  // A single-select filter has no modes, exclude or select all: picking a value applies it.
  let singleSelect = $derived(dimensionManager.isSingleSelect());

  // Pinned and required are edited locally and only persisted once the dropdown closes.
  // svelte-ignore state_referenced_locally
  let curPinned = $state(pinned);
  // svelte-ignore state_referenced_locally
  let curRequired = $state(required);

  // Only InList mode parses the input as a list of values; the other modes treat it as search text,
  // so this is read behind a mode check everywhere it is used.
  let inListValues = $derived.by(() => {
    const values = splitDimensionSearchText(curSearchText);
    if (values.length <= 1) return curSearchText === "" ? [] : values;

    // Include both the applied values and the ones in the input so the below-fold query can find
    // applied values that might not be in the top 250.
    return [...new Set([...dimensionManager.selectedValues, ...values])];
  });
  let inListTooLong = $derived(
    proxyDimensionManager.mode === DimensionFilterMode.InList &&
      inListValues.length > 0 &&
      isUrlTooLongAfterInListFilter(inListValues),
  );

  let enableSearchQuery = $derived(
    Boolean(timeControlsReady && open) &&
      (proxyDimensionManager.mode === DimensionFilterMode.Select ||
        (proxyDimensionManager.mode === DimensionFilterMode.Contains &&
          curSearchText.length > 0) ||
        (proxyDimensionManager.mode === DimensionFilterMode.InList &&
          inListValues.length > 0)),
  );

  // The queries are created once and follow the dropdown through the args getter, so changing the
  // mode or the search text updates them instead of replacing them.
  const searchResultsQuery = createDimensionSearchQuery(client, () => ({
    manager,
    dimensionName: dimensionManager.name,
    mode: proxyDimensionManager.mode,
    values: inListValues,
    searchText: curSearchText,
    timeStart,
    timeEnd,
    timeDimension,
    enabled: enableSearchQuery,
  }));
  // The query only returns the top 250 values, so applied values outside that window are merged back
  // in: Select mode shows them as checked, InList mode lists them among the values it matched.
  let correctedSearchResults = $derived.by(() => {
    if (!enableSearchQuery) return [];

    const searchResults = searchResultsQuery.current.data;
    const appliedValues =
      proxyDimensionManager.mode === DimensionFilterMode.InList
        ? inListValues
        : proxyDimensionManager.mode === DimensionFilterMode.Select
          ? dimensionManager.selectedValues
          : [];
    if (!appliedValues.length) return searchResults;

    return [...new Set([...searchResults, ...appliedValues])];
  });

  let enableSearchCountQuery = $derived(
    Boolean(timeControlsReady) &&
      ((proxyDimensionManager.mode === DimensionFilterMode.Contains &&
        curSearchText.length > 0) ||
        (proxyDimensionManager.mode === DimensionFilterMode.InList &&
          inListValues.length > 0)),
  );

  const allSearchResultsCountQuery = createDimensionSearchCountQuery(
    client,
    () => ({
      manager,
      dimensionName: dimensionManager.name,
      mode: proxyDimensionManager.mode,
      values: inListValues,
      searchText: curSearchText,
      timeStart,
      timeEnd,
      timeDimension,
      enabled: enableSearchCountQuery,
    }),
  );
  let allSearchResultsCount = $derived(allSearchResultsCountQuery.current.data);
  let searchResultCountText = $derived(
    enableSearchCountQuery
      ? proxyDimensionManager.mode === DimensionFilterMode.Contains
        ? m.filter_search_result_count({ count: allSearchResultsCount ?? 0 })
        : m.filter_search_matched_count({
            count: allSearchResultsCount ?? 0,
            total: inListValues.length,
          })
      : m.filter_search_result_count({ count: 0 }),
  );

  let searchPlaceholder = $derived(
    getSearchPlaceholder(proxyDimensionManager.mode),
  );

  let error = $derived(
    searchResultsQuery.current.error ??
      allSearchResultsCountQuery.current.error,
  );
  let isFetching = $derived(
    searchResultsQuery.current.isFetching ||
      allSearchResultsCountQuery.current.isFetching,
  );

  let showExtraInfo = $derived(
    proxyDimensionManager.mode !== DimensionFilterMode.Select,
  ); // || curSearchText.length > 0; (Add once we have docs)

  let effectiveSelectedValues = $derived(
    getEffectiveSelectedValues(
      proxyDimensionManager.mode,
      proxyDimensionManager.selectedValues,
      correctedSearchResults,
      dimensionManager.selectedValues,
    ),
  );
  let allSelected = $derived(
    Boolean(
      effectiveSelectedValues.length &&
        correctedSearchResults.length === effectiveSelectedValues.length,
    ),
  );

  let disableApplyButton = $derived(
    shouldDisableApplyButton(
      proxyDimensionManager.mode,
      enableSearchCountQuery,
      inListTooLong,
    ),
  );

  // Split results into checked and unchecked for better UX (like SelectionDropdown)
  // Use actual selectedValues (not proxy) so items only sort after dropdown closes
  let { checkedItems, uncheckedItems } = $derived(
    getItemLists(
      proxyDimensionManager.mode,
      correctedSearchResults,
      dimensionManager.selectedValues,
      curSearchText,
    ),
  );

  function handleModeChange(newMode: DimensionFilterMode) {
    switch (newMode) {
      case DimensionFilterMode.Select:
        proxyDimensionManager.setSelectedValues(
          [...proxyDimensionManager.selectedValues],
          proxyDimensionManager.exclude,
        );
        curSearchText = "";
        break;

      case DimensionFilterMode.InList:
        proxyDimensionManager.setInList(
          [...proxyDimensionManager.selectedValues],
          proxyDimensionManager.exclude,
        );
        // The values carried over stay editable as text.
        curSearchText = mergeDimensionSearchValues(
          proxyDimensionManager.selectedValues,
        );
        break;

      case DimensionFilterMode.Contains:
        proxyDimensionManager.setContainsText(
          "",
          proxyDimensionManager.exclude,
        );
        curSearchText = "";
        break;
    }
  }

  function handleOpenChange(open: boolean) {
    if (open) {
      resetSearchText();
      curPinned = pinned;
      curRequired = required;
      return;
    }

    persistPinnedAndRequired();

    // Switching the mode to Select carries no values over from Contains, so a proxy with no values
    // and an applied filter with no values means the user staged nothing. Committing that would
    // clear the applied Contains filter, which there is no Apply button in Select mode to undo.
    const stagedNothing =
      proxyDimensionManager.selectedValues.length === 0 &&
      dimensionManager.selectedValues.length === 0;

    // Select mode applies when the dropdown closes. The other modes only apply through the Apply
    // button, so drop whatever they staged.
    if (
      proxyDimensionManager.mode === DimensionFilterMode.Select &&
      !stagedNothing
    ) {
      dimensionManager.apply(proxyDimensionManager);
    } else {
      proxyDimensionManager.apply(dimensionManager);
      resetSearchText();
    }
  }

  /** Resets the input to the applied filter: the list of values in InList mode, the search text otherwise. */
  function resetSearchText() {
    curSearchText =
      dimensionManager.mode === DimensionFilterMode.InList
        ? mergeDimensionSearchValues(dimensionManager.selectedValues)
        : dimensionManager.inputText;
  }

  function handleToggleExcludeMode() {
    proxyDimensionManager.toggleExclude();
  }

  function onToggleSelectAll() {
    if (allSelected) {
      proxyDimensionManager.setSelectedValues(
        getMissingValues(
          correctedSearchResults ?? [],
          proxyDimensionManager.selectedValues,
        ),
        proxyDimensionManager.exclude,
      );
    } else {
      proxyDimensionManager.setSelectedValues(
        dedupe([
          ...proxyDimensionManager.selectedValues,
          ...(correctedSearchResults ?? []),
        ]),
        proxyDimensionManager.exclude,
      );
    }
  }

  function onApply(close = true) {
    if (disableApplyButton) return;
    persistPinnedAndRequired();
    // Select mode stages straight onto the proxy; the other two stage in the input.
    switch (proxyDimensionManager.mode) {
      case DimensionFilterMode.InList:
        proxyDimensionManager.setInList(
          [...inListValues],
          proxyDimensionManager.exclude,
        );
        break;

      case DimensionFilterMode.Contains:
        proxyDimensionManager.setContainsText(
          curSearchText,
          proxyDimensionManager.exclude,
        );
        break;
    }
    dimensionManager.apply(proxyDimensionManager);
    if (close) open = false;
  }

  // Closing via the trigger goes through handleOpenChange, but applying closes the dropdown
  // directly, so both paths persist the staged pinned and required states.
  function persistPinnedAndRequired() {
    if (pinned !== curPinned) {
      yamlConfigProvider.togglePinnedFilter(dimensionManager.name);
    }
    if (required !== curRequired) {
      yamlConfigProvider.toggleRequiredFilter(dimensionManager.name);
    }
  }

  // Pinned and required chips have no remove button, so the picker is how a viewer clears just this filter.
  function onClear() {
    persistPinnedAndRequired();
    proxyDimensionManager.clear();
    dimensionManager.clear();
    open = false;
  }

  function handleItemClick(value: string) {
    if (singleSelect) {
      // Picking the applied value again keeps it, since a single-select filter is cleared with the chip's remove button.
      proxyDimensionManager.setSelectedValues([value], false);
      onApply();
      return;
    }
    proxyDimensionManager.toggleValue(value, false);
  }

  onMount(() => {
    open =
      openOnMount &&
      !dimensionManager.selectedValues?.length &&
      !dimensionManager.inputText;
    resetSearchText();
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (
      !e.defaultPrevented &&
      open &&
      e.key === "Enter" &&
      !(e.target instanceof HTMLButtonElement)
    )
      onApply();
  }}
/>

<DropdownMenu.Root bind:open onOpenChange={handleOpenChange}>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      <Tooltip
        activeDelay={500}
        alignment="start"
        distance={8}
        location="bottom"
        suppress={open}
      >
        <Chip
          {...props}
          type="dimension"
          gray={dimensionManager.selectedValues.length === 0 &&
            !dimensionManager.inputText}
          error={!!missingRequired}
          active={open}
          exclude={proxyDimensionManager.exclude}
          label={m.filter_dimension_chip_aria({
            name: dimensionManager.name,
          })}
          theme
          {onRemove}
          removable={removable && !pinned && !required}
          removeTooltipText={m.dashboard_remove_label({
            label: dimensionManager.label,
          })}
        >
          <DimensionFilterChipBody
            slot="body"
            label={proxyDimensionManager.exclude
              ? m.filter_exclude_label({ label: dimensionManager.label })
              : dimensionManager.label}
            show={1}
            {smallChip}
            values={proxyDimensionManager.mode === DimensionFilterMode.InList
              ? inListValues
              : effectiveSelectedValues}
            matchedCount={allSearchResultsCount}
            loading={allSearchResultsCountQuery.current.isFetching}
            search={proxyDimensionManager.mode === DimensionFilterMode.Contains
              ? curSearchText
              : undefined}
          />
        </Chip>
        <div slot="tooltip-content" transition:fly={{ duration: 100, y: 4 }}>
          <TooltipContent maxWidth="400px">
            <TooltipTitle>
              <svelte:fragment slot="name"
                >{dimensionManager.name}</svelte:fragment
              >
              <svelte:fragment slot="description"
                >{required
                  ? m.filter_required_dimension()
                  : m.filter_dimension()}</svelte:fragment
              >
            </TooltipTitle>
            {#if missingRequired}
              {m.dashboard_filter_required_set_value()}
            {:else if singleSelect}
              {m.filter_single_select_chip_tooltip()}
            {:else}
              {m.filter_dimension_chip_tooltip()}
            {/if}
          </TooltipContent>
        </div>
      </Tooltip>
    {/snippet}
  </DropdownMenu.Trigger>

  <!-- This has significant differences with SearchableMenuContent with how search text is handled.
       So we have a custom implementation here to not overload SearchableMenuContent unnecessarily. -->
  <DropdownMenu.Content
    loop={false}
    onOpenAutoFocus={focusSearchOnOpen}
    onEscapeKeydown={handleEscapeKeydown}
    onkeydowncapture={handleValueKeydown}
    align="start"
    {side}
    class="flex flex-col max-h-96 w-[400px] overflow-hidden p-0"
  >
    <div class="flex flex-col px-3 pt-3" data-filter-header>
      {#if yamlConfigProvider.editable}
        <div
          class="flex flex-row items-center justify-between mb-2 pointer-events-auto"
        >
          <b>{dimensionManager.label}</b>

          <div class="flex flex-row items-center gap-x-1">
            <RequiredButton
              required={curRequired}
              onToggleRequired={() => (curRequired = !curRequired)}
            />
            <PinButton
              pinned={curPinned}
              onTogglePin={() => (curPinned = !curPinned)}
            />
          </div>
        </div>
      {/if}
      <div class="flex flex-row" bind:this={searchControls}>
        {#if !singleSelect}
          <DimensionFilterModeSelector
            bind:mode={proxyDimensionManager.mode}
            onModeChange={handleModeChange}
            size="md"
          />
        {/if}
        <Search
          bind:value={curSearchText}
          onKeyDown={handleSearchKeydown}
          label={m.filter_dimension_search_list_aria({
            name: dimensionManager.name,
          })}
          showBorderOnFocus={false}
          retainValueOnMount
          placeholder={searchPlaceholder}
          onSubmit={onApply}
          forcedInputStyle={singleSelect ? "" : "rounded-l-none"}
          multiline
        />
      </div>
      {#if showExtraInfo}
        <div class="flex flex-row items-center justify-between pt-2 pb-1">
          {#if proxyDimensionManager.mode !== DimensionFilterMode.Select}
            <span
              class="px-2 py-1.5 pb-0 uppercase text-[10px] text-fg-secondary font-semibold"
              aria-label={m.filter_dimension_result_count_aria({
                name: dimensionManager.name,
              })}
            >
              {searchResultCountText}
            </span>
          {:else}
            <div class="grow"></div>
          {/if}
        </div>
      {/if}
    </div>

    {#if showExtraInfo}
      <DropdownMenu.Separator class="bg-gray-200" />
    {/if}

    <div
      class:pt-1={!showExtraInfo}
      class="flex flex-col flex-1 overflow-y-auto w-full h-fit min-h-24 pb-1"
    >
      {#if isFetching}
        <div class="min-h-9 flex flex-row items-center mx-auto">
          <LoadingSpinner />
        </div>
      {:else if error}
        <div class="min-h-9 p-3 text-center text-red-600 text-xs">
          {m.filter_search_error()}
        </div>
      {:else if inListTooLong}
        <div class="min-h-9 p-3 text-center text-red-600 text-xs">
          {m.filter_in_list_too_long()}
        </div>
      {:else}
        <DropdownMenu.Group
          class="px-1"
          aria-label={m.filter_dimension_results_aria({
            name: dimensionManager.name,
          })}
        >
          <!-- Show checked items first (only in Select mode and when not searching) -->
          {#if proxyDimensionManager.mode === DimensionFilterMode.Select && !curSearchText}
            {#each checkedItems as name (name)}
              {@const selected = effectiveSelectedValues.includes(name)}
              {@const label = name ?? "null"}

              <DropdownMenu.CheckboxItem
                data-filter-value={JSON.stringify(name)}
                closeOnSelect={false}
                class="text-xs cursor-pointer"
                checked={selected}
                showXForSelected={proxyDimensionManager.exclude}
                onCheckedChange={() => handleItemClick(name)}
              >
                <span>
                  {#if label.length > 240}
                    {label.slice(0, 240)}...
                  {:else}
                    {label}
                  {/if}
                </span>
              </DropdownMenu.CheckboxItem>
            {/each}
          {/if}

          <!-- Separator between checked and unchecked items -->
          {#if proxyDimensionManager.mode === DimensionFilterMode.Select && !curSearchText && checkedItems.length > 0 && uncheckedItems.length > 0}
            <DropdownMenu.Separator />
          {/if}

          <!-- Show unchecked items (or all items for non-Select modes) -->
          {#each uncheckedItems as name (name)}
            {@const selected = effectiveSelectedValues.includes(name)}
            {@const label = name ?? "null"}
            {@const ItemComponent =
              proxyDimensionManager.mode === DimensionFilterMode.Select
                ? DropdownMenu.CheckboxItem
                : DropdownMenu.Item}

            <ItemComponent
              data-filter-value={JSON.stringify(name)}
              closeOnSelect={false}
              class="text-xs cursor-pointer {proxyDimensionManager.mode !==
              DimensionFilterMode.Select
                ? 'pl-3'
                : ''}"
              checked={proxyDimensionManager.mode ===
                DimensionFilterMode.Select && selected}
              showXForSelected={proxyDimensionManager.exclude}
              disabled={proxyDimensionManager.mode !==
                DimensionFilterMode.Select}
              onCheckedChange={() => handleItemClick(name)}
            >
              <span>
                {#if label.length > 240}
                  {label.slice(0, 240)}...
                {:else}
                  {label}
                {/if}
              </span>
            </ItemComponent>
          {/each}

          <!-- Show "no results" only if both checked and unchecked are empty -->
          {#if uncheckedItems.length === 0 && (proxyDimensionManager.mode !== DimensionFilterMode.Select || checkedItems.length === 0)}
            <div class="text-fg-disabled text-center p-2 w-full">
              {m.filter_no_results()}
            </div>
          {/if}
        </DropdownMenu.Group>
      {/if}
    </div>

    <DimensionFilterFooter
      mode={proxyDimensionManager.mode}
      excludeMode={proxyDimensionManager.exclude}
      {allSelected}
      {disableApplyButton}
      onToggleExcludeMode={handleToggleExcludeMode}
      {onToggleSelectAll}
      {onApply}
      {singleSelect}
      hasValue={dimensionManager.selectedValues.length > 0}
      {onClear}
    />
  </DropdownMenu.Content>
</DropdownMenu.Root>
