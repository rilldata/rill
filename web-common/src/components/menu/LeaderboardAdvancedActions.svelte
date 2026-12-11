<script lang="ts">
  import IconButton from "@rilldata/web-common/components/button/IconButton.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import ThreeDot from "@rilldata/web-common/components/icons/ThreeDot.svelte";
  import {
    Popover,
    PopoverContent,
    PopoverTrigger,
  } from "@rilldata/web-common/components/popover";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  interface Props {
    isOpen: boolean;
    toggle: () => void;
  }

  let { isOpen = $bindable(), toggle }: Props = $props();

  const {
    selectors: {
      leaderboard: { leaderboardShowContextForAllMeasures },
    },
    timeFilterManager,
  } = getStateManagers();
</script>

<Popover bind:open={isOpen}>
  <PopoverTrigger>
    <IconButton rounded active={isOpen}>
      <ThreeDot size="16px" />
    </IconButton>
  </PopoverTrigger>
  <PopoverContent
    align="start"
    side="bottom"
    class="flex flex-row items-center justify-between gap-x-2 w-[286px] px-3.5 py-2.5"
  >
    <span>{m.explore_show_context_for_all_measures()}</span>
    <Switch
      theme
      checked={$leaderboardShowContextForAllMeasures}
      onCheckedChange={() => {
        // The context columns need a time comparison.
        if (!timeFilterManager.showComparison) {
          timeFilterManager.setShowComparison(true);
        }

        // Avoid race condition
        setTimeout(() => toggle(), 0);
      }}
      small
    />
  </PopoverContent>
</Popover>
