<script lang="ts">
  import CustomChartRenderer from "@rilldata/web-common/features/components/charts/custom/CustomChartRenderer.svelte";
  import { resolveChartTheme } from "@rilldata/web-common/features/themes/chart-theme";
  import { themeControl } from "@rilldata/web-common/features/themes/theme-control";
  import { onDestroy } from "svelte";
  import AgenticChartPrompt from "./AgenticChartPrompt.svelte";
  import { clearComponentConversation } from "./chart-ai-agent";
  import type { CustomChartComponent, QueryFieldMeta } from "./index";
  import type { CustomChartExportResult } from "@rilldata/web-common/features/exports/xlsx/payload";

  export let component: CustomChartComponent;
  export let editable: boolean = false;

  onDestroy(() => {
    clearComponentConversation(component.id);
  });

  $: ({
    specStore,
    timeAndFilterStore,
    usesTimeRange,
    textScale,
    parent: { theme },
  } = component);

  // Theme mode (light/dark) is separate from which theme is selected.
  let themeMode: "light" | "dark";
  $: themeMode = $themeControl === "dark" ? "dark" : "light";

  $: hasValidSpec = component.isValid($specStore);
  $: hasContent = component.hasContent($specStore);

  function handleMetaChange(meta: Record<string, unknown> | undefined) {
    if (!meta?.fields || !Array.isArray(meta.fields)) {
      component.queryFieldsMeta.set([]);
      return;
    }
    component.queryFieldsMeta.set(meta.fields as QueryFieldMeta[]);
  }
</script>

{#if hasValidSpec || hasContent}
  <CustomChartRenderer
    name={component.id}
    spec={$specStore.vega_spec}
    whereFilter={$timeAndFilterStore?.where}
    timeRange={$usesTimeRange ? $timeAndFilterStore?.timeRange : undefined}
    metricsSQL={$specStore.metrics_sql}
    {themeMode}
    theme={$theme?.resolvedThemeObject?.[themeMode]}
    chartTheme={resolveChartTheme($theme?.spec, themeMode === "dark")}
    showDataTable={editable}
    textScale={$textScale}
    onMetaChange={handleMetaChange}
    onResults={(results: CustomChartExportResult[] | undefined) =>
      component.exportPayload.set(
        results ? { kind: "customChart", results } : undefined,
      )}
  />
{:else if editable}
  <!-- The prompt edits the component by its YAML path, which only matches the file in the editor:
       viewers get a canvas without the content hidden from them, so their positions can differ. -->
  <AgenticChartPrompt {component} />
{/if}
