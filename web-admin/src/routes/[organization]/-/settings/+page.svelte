<script lang="ts">
  import { page } from "$app/stores";
  import ChoosePlanDialog from "@rilldata/web-admin/features/billing/plans/dialog/ChoosePlanDialog.svelte";
  import DangerZone from "@rilldata/web-admin/components/danger-zone/DangerZone.svelte";
  import DeleteOrg from "@rilldata/web-admin/features/organizations/settings/DeleteOrg.svelte";
  import FaviconSettings from "@rilldata/web-admin/features/organizations/settings/FaviconSettings.svelte";
  import LogoSettings from "@rilldata/web-admin/features/organizations/settings/LogoSettings.svelte";
  import OrgNameSettings from "@rilldata/web-admin/features/organizations/settings/OrgNameSettings.svelte";
  import OrgDomainAllowListSettings from "@rilldata/web-admin/features/organizations/settings/OrgDomainAllowListSettings.svelte";
  import OrgAllowSettingSwitch from "@rilldata/web-admin/features/organizations/settings/OrgAllowSettingSwitch.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { PageData } from "./$types";

  export let data: PageData;

  $: ({ showUpgradeDialog, organization: organizationObj } = data);

  $: ({
    logoUrl: organizationLogoUrl,
    logoDarkUrl: organizationLogoDarkUrl,
    faviconUrl: organizationFaviconUrl,
  } = organizationObj ?? {});

  $: organization = $page.params.organization;
</script>

<OrgNameSettings {organization} />
<LogoSettings {organization} {organizationLogoUrl} {organizationLogoDarkUrl} />
<FaviconSettings {organization} {organizationFaviconUrl} />
<OrgDomainAllowListSettings {organization} />
<OrgAllowSettingSwitch
  {organization}
  setting="disableProjectDomainAccess"
  title={m.settings_project_domain_access_title()}
  description={m.settings_project_domain_access_description()}
  learnMoreHref="https://docs.rilldata.com/guide/administration/users-and-access/user-management#project-domain-access"
/>
<OrgAllowSettingSwitch
  {organization}
  setting="disablePublicUrls"
  title={m.settings_public_urls_title()}
  description={m.settings_public_urls_description()}
  learnMoreHref="https://docs.rilldata.com/guide/dashboards/public-urls#turning-off-public-urls-for-an-organization"
/>

<DangerZone>
  <DeleteOrg {organization} />
</DangerZone>

{#if showUpgradeDialog}
  <ChoosePlanDialog open {organization} type="base" />
{/if}
