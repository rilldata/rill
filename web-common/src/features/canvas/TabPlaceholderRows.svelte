<script lang="ts">
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";
  import StaticCanvasRow from "./StaticCanvasRow.svelte";
  import type { Tab } from "./stores/tab-group";

  // The rows of an inactive tab as empty stand-ins: the same row and item wrappers as the
  // real rows, without the widgets, so they take the tab's height and issue no queries.
  let {
    tab,
    groupName,
    components,
    maxWidth,
  }: {
    tab: Tab;
    groupName: string;
    components: Map<string, BaseCanvasComponent>;
    maxWidth: number;
  } = $props();

  const rows = $derived(tab.grid);
</script>

{#each $rows as row, rowIndex (row)}
  <StaticCanvasRow
    {row}
    {rowIndex}
    {components}
    {maxWidth}
    placeholder
    idPrefix={`placeholder-${groupName}-${tab.name}-`}
  />
{/each}
