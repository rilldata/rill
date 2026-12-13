<script lang="ts">
  import CancelCircleInverse from "@rilldata/web-common/components/icons/CancelCircleInverse.svelte";
  import CheckCircleOutline from "@rilldata/web-common/components/icons/CheckCircleOutline.svelte";
  import ReportIcon from "@rilldata/web-common/components/icons/ReportIcon.svelte";
  import cronstrue from "cronstrue";
  import ProjectAccessControls from "../../projects/ProjectAccessControls.svelte";
  import { formatRunDate } from "../tableUtils";
  import ReportOwnerBullet from "./ReportOwnerBullet.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let organization: string;
  export let project: string;
  export let id: string;
  export let title: string;
  export let lastRun: string | undefined;
  export let timeZone: string;
  export let frequency: string;
  export let ownerId: string;
  export let lastRunErrorMessage: string | undefined;

  // A report without a cron has no schedule to show.
  // cronstrue throws on syntax the runtime accepts, such as "@every 1h", so show those as written.
  let humanReadableFrequency = "";
  if (frequency) {
    try {
      humanReadableFrequency = cronstrue.toString(frequency);
    } catch {
      humanReadableFrequency = frequency;
    }
  }
</script>

<a
  href={`reports/${id}`}
  class="flex flex-col gap-y-1 group px-4 py-2.5 w-full h-full"
>
  <div class="flex gap-x-2 items-center min-h-[20px]">
    <ReportIcon size={"14px"} />
    <span
      class="text-fg-primary text-sm font-semibold group-hover:text-accent-primary-action truncate"
    >
      {title}
    </span>
    {#if lastRun}
      {#if lastRunErrorMessage}
        <CancelCircleInverse className="text-red-500 shrink-0" />
      {:else}
        <CheckCircleOutline className="text-primary-500 shrink-0" />
      {/if}
    {/if}
  </div>
  <div
    class="flex gap-x-1 text-fg-secondary text-xs font-normal min-h-[16px] overflow-hidden"
  >
    {#if !lastRun}
      <span class="shrink-0">{m.report_hasnt_run_yet()}</span>
    {:else}
      <span class="shrink-0"
        >{m.report_last_run({ time: formatRunDate(lastRun, timeZone) })}</span
      >
    {/if}
    {#if humanReadableFrequency}
      <span class="shrink-0">•</span>
      <span class="shrink-0 truncate">{humanReadableFrequency}</span>
    {/if}
    <ProjectAccessControls {organization} {project}>
      <svelte:fragment slot="manage-project">
        <span class="shrink-0">•</span>
        <ReportOwnerBullet {organization} {project} {ownerId} />
      </svelte:fragment>
    </ProjectAccessControls>
  </div>
</a>
