<script lang="ts">
  import CreateEphemeralMeasureButton from "@rilldata/web-common/features/dashboards/ephemeral-measures/CreateEphemeralMeasureButton.svelte";
  import { ephemeralMeasureDialog } from "@rilldata/web-common/features/dashboards/ephemeral-measures/dialog-store";
  import { ephemeralMeasureNameSet } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import {
    precisionStateFor,
    requestExactNames,
  } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import { exploreExactSurface } from "@rilldata/web-common/features/dashboards/exact-measures/explore-surfaces";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import MeasureBigNumber from "./MeasureBigNumber.svelte";
  import DashboardMetricsDraggableList from "@rilldata/web-common/components/menu/DashboardMetricsDraggableList.svelte";
  import type { V1Expression } from "@rilldata/web-common/runtime-client";

  interface Props {
    metricsViewName: string;
    whereFilter: V1Expression | undefined;
  }

  let { metricsViewName, whereFilter }: Props = $props();

  const {
    dashboardStore,
    selectors: {
      measures: { allMeasures, visibleMeasures },
      tags: { measureTagIndex },
      exactMeasures: { exactMeasureContext },
    },
    actions: {
      measures: { setMeasureVisibility },
      exactMeasures: { toggleExactMeasure },
    },
    timeFilterManager,
  } = getStateManagers();

  const visibleMeasureNames = $derived(
    $visibleMeasures.map(({ name }) => name).filter(isDefined),
  );
  // The big numbers are one surface: a click applies to this row only.
  const exactContext = $derived(
    $exactMeasureContext(exploreExactSurface.measures),
  );
  const exactRequestNames = $derived(
    requestExactNames(visibleMeasureNames, exactContext),
  );
  const allMeasureNames = $derived(
    $allMeasures.map(({ name }) => name).filter(isDefined),
  );
  function isDefined(value: string | undefined): value is string {
    return value !== undefined;
  }

  function openEphemeralMeasureEditor(name: string) {
    const def = $dashboardStore?.ephemeralMeasures?.find(
      (d) => d.name === name,
    );
    if (def) ephemeralMeasureDialog.set({ def });
  }
</script>

<div class="overflow-y-scroll">
  <DashboardMetricsDraggableList
    type="measure"
    onSelectedChange={(items) => setMeasureVisibility(items, allMeasureNames)}
    allItems={$allMeasures}
    tagIndex={$measureTagIndex}
    selectedItems={visibleMeasureNames}
    ephemeralNames={ephemeralMeasureNameSet($dashboardStore?.ephemeralMeasures)}
    onEditEphemeral={openEphemeralMeasureEditor}
  >
    <!-- display: contents lets the button and its limit note join the
         menu's search row. -->
    <div class="contents" slot="action" let:close>
      <CreateEphemeralMeasureButton
        count={$dashboardStore?.ephemeralMeasures?.length ?? 0}
        onOpen={close}
      />
    </div>
  </DashboardMetricsDraggableList>

  <div class="flex flex-row flex-wrap mt-2 gap-x-7 gap-y-9">
    {#each $visibleMeasures as measure (measure.name)}
      {@const measureName = measure.name ?? ""}
      <div class="inline-grid">
        <!-- FIXME: I can't select the big number by the measure id. -->
        <MeasureBigNumber
          {measure}
          ephemeralMeasures={$dashboardStore.ephemeralMeasures}
          exact={exactRequestNames.has(measureName)}
          precision={precisionStateFor(measureName, exactContext)}
          onToggleExact={() =>
            toggleExactMeasure(exploreExactSurface.measures, measureName)}
          withTimeseries={false}
          {metricsViewName}
          where={whereFilter}
          ready={timeFilterManager.rangeReady}
        />
      </div>
    {/each}
  </div>
</div>
