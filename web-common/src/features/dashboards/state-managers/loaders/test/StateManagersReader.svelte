<script lang="ts">
  import {
    getStateManagers,
    type StateManagers,
  } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";

  /**
   * Hands the state managers from context to the test,
   * so that its mutations go through the dashboard's filter managers.
   */
  export let onStateManagers: (stateManagers: StateManagers) => void;

  onStateManagers(getStateManagers());
</script>
