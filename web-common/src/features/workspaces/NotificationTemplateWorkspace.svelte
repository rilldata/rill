<!--
  Workspace for notification template files: the YAML next to a preview of the emails the template produces.
  The header's inspector toggle shows and hides the preview.
-->
<script lang="ts">
  import { goto } from "$app/navigation";
  import type { EditorView } from "@codemirror/view";
  import Editor from "@rilldata/web-common/features/editor/Editor.svelte";
  import { getExtensionsForFile } from "@rilldata/web-common/features/editor/getExtensionsForFile";
  import { handleEntityRename } from "@rilldata/web-common/features/entity-management/actions/ui-actions";
  import { getNameFromFile } from "@rilldata/web-common/features/entity-management/entity-mappers";
  import type { FileArtifact } from "@rilldata/web-common/features/entity-management/file-artifact";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import NotificationTemplatePreview from "@rilldata/web-common/features/notification-templates/NotificationTemplatePreview.svelte";
  import {
    WorkspaceContainer,
    WorkspaceHeader,
  } from "@rilldata/web-common/layout/workspace";
  import WorkspaceEditorContainer from "@rilldata/web-common/layout/workspace/WorkspaceEditorContainer.svelte";
  import { workspaces } from "@rilldata/web-common/layout/workspace/workspace-stores";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";

  let { fileArtifact }: { fileArtifact: FileArtifact } = $props();

  const runtimeClient = useRuntimeClient();

  let editor: EditorView | null = $state(null);

  let {
    autoSave,
    path: filePath,
    fileName,
    getResource,
    getParseError,
    remoteContent,
    hasUnsavedChanges,
  } = $derived(fileArtifact);

  let resourceQuery = $derived(getResource(queryClient));
  let resource = $derived($resourceQuery.data);
  let parseErrorQuery = $derived(getParseError(queryClient));
  let parseError = $derived($parseErrorQuery);

  let templateName = $derived(
    resource?.meta?.name?.name ?? getNameFromFile(filePath),
  );
  let spec = $derived(resource?.notificationTemplate?.spec);
  let defaultLabel = $derived(
    spec?.defaultForReports && spec?.defaultForAlerts
      ? m.notification_template_default_for_both()
      : spec?.defaultForReports
        ? m.notification_template_default_for_reports()
        : spec?.defaultForAlerts
          ? m.notification_template_default_for_alerts()
          : "",
  );

  let previewVisible = $derived(workspaces.get(filePath).inspector.visible);

  async function onTitleChange(newTitle: string) {
    const newRoute = await handleEntityRename(
      runtimeClient,
      newTitle,
      filePath,
      fileName,
    );
    if (newRoute) await goto(newRoute);
  }
</script>

<WorkspaceContainer inspector={false}>
  <WorkspaceHeader
    slot="header"
    {filePath}
    {resource}
    hasUnsavedChanges={$hasUnsavedChanges}
    titleInput={fileName}
    {onTitleChange}
    resourceKind={ResourceKind.NotificationTemplate}
  >
    {#snippet cta()}
      {#if defaultLabel}
        <span
          class="text-xs font-medium rounded-full px-2 py-0.5 bg-primary-50 text-primary-700 whitespace-nowrap"
          data-testid="notification-template-default"
        >
          {defaultLabel}
        </span>
      {/if}
    {/snippet}
  </WorkspaceHeader>

  <svelte:fragment slot="body">
    <div class="flex size-full gap-x-4">
      <div class="flex-1 min-w-0 h-full">
        <WorkspaceEditorContainer
          {resource}
          {parseError}
          remoteContent={$remoteContent}
          {filePath}
        >
          <Editor
            bind:editor
            {fileArtifact}
            extensions={getExtensionsForFile(filePath)}
            bind:autoSave={$autoSave}
          />
        </WorkspaceEditorContainer>
      </div>
      {#if $previewVisible}
        <aside
          class="preview-panel"
          aria-label={m.notification_template_preview_title()}
        >
          <NotificationTemplatePreview {templateName} {resource} />
        </aside>
      {/if}
    </div>
  </svelte:fragment>
</WorkspaceContainer>

<style lang="postcss">
  .preview-panel {
    @apply h-full flex-none overflow-hidden border rounded-[2px] bg-surface-background p-3;
    width: min(50%, 720px);
  }
</style>
