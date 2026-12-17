<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { goto } from "$app/navigation";
  import { page } from "$app/stores";
  import ShareProjectForm from "@rilldata/web-admin/features/projects/user-management/ShareProjectForm.svelte";
  import { Button } from "@rilldata/web-common/components/button";
  import {
    Popover,
    PopoverContent,
    PopoverTrigger,
  } from "@rilldata/web-common/components/popover";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { copyWithAdditionalArguments } from "@rilldata/web-common/lib/url-utils.ts";
  import { Share } from "lucide-svelte";
  import { onMount } from "svelte";

  export let organization: string;
  export let project: string;
  export let manageProject: boolean;
  export let manageProjectAdmins: boolean;
  export let manageOrgAdmins: boolean;
  export let manageOrgMembers: boolean;
  export let readOrgMembers: boolean;

  let open = false;

  onMount(() => {
    if ($page.url.searchParams.get("share") === "true") {
      // If we are showing the share popover directly, then unset the param from the url.
      // This prevents the user from saving/sharing a url that would open the share popover.
      void goto(copyWithAdditionalArguments($page.url, {}, { share: false }), {
        replaceState: true,
      });
      open = true;
    }
  });
</script>

<Popover bind:open>
  <PopoverTrigger>
    {#snippet child({ props })}
      <Tooltip distance={8} suppress={open}>
        <!-- On phones the label costs too much header width, so the button
             collapses to its icon; the aria-label keeps the accessible name. -->
        <Button
          {...props}
          type="secondary"
          selected={open}
          label={m.project_share()}
        >
          <Share size="16px" class="sm:hidden" />
          <span class="hidden sm:inline">{m.project_share()}</span>
        </Button>
        <TooltipContent slot="tooltip-content"
          >{m.project_share_tooltip()}</TooltipContent
        >
      </Tooltip>
    {/snippet}
  </PopoverTrigger>
  <PopoverContent
    align="end"
    class="w-[min(520px,calc(100vw-2rem))]"
    padding="0"
  >
    <ShareProjectForm
      {organization}
      {project}
      {manageProject}
      {manageProjectAdmins}
      {manageOrgAdmins}
      {manageOrgMembers}
      {readOrgMembers}
      enabled={open}
    />
  </PopoverContent>
</Popover>
