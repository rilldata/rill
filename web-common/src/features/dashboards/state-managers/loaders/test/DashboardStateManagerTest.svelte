<script lang="ts">
  import type { CompoundQueryResult } from "@rilldata/web-common/features/compound-query-result";
  import DashboardStateManager from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateManager.svelte";
  import StateManagersProvider from "@rilldata/web-common/features/dashboards/state-managers/StateManagersProvider.svelte";
  import { AD_BIDS_METRICS_NAME } from "@rilldata/web-common/features/dashboards/stores/test-data/data";
  import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import StateManagersReader from "./StateManagersReader.svelte";

  /**
   * Test component that adds some text to assert dashboard load.
   * DashboardStateManager reads the state managers from context, so it is nested under
   * StateManagersProvider the same way the app nests it.
   */
  export let exploreName: string;
  export let bookmarkUrlParams:
    | CompoundQueryResult<URLSearchParams | null>
    | undefined = undefined;
  export let disableMostRecentDashboardState: boolean = false;
  export let disableInitSessionDashboardState: boolean = false;
  export let onLoad: () => void = () => {};
  export let onStateManagers: (stateManagers: StateManagers) => void = () => {};
</script>

<StateManagersProvider metricsViewName={AD_BIDS_METRICS_NAME} {exploreName}>
  <StateManagersReader {onStateManagers} />
  <DashboardStateManager
    {exploreName}
    {bookmarkUrlParams}
    {disableMostRecentDashboardState}
    {disableInitSessionDashboardState}
    {onLoad}
  >
    <div>Dashboard loaded!</div>
  </DashboardStateManager>
</StateManagersProvider>
