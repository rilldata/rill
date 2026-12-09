<script lang="ts">
  import { page } from "$app/stores";
  import SlackSettings from "@rilldata/web-admin/features/organizations/settings/SlackSettings.svelte";

  let organization = $derived($page.params.organization);
  // Set by the admin service when it redirects back here after installing the app in Slack.
  let installed = $derived(
    $page.url.searchParams.get("slack_installed") === "true",
  );
  let installError = $derived($page.url.searchParams.get("slack_error"));
</script>

<SlackSettings {organization} {installed} {installError} />
