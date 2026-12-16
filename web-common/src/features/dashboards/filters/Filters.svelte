<script lang="ts">
  import { DashboardStateSync } from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateSync.svelte.ts";
  import { isUrlTooLong } from "@rilldata/web-common/features/dashboards/url-state/url-length-limits";
  import { getStateManagers } from "../state-managers/state-managers";
  import ExpressionFilters from "./ExpressionFilters.svelte";
  import { untrack } from "svelte";
  import TimeFilters from "@rilldata/web-common/features/dashboards/time-controls/TimeFilters.svelte";

  const StateManagers = getStateManagers();
  const {
    dashboardStore,
    dashboardConfigProvider,
    expressionFilterManager,
    timeFilterManager,
  } = StateManagers;

  let { metricsViewsProvider, yamlConfigProvider } = $derived(
    dashboardConfigProvider,
  );

  let {
    hasTimeSeries,
    timeStart,
    timeEnd,
    timeDimension,
    ready: timeControlsReady,
  } = $derived(timeFilterManager);

  const dashboardStateSync = DashboardStateSync.getFromContext();

  function isUrlTooLongAfterInListFilter(
    dimensionName: string,
    values: string[],
  ) {
    if (!dashboardStateSync) return false;

    // The chip calls this from a `$derived`, and the clone below mutates its own state while it
    // applies the filter, so the whole computation has to be untracked.
    return untrack(() => {
      const tempFilterManger = expressionFilterManager.clone();
      tempFilterManger.dimensionFilterAction(dimensionName, (m) =>
        m.setInList(values, m.exclude),
      );

      const url = dashboardStateSync.getUrlForExploreState(
        $dashboardStore,
        tempFilterManger,
      );
      tempFilterManger.cleanup();
      return isUrlTooLong(url);
    });
  }
</script>

<div class="flex flex-col gap-y-2 size-full">
  {#if hasTimeSeries}
    <TimeFilters
      {timeFilterManager}
      {metricsViewsProvider}
      {yamlConfigProvider}
      config={{
        showTimeDimensionSelector: true,
        showFullRange: true,
        showWatermark: true,
      }}
      context="explore"
    />
  {/if}

  <ExpressionFilters
    {expressionFilterManager}
    {dashboardConfigProvider}
    {timeStart}
    {timeEnd}
    {timeDimension}
    {timeControlsReady}
    {isUrlTooLongAfterInListFilter}
  />
</div>
