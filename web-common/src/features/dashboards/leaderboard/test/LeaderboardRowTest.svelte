<script lang="ts">
  import * as Tooltip from "@rilldata/web-common/components/tooltip-v2";
  import type { ComponentProps } from "svelte";
  import LeaderboardRow from "../LeaderboardRow.svelte";

  // Renders a single leaderboard row the way `Leaderboard` does:
  // inside a table body, under the tooltip provider the app layout supplies.
  let { rowProps }: { rowProps: ComponentProps<typeof LeaderboardRow> } =
    $props();
</script>

<Tooltip.Provider>
  <table>
    <tbody>
      <LeaderboardRow {...rowProps} />
    </tbody>
  </table>
</Tooltip.Provider>
