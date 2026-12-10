<script lang="ts">
  import { ADMIN_URL } from "@rilldata/web-admin/client/http-client";
  import { isHTTPURL } from "@rilldata/web-admin/features/authentication/auth-flow-utils";
  import { createDeliberateActionGate } from "@rilldata/web-admin/features/authentication/deliberate-action-gate";
  import CtaButton from "@rilldata/web-common/components/calls-to-action/CTAButton.svelte";
  import CtaContentContainer from "@rilldata/web-common/components/calls-to-action/CTAContentContainer.svelte";
  import CtaHeader from "@rilldata/web-common/components/calls-to-action/CTAHeader.svelte";
  import CtaLayoutContainer from "@rilldata/web-common/components/calls-to-action/CTALayoutContainer.svelte";
  import CtaMessage from "@rilldata/web-common/components/calls-to-action/CTAMessage.svelte";
  import RillLogoSquareNegative from "@rilldata/web-common/components/icons/RillLogoSquareNegative.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { onMount } from "svelte";
  import type { PageData } from "./$types";

  export let data: PageData;

  $: ({ user } = data);

  type AuthorizationRequest = {
    client_name: string;
    redirect_uri: string;
  };

  const consentURL = `${ADMIN_URL}/auth/oauth/consent`;
  const requestID = new URLSearchParams(window.location.search).get(
    "request_id",
  );

  // Approve only works once the user has had time to see this page (see createDeliberateActionGate).
  const canApprove = createDeliberateActionGate();

  let authRequest: AuthorizationRequest | undefined;
  let redirectHost = "";
  let actionTaken = false;
  let errorMsg = "";

  onMount(async () => {
    if (!requestID) {
      errorMsg = m.auth_oauth_consent_invalid_request();
      return;
    }

    try {
      const params = new URLSearchParams({ request_id: requestID });
      const response = await fetch(`${consentURL}?${params.toString()}`, {
        credentials: "include",
      });
      if (!response.ok) {
        errorMsg = `${m.auth_oauth_consent_load_failed()}: ${await response.text()}`;
        return;
      }
      authRequest = (await response.json()) as AuthorizationRequest;
      redirectHost = new URL(authRequest.redirect_uri).host;
    } catch {
      errorMsg = m.auth_oauth_consent_load_failed();
    }
  });

  async function decide(decision: "approve" | "deny") {
    if (!requestID) return;
    actionTaken = true;
    try {
      // A form body keeps this a simple CORS request; the server only accepts the decision in a POST body.
      const response = await fetch(consentURL, {
        method: "POST",
        credentials: "include",
        body: new URLSearchParams({ request_id: requestID, decision }),
      });
      if (!response.ok) {
        errorMsg = `${m.auth_oauth_consent_decision_failed()}: ${await response.text()}`;
        return;
      }
      const { redirect_url } = (await response.json()) as {
        redirect_url: unknown;
      };
      if (!isHTTPURL(redirect_url)) {
        errorMsg = m.auth_oauth_consent_decision_failed();
        return;
      }
      window.location.assign(redirect_url);
    } catch {
      errorMsg = m.auth_oauth_consent_decision_failed();
    }
  }
</script>

<svelte:head>
  <meta name="description" content={m.auth_oauth_consent_meta_description()} />
</svelte:head>

<CtaLayoutContainer>
  <CtaContentContainer>
    <RillLogoSquareNegative size="84px" />
    {#if authRequest}
      <CtaHeader>
        {m.auth_oauth_consent_title({ client: authRequest.client_name })}
      </CtaHeader>
      <CtaMessage>
        {m.auth_oauth_consent_description({
          client: authRequest.client_name,
          email: user?.email ?? "",
        })}
      </CtaMessage>
      <div class="flex flex-col items-center gap-y-2">
        <CtaMessage>{m.auth_oauth_consent_redirect()}</CtaMessage>
        <div
          class="px-2 py-1 rounded-sm text-lg bg-gray-100 text-fg-primary font-mono break-all"
        >
          {redirectHost}
        </div>
      </div>
      <CtaMessage>{m.auth_oauth_consent_warning()}</CtaMessage>

      <div class="flex flex-col gap-y-4 w-[400px] max-w-full">
        <CtaButton
          variant="primary"
          onClick={() => decide("approve")}
          disabled={actionTaken || !$canApprove}
          >{m.auth_oauth_consent_approve()}</CtaButton
        >
        <CtaButton
          variant="secondary"
          onClick={() => decide("deny")}
          disabled={actionTaken}>{m.auth_oauth_consent_deny()}</CtaButton
        >
      </div>
    {:else if !errorMsg}
      <CtaMessage>{m.common_loading()}</CtaMessage>
    {/if}

    {#if errorMsg}
      <p class="text-md text-red-400 font-bold mb-6">{errorMsg}</p>
    {/if}
  </CtaContentContainer>
</CtaLayoutContainer>
