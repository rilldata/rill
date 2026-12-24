<script lang="ts">
  import type { Snippet } from "svelte";
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";
  import StaticRowsBlock from "./StaticRowsBlock.svelte";
  import type { TabGroup } from "./stores/tab-group";

  // The body of a tab group: the rows of its active tab, passed as children.
  //
  // With the group's equal height setting on, the body is as tall as the tallest tab, so
  // the content below the group stays in place when the active tab changes. Only the active
  // tab is mounted. Each inactive tab adds a hidden stand-in of its rows to the same grid
  // cell, and the cell takes the height of the tallest one. The stand-ins hold no widgets,
  // so a widget that grows with its content (KPI grid, leaderboard, Markdown) counts with
  // its row height only, and the group can still grow when its tab is opened.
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
</script>

<div class="tab-panels">
  <div class="tab-panel">
    {@render children()}
  </div>

  {#if $equalHeight}
    {#each $tabs as tab (tab.name)}
      {#if tab !== activeTab}
        <div class="tab-panel placeholder" aria-hidden="true">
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

  /* A tab's rows, stacked like the rows of the tab group's region used to be. */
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
