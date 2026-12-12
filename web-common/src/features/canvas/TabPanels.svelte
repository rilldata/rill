<script lang="ts">
  import type { Snippet } from "svelte";
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";
  import StaticRowsBlock from "./StaticRowsBlock.svelte";
  import type { RowsBlock } from "./stores/layout-blocks";
  import type { TabGroup } from "./stores/tab-group";

  // The body of a tab group: the rows of its active tab, passed as children.
  //
  // With the group's equal height setting on, the body is as tall as the tallest tab, so
  // the content below the group stays in place when the active tab changes. Only the active
  // tab is mounted. Each inactive tab adds a hidden stand-in to the same grid cell, and the
  // cell takes the height of the tallest one:
  // - Its placeholder rows give the height of widgets with a fixed height (charts, tables).
  // - Widgets that grow with their content (KPI grids, leaderboards, Markdown) are only
  //   known once rendered, so the stand-in also keeps the height the tab last had on screen.
  let {
    group,
    components,
    maxWidth,
    children,
  }: {
    group: TabGroup;
    components: Map<string, BaseCanvasComponent>;
    maxWidth: number;
    children: Snippet;
  } = $props();

  const tabs = $derived(group.tabs);
  const activeTabIndex = $derived(group.activeTabIndex);
  const equalHeight = $derived(group.equalHeight);
  const activeTab = $derived($tabs[$activeTabIndex]);
  // Read through $tabs, not activeTab: updateRows changes the key on the same tab object,
  // and the tabs are set again after it.
  const activeRowsKey = $derived($tabs[$activeTabIndex]?.rowsKey);

  // The height each tab last had on screen, by tab name, with the rows it had then: a tab
  // whose rows changed since goes back to its placeholder rows until it is opened again.
  // KPI grids and leaderboards also take their height from the data, so after a filter
  // change a tab's height is out of date until it is opened again. The group can then be
  // a little too tall or too short.
  // The heights depend on the width they were measured at, so they are dropped when it
  // changes by more than a scrollbar showing up in the canvas.
  let seenHeights = $state<Record<string, { height: number; rowsKey: string }>>(
    {},
  );
  let seenWidth = 0;
  const WIDTH_TOLERANCE = 20;

  let activePanel = $state<HTMLElement>();

  // Records the height of the active tab while it is on screen. It runs again for each tab,
  // and a new observer reports the current size right away.
  $effect(() => {
    const tabName = activeTab?.name;
    const rowsKey = activeRowsKey;
    if (!$equalHeight || !activePanel || !tabName || rowsKey === undefined) {
      return;
    }
    if (typeof ResizeObserver === "undefined") return;

    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect;
      // Not laid out, for example inside a hidden ancestor.
      if (width === 0) return;
      if (Math.abs(width - seenWidth) > WIDTH_TOLERANCE) {
        seenWidth = width;
        seenHeights = {};
      }
      seenHeights[tabName] = { height, rowsKey };
    });
    observer.observe(activePanel);

    return () => observer.disconnect();
  });

  function seenHeight(tab: RowsBlock) {
    const seen = seenHeights[tab.name];
    return seen?.rowsKey === tab.rowsKey ? seen.height : 0;
  }
</script>

<div class="tab-panels">
  <div class="tab-panel" bind:this={activePanel}>
    {@render children()}
  </div>

  {#if $equalHeight}
    {#each $tabs as tab (tab.name)}
      {#if tab !== activeTab}
        <div
          class="tab-panel placeholder"
          aria-hidden="true"
          style:min-height="{seenHeight(tab)}px"
        >
          <StaticRowsBlock
            block={tab}
            {components}
            {maxWidth}
            placeholder
            idPrefix={`placeholder-${group.name}-${tab.name}-`}
          />
        </div>
      {/if}
    {/each}
  {/if}
</div>

<style lang="postcss">
  /* One grid cell shared by the active tab and the stand-ins of the others. Pointer events
     pass through to the tab group's region, as they did when the rows were its children. */
  .tab-panels {
    @apply pointer-events-none grid w-full min-w-0;
    grid-template-columns: minmax(0, 1fr);
  }

  /* A tab's rows, stacked like the rows of the tab group's region used to be. A panel keeps
     its own height in the cell, so the active tab can be measured. */
  .tab-panel {
    @apply flex w-full min-w-0 flex-col items-center gap-y-2.5;
    grid-area: 1 / 1;
    align-self: start;
  }

  .placeholder {
    visibility: hidden;
  }

  /* Rows stack their widgets in one column on narrow screens (see RowWrapper). Tab heights
     then differ a lot, and reserving the tallest would leave long blank areas, so each tab
     takes its own height there. */
  @container canvas-container (inline-size < 768px) {
    .placeholder {
      display: none;
    }
  }
</style>
