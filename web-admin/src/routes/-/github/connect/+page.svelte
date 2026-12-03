<script lang="ts">
  import {
    ADMIN_URL,
    CANONICAL_ADMIN_URL,
  } from "@rilldata/web-admin/client/http-client";
  import { getSafeRedirectURL } from "@rilldata/web-admin/features/authentication/auth-flow-utils";
  import GithubRepoInline from "@rilldata/web-admin/features/projects/github/GithubRepoInline.svelte";
  import CtaButton from "@rilldata/web-common/components/calls-to-action/CTAButton.svelte";
  import CtaContentContainer from "@rilldata/web-common/components/calls-to-action/CTAContentContainer.svelte";
  import CtaHeader from "@rilldata/web-common/components/calls-to-action/CTAHeader.svelte";
  import CtaLayoutContainer from "@rilldata/web-common/components/calls-to-action/CTALayoutContainer.svelte";
  import CtaMessage from "@rilldata/web-common/components/calls-to-action/CTAMessage.svelte";
  import Github from "@rilldata/web-common/components/icons/Github.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  const urlParams = new URLSearchParams(window.location.search);
  // The button continues Rill's own Github flow (on the admin service or this frontend),
  // so a crafted link must not point it at another site or a javascript: URL.
  const redirectURL = getSafeRedirectURL(urlParams.get("redirect"), [
    window.location.origin,
    ADMIN_URL,
    CANONICAL_ADMIN_URL,
  ]);
  const remote = redirectURL
    ? new URL(redirectURL).searchParams.get("remote")
    : null;
</script>

<svelte:head>
  <title>{m.github_connect_to_github()}</title>
</svelte:head>

<CtaLayoutContainer>
  <CtaContentContainer>
    <Github className="w-10 h-10 text-fg-primary" />
    <CtaHeader>{m.github_connect_to_github()}</CtaHeader>
    <CtaMessage>
      {m.github_deploy_continuously()}
    </CtaMessage>
    {#if remote}
      <CtaMessage>
        {m.github_grant_access_to_repo()}<br /><GithubRepoInline
          gitRemote={remote}
        />
      </CtaMessage>
    {/if}
    {#if redirectURL}
      <div class="mt-4 w-full flex justify-center">
        <CtaButton variant="primary" href={redirectURL} rel="external">
          {m.github_connect_to_github()}
        </CtaButton>
      </div>
    {:else}
      <CtaMessage>{m.github_connect_invalid_link()}</CtaMessage>
    {/if}
  </CtaContentContainer>
</CtaLayoutContainer>
