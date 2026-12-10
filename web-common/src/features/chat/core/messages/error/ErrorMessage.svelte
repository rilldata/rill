<script lang="ts">
  import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import ErrorComponent from "@rilldata/web-common/features/chat/core/messages/Error.svelte";
  import { extractMessageText } from "@rilldata/web-common/features/chat/core/utils.ts";
  import { formatTransportError } from "@rilldata/web-common/features/chat/core/errors.ts";

  let { message }: { message: Message } = $props();
  let errorMessage = $derived(extractMessageText(message));
  let headline = $derived(formatTransportError(new Error(errorMessage)));
</script>

<ErrorComponent {headline} error={errorMessage} />
