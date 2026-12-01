<script lang="ts">
  import {
    createAdminServiceGetOrganization,
    createAdminServiceUpdateOrganization,
    getAdminServiceGetOrganizationQueryKey,
    type RpcStatus,
  } from "@rilldata/web-admin/client";
  import SettingsContainer from "@rilldata/web-admin/features/organizations/settings/SettingsContainer.svelte";
  import Label from "@rilldata/web-common/components/forms/Label.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import DelayedCircleOutlineSpinner from "@rilldata/web-common/components/spinner/DelayedCircleOutlineSpinner.svelte";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import type { AxiosError } from "axios";

  // A switch that allows something across the org. The org stores the opposite, in one of its `disable*` fields,
  // so that the field's default (false) allows it.
  let {
    organization,
    setting,
    title,
    description,
    learnMoreHref,
  }: {
    organization: string;
    setting: "disableProjectDomainAccess" | "disablePublicUrls";
    title: string;
    description: string;
    learnMoreHref: string;
  } = $props();

  let orgResp = $derived(createAdminServiceGetOrganization(organization));
  let allowed = $derived(!$orgResp.data?.organization?.[setting]);

  const updateOrgMutation = createAdminServiceUpdateOrganization();

  // Bits UI toggles on Space and Enter without a click event, so this runs on the checked change.
  async function toggle(checked: boolean) {
    try {
      await $updateOrgMutation.mutateAsync({
        org: organization,
        data: { [setting]: !checked },
      });
      await queryClient.invalidateQueries({
        queryKey: getAdminServiceGetOrganizationQueryKey(organization),
      });
    } catch (e) {
      eventBus.emit("notification", {
        type: "error",
        message:
          (e as AxiosError<RpcStatus>).response?.data?.message ??
          (e as Error).message,
      });
    }
  }
</script>

<SettingsContainer {title}>
  <div class="mt-1 flex flex-row items-center gap-x-2">
    <Label for={setting} class="font-normal text-fg-secondary text-sm">
      {description}
      <a target="_blank" rel="noopener noreferrer" href={learnMoreHref}>
        {m.settings_learn_more()}
      </a>
    </Label>
    <div class="grow"></div>
    <DelayedCircleOutlineSpinner isLoading={$updateOrgMutation.isPending}>
      <Switch
        checked={allowed}
        disabled={!$orgResp.data}
        id={setting}
        onCheckedChange={toggle}
      />
    </DelayedCircleOutlineSpinner>
  </div>
</SettingsContainer>
