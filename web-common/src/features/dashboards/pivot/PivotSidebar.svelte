<script lang="ts">
  import TagFilterBanner from "@rilldata/web-common/components/menu/TagFilterBanner.svelte";
  import type { TagIndex } from "@rilldata/web-common/components/menu/tag-utils";
  import {
    pivotTagColumnWidth,
    TAG_COLUMN,
  } from "@rilldata/web-common/features/dashboards/workspace/dashboard-layout-store";
  import {
    activatePickerTarget,
    consumePickerKey,
    createPickerNavigation,
    focusPickerIndex,
    focusPickerTarget,
    isPickerKey,
    type PickerTarget,
  } from "@rilldata/web-common/components/menu/picker-navigation";
  import { Search } from "@rilldata/web-common/components/search";
  import Resizer from "@rilldata/web-common/layout/Resizer.svelte";
  import {
    splitPivotChips,
    splitTagItems,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils.ts";
  import { type TimeControlState } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
  import { onMount } from "svelte";
  import type {
    PivotSidebarSection,
    PivotSidebarTarget,
    PivotState,
  } from "web-common/src/features/dashboards/pivot/types.ts";
  import CreateEphemeralMeasureButton from "../ephemeral-measures/CreateEphemeralMeasureButton.svelte";
  import { ephemeralMeasureDialog } from "../ephemeral-measures/dialog-store";
  import PivotDrag from "./PivotDrag.svelte";
  import PivotTagRow from "./PivotTagRow.svelte";
  import { timePillActions, timePillSelectors } from "./time-pill-store";
  import type { PivotChipData } from "./types";
  import { PivotChipType } from "./types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import {
    DashboardShortcutAction,
    hasOpenDashboardModal,
  } from "@rilldata/web-common/features/dashboards/shortcuts/dashboard-shortcuts";

  export let pivotState: PivotState;
  export let measures: PivotChipData[];
  export let dimensions: PivotChipData[];
  export let combinedTagIndex: TagIndex;
  export let dimensionTagIndex: TagIndex;
  export let measureTagIndex: TagIndex;
  export let setRows: (items: PivotChipData[]) => void;
  export let setColumns: (items: PivotChipData[]) => void;
  export let timeControlsForPillActions: Pick<
    TimeControlState,
    "timeStart" | "timeEnd" | "minTimeGrain" | "availableTimeGrains"
  >;

  const { exploreName, dashboardStore, validSpecStore } = getStateManagers();

  $: ({ rows, columns, tableMode } = pivotState);
  $: splitColumns = splitPivotChips(columns);
  $: ephemeralMeasureNames = new Set(
    $dashboardStore.ephemeralMeasures?.map((def) => def.name) ?? [],
  );

  function editEphemeralMeasure(id: string) {
    const def = $dashboardStore.ephemeralMeasures?.find((d) => d.name === id);
    if (def) ephemeralMeasureDialog.set({ def });
  }

  function deleteEphemeralMeasure(id: string) {
    metricsExplorerStore.removeEphemeralMeasure(
      $exploreName,
      id,
      $validSpecStore.data?.explore,
    );
  }

  let sidebarHeight = 0;
  let searchText = "";
  let selectedTag: string | null = null;
  // Rendered width of the auto-sized tags column; seeds the resizer until the
  // user drags it to an explicit width.
  let tagsColMeasured: number = TAG_COLUMN.pivot.MIN;

  // i18n-ignore: stable drag-zone identifiers compared by DragList
  const TIME_ZONE: PivotSidebarSection = "Time";
  // i18n-ignore: stable drag-zone identifiers compared by DragList
  const MEASURES_ZONE: PivotSidebarSection = "Measures";
  // i18n-ignore: stable drag-zone identifiers compared by DragList
  const DIMENSIONS_ZONE: PivotSidebarSection = "Dimensions";

  onMount(() => {
    timePillActions.initTimeDimension("time", m.dashboard_time());
  });

  $: if (
    timeControlsForPillActions.timeStart &&
    timeControlsForPillActions.timeEnd
  ) {
    timePillActions.setTimeControls(
      timeControlsForPillActions.timeStart,
      timeControlsForPillActions.timeEnd,
      timeControlsForPillActions.minTimeGrain,
      timeControlsForPillActions.availableTimeGrains,
    );
  }

  $: if (rows && columns) {
    timePillActions.updateUsedGrains("time", rows, splitColumns.dimension);
  }

  $: shouldShowTimePill = timePillSelectors.getAllGrainsUsed("time");

  $: timeGrainOptions = !$shouldShowTimePill
    ? [
        {
          id: "time",
          title: m.dashboard_time(),
          type: PivotChipType.Time,
        },
      ]
    : [];

  $: tags = combinedTagIndex.tags;
  $: hasTags = tags.length > 0;

  // Drop the selection if the active tag disappears from the spec
  // (e.g. the user edits the metrics view).
  $: if (selectedTag && !tags.some((t) => t.name === selectedTag)) {
    selectedTag = null;
  }

  $: namesInSelectedTag = selectedTag
    ? new Set(
        (combinedTagIndex.itemsByTag.get(selectedTag) ?? [])
          .map((item) => item.name)
          .filter((n): n is string => !!n),
      )
    : null;

  $: filteredTags = searchText.trim()
    ? tags.filter((t) =>
        t.name.toLowerCase().includes(searchText.trim().toLowerCase()),
      )
    : tags;

  $: filteredMeasures = filterItems(measures, searchText, namesInSelectedTag);
  $: filteredDimensions = filterItems(
    dimensions,
    searchText,
    namesInSelectedTag,
  );

  type FieldTarget = PickerTarget<
    Extract<PivotSidebarTarget, { kind: "field" }>
  >;
  const navigation = createPickerNavigation<PivotSidebarTarget>();
  const registerTarget = navigation.register;
  const sectionOrder = [TIME_ZONE, MEASURES_ZONE, DIMENSIONS_ZONE];
  const actionOrder = ["edit", "delete", "rows", "columns"];
  let search: HTMLInputElement | HTMLTextAreaElement | undefined;
  let lastFieldSection: PivotSidebarSection = TIME_ZONE;

  $: sectionItems = {
    [TIME_ZONE]: timeGrainOptions,
    [MEASURES_ZONE]: filteredMeasures,
    [DIMENSIONS_ZONE]: filteredDimensions,
  };

  function focusField(field: FieldTarget | undefined) {
    if (!field) return;
    lastFieldSection = field.section;
    focusPickerTarget(field.element);
  }

  function getFieldSections(fieldTargets: FieldTarget[]) {
    return sectionOrder
      .map((section) => {
        const byId = new Map(
          fieldTargets
            .filter((item) => item.section === section && !item.action)
            .map((item) => [item.id, item]),
        );
        return sectionItems[section]
          .map(({ id }) => byId.get(id))
          .filter((item) => item !== undefined);
      })
      .filter((section) => section.length);
  }

  async function handleSidebarKeydown(event: KeyboardEvent) {
    if (!isPickerKey(event)) return;
    const target = navigation.target(event);
    const { key } = event;
    if (
      !target &&
      (event.target !== search || (key !== "ArrowDown" && key !== "ArrowUp"))
    )
      return;
    const registered = navigation.targets();
    const fieldTargets = registered.filter((item) => item.kind === "field");
    const tagsById = new Map(
      registered
        .filter((item) => item.kind === "tag")
        .map((item) => [item.id, item]),
    );
    const tags = filteredTags
      .map(({ name }) => tagsById.get(name))
      .filter((item) => item !== undefined);
    const sections = getFieldSections(fieldTargets);
    const fields = sections.flat();
    if (!target) {
      if (!fields.length && !tags.length) return;
      consumePickerKey(event);
      if (fields.length)
        focusField(key === "ArrowDown" ? fields[0] : fields.at(-1));
      else focusPickerIndex(tags, 0);
      return;
    }

    const field =
      target.kind === "field"
        ? fields.find(
            (item) => item.section === target.section && item.id === target.id,
          )
        : undefined;
    const actions = field
      ? actionOrder
          .map((action) =>
            fieldTargets.find(
              (item) =>
                item.section === field.section &&
                item.id === field.id &&
                item.action === action,
            ),
          )
          .filter((item) => item !== undefined)
      : [];
    const action =
      target.kind === "field" && target.action ? target : undefined;

    switch (key) {
      case "Escape":
        consumePickerKey(event);
        if (action) focusField(field);
        else focusPickerTarget(search);
        break;
      case "Tab": {
        if (!sections.length) return;
        consumePickerKey(event);
        const current = sections.findIndex(
          (section) => section[0].section === field?.section,
        );
        const offset = event.shiftKey ? -1 : 1;
        const next =
          current < 0
            ? event.shiftKey
              ? sections.length - 1
              : 0
            : (current + offset + sections.length) % sections.length;
        focusField(sections[next][0]);
        break;
      }
      case "ArrowUp":
      case "ArrowDown": {
        consumePickerKey(event);
        const offset = key === "ArrowUp" ? -1 : 1;
        if (target.kind === "tag") {
          const index = tags.indexOf(target) + offset;
          if (index < 0) focusPickerTarget(search);
          else focusPickerIndex(tags, index);
        } else if (field) {
          const index = fields.indexOf(field) + offset;
          if (index < 0) focusPickerTarget(search);
          else focusField(fields[Math.min(index, fields.length - 1)]);
        }
        break;
      }
      case "ArrowLeft":
      case "ArrowRight": {
        consumePickerKey(event);
        if (action) {
          const index = actions.indexOf(action);
          if (key === "ArrowLeft" && index === 0) focusField(field);
          else
            focusPickerIndex(actions, index + (key === "ArrowLeft" ? -1 : 1));
        } else if (target.kind === "tag" && key === "ArrowRight") {
          focusField(
            fields.find((item) => item.section === lastFieldSection) ??
              fields[0],
          );
        } else if (field && key === "ArrowLeft") focusPickerIndex(tags, 0);
        else if (field && key === "ArrowRight") focusPickerIndex(actions, 0);
        break;
      }
      case "Enter":
      case " ": {
        consumePickerKey(event);
        if (target.kind === "tag") {
          target.element.click();
          return;
        }
        if (!field) return;
        const placements = actions.filter(
          (item) => item.action === "rows" || item.action === "columns",
        );
        if (
          !action &&
          placements.length > 1 &&
          field.section !== MEASURES_ZONE
        ) {
          focusPickerIndex(placements, 0);
          return;
        }
        const sectionFields =
          sections.find((section) => section[0].section === field.section) ??
          [];
        const index = sectionFields.indexOf(field);
        const next =
          sectionFields[index + 1] ??
          sectionFields[index - 1] ??
          fields.find((item) => item !== field);
        const activated =
          action ??
          (field.section === MEASURES_ZONE
            ? placements.find((item) => item.action === "columns")
            : placements[0]);
        const hadOpenModal = hasOpenDashboardModal();
        await activatePickerTarget(activated?.element);
        if (!hadOpenModal && hasOpenDashboardModal()) return;
        const remainingFields = navigation
          .targets()
          .filter((item) => item.kind === "field" && !item.action);
        const current = remainingFields.find(
          (item) => item.section === field.section && item.id === field.id,
        );
        const nextField = remainingFields.find(
          (item) => item.section === next?.section && item.id === next.id,
        );
        focusField(
          current ?? nextField ?? getFieldSections(remainingFields)[0]?.[0],
        );
        break;
      }
    }
  }

  function filterItems(
    fullList: PivotChipData[],
    search: string,
    tagNames: Set<string> | null,
  ) {
    const lowerSearch = search.trim().toLowerCase();
    return fullList.filter((chip) => {
      if (tagNames && !tagNames.has(chip.id)) return false;
      if (lowerSearch && !chip.title.toLowerCase().includes(lowerSearch))
        return false;
      return true;
    });
  }

  function toggleTagFilter(tagName: string) {
    selectedTag = selectedTag === tagName ? null : tagName;
  }

  function clearTagFilter() {
    selectedTag = null;
  }

  function tagItemsFor(tagName: string) {
    return splitTagItems(tagName, dimensionTagIndex, measureTagIndex);
  }
</script>

<div
  class="sidebar"
  class:has-tags={hasTags}
  bind:clientHeight={sidebarHeight}
  data-dashboard-picker
  data-dashboard-shortcut-context="pivot-sidebar"
  role="presentation"
  onkeydown={handleSidebarKeydown}
>
  <button
    class="sr-only"
    type="button"
    tabindex="-1"
    data-dashboard-shortcut={DashboardShortcutAction.FocusPivotSearch}
    aria-label={m.dashboard_shortcut_focus_pivot_search()}
    onclick={() => search?.focus()}
  ></button>
  <div class="input-wrapper sticky top-0 z-10 bg-surface-background">
    <Search
      theme
      background
      bind:ref={search}
      bind:value={searchText}
      onKeyDown={handleSidebarKeydown}
    />
  </div>

  <div class="body">
    {#if hasTags}
      <!-- Tags pane: auto-fits to content (capped) until the user drags the
           divider to an explicit width. -->
      <div
        class="tags-pane"
        bind:clientWidth={tagsColMeasured}
        style="width: {$pivotTagColumnWidth !== null
          ? `${$pivotTagColumnWidth}px`
          : 'fit-content'}; min-width: {TAG_COLUMN.pivot
          .MIN}px; max-width: min({$pivotTagColumnWidth !== null
          ? TAG_COLUMN.pivot.DRAG_MAX
          : TAG_COLUMN.pivot.CAP}px, {TAG_COLUMN.pivot.PCT_CAP}%);"
      >
        <!-- Resizer lives in the pane (not the scroll area) so it stays
             centered on the separator and never induces a scrollbar. -->
        <Resizer
          direction="EW"
          side="right"
          min={TAG_COLUMN.pivot.MIN}
          max={TAG_COLUMN.pivot.DRAG_MAX}
          basis={0}
          dimension={$pivotTagColumnWidth ?? tagsColMeasured}
          onUpdate={(d) => pivotTagColumnWidth.set(d === 0 ? null : d)}
        />
        <div class="tags-scroll">
          <h3 class="column-header">{m.dashboard_tags()}</h3>
          {#if filteredTags.length === 0}
            <p class="text-fg-secondary my-1 px-2 text-xs">
              {m.dashboard_no_matching_tags()}
            </p>
          {:else}
            {#each filteredTags as tag (tag.name)}
              {@const items = tagItemsFor(tag.name)}
              <PivotTagRow
                {tag}
                registerButton={(node) =>
                  registerTarget(node, { kind: "tag", id: tag.name })}
                dimensions={items.dimensions}
                measures={items.measures}
                {rows}
                {columns}
                selected={selectedTag === tag.name}
                {setRows}
                {setColumns}
                onSelect={() => toggleTagFilter(tag.name)}
              />
            {/each}
          {/if}
        </div>
      </div>
    {/if}

    <div class="items-column">
      {#if selectedTag}
        <TagFilterBanner tagName={selectedTag} onClear={clearTagFilter} />
      {/if}

      <PivotDrag
        title={TIME_ZONE}
        label={m.dashboard_time()}
        items={timeGrainOptions}
        {tableMode}
        {registerTarget}
      />
      <PivotDrag
        title={MEASURES_ZONE}
        label={m.dashboard_measures()}
        items={filteredMeasures}
        {tableMode}
        {registerTarget}
        {ephemeralMeasureNames}
        onEditEphemeralMeasure={editEphemeralMeasure}
        onDeleteEphemeralMeasure={deleteEphemeralMeasure}
      >
        <div slot="header-action" class="ml-auto flex">
          <CreateEphemeralMeasureButton
            variant="icon"
            count={$dashboardStore.ephemeralMeasures?.length ?? 0}
          />
        </div>
      </PivotDrag>
      <PivotDrag
        title={DIMENSIONS_ZONE}
        label={m.dashboard_dimensions()}
        items={filteredDimensions}
        {tableMode}
        {registerTarget}
      />
    </div>
  </div>
</div>

<style lang="postcss">
  .sidebar {
    /* Outer width is owned by the resizable wrapper in PivotDisplay. */
    @apply flex flex-col relative overflow-hidden;
    @apply h-full w-full border-r z-0;
    @apply select-none bg-surface-background;
  }

  .input-wrapper {
    @apply flex w-full h-fit items-center;
    @apply border-b;
    @apply gap-x-2 p-2;
  }

  .body {
    @apply flex flex-row flex-1 min-h-0;
  }

  .has-tags .body {
    @apply divide-x;
  }

  .tags-pane {
    @apply relative flex-none h-full;
  }

  .tags-scroll {
    @apply flex flex-col h-full w-full py-2 px-2 gap-y-0.5;
    /* Vertical scroll only when the list overflows; never horizontal. */
    @apply overflow-y-auto overflow-x-hidden;
  }

  .items-column {
    @apply flex flex-col flex-1 min-w-0;
    @apply overflow-y-auto overflow-x-hidden;
  }

  .column-header {
    @apply uppercase font-semibold text-[10px];
    @apply px-1.5 pt-1 pb-1 text-fg-secondary;
  }
</style>
