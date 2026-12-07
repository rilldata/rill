<script lang="ts">
  import { afterNavigate } from "$app/navigation";
  import type { EditorView } from "@codemirror/view";
  import { customYAMLwithJSONandSQL } from "@rilldata/web-common/components/editor/presets/yamlWithJsonAndSql";
  import { GeneratingMessage } from "@rilldata/web-common/components/generating-message";
  import { generatingCanvasFilePath } from "@rilldata/web-common/features/canvas/ai-generation/generateCanvas";
  import { generatingComponentFilePath } from "@rilldata/web-common/features/custom-viz/examples/import-with-ai";
  import Editor from "@rilldata/web-common/features/editor/Editor.svelte";
  import FileWorkspaceHeader from "@rilldata/web-common/features/editor/FileWorkspaceHeader.svelte";
  import { getExtensionsForFile } from "@rilldata/web-common/features/editor/getExtensionsForFile";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { directoryState } from "@rilldata/web-common/features/file-explorer/directory-store";
  import type { FileArtifact } from "@rilldata/web-common/features/entity-management/file-artifact";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import CanvasWorkspace from "@rilldata/web-common/features/workspaces/CanvasWorkspace.svelte";
  import ComponentWorkspace from "@rilldata/web-common/features/workspaces/ComponentWorkspace.svelte";
  import ExploreWorkspace from "@rilldata/web-common/features/workspaces/ExploreWorkspace.svelte";
  import MetricsWorkspace from "@rilldata/web-common/features/workspaces/MetricsWorkspace.svelte";
  import ModelWorkspace from "@rilldata/web-common/features/workspaces/ModelWorkspace.svelte";
  import NotificationTemplateWorkspace from "@rilldata/web-common/features/workspaces/NotificationTemplateWorkspace.svelte";
  import ParquetWorkspace from "@rilldata/web-common/features/workspaces/ParquetWorkspace.svelte";
  import WorkspaceContainer from "@rilldata/web-common/layout/workspace/WorkspaceContainer.svelte";
  import WorkspaceEditorContainer from "@rilldata/web-common/layout/workspace/WorkspaceEditorContainer.svelte";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient.js";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { onMount } from "svelte";
  import { getReadonlyNotice } from "@rilldata/web-common/features/entity-management/actions/protected-files.ts";
  import McpConnectorInspector from "@rilldata/web-common/features/connectors/mcp/McpConnectorInspector.svelte";
  import SmtpConnectorInspector from "@rilldata/web-common/features/connectors/email/SmtpConnectorInspector.svelte";
  import ReconcileWarningPanel from "@rilldata/web-common/features/entity-management/ReconcileWarningPanel.svelte";

  const workspaces = new Map([
    [ResourceKind.Source, ModelWorkspace],
    [ResourceKind.Model, ModelWorkspace],
    [ResourceKind.MetricsView, MetricsWorkspace],
    [ResourceKind.Explore, ExploreWorkspace],
    [ResourceKind.Canvas, CanvasWorkspace],
    [null, null],
    [undefined, null],
  ]);

  let { fileArtifact }: { fileArtifact: FileArtifact } = $props();

  // Needed to get the correct type
  let editor: EditorView | null = $state(null);

  let {
    autoSave,
    hasUnsavedChanges,
    fileName,
    resourceName,
    inferredResourceKind,
    path,
    managed,
    getResource,
    getParseError,
    remoteContent,
  } = $derived(fileArtifact);
  let notice = $derived(getReadonlyNotice(path));

  let resourceKind = $derived($resourceName?.kind as ResourceKind | undefined);

  const { customComponents } = featureFlags;

  let kind = $derived(resourceKind ?? $inferredResourceKind);
  let WorkspaceComponent = $derived(
    kind === ResourceKind.Component && $customComponents
      ? ComponentWorkspace
      : kind === ResourceKind.NotificationTemplate
        ? NotificationTemplateWorkspace
        : workspaces.get(kind),
  );

  let resourceQuery = $derived(getResource(queryClient));

  let resource = $derived($resourceQuery.data);
  let extensions = $derived(
    resourceKind === ResourceKind.API
      ? [customYAMLwithJSONandSQL]
      : getExtensionsForFile(path),
  );

  let parseErrorQuery = $derived(getParseError(queryClient));
  let parseError = $derived($parseErrorQuery);

  let isGeneratingThisFile = $derived($generatingCanvasFilePath === path);
  let isImportingThisComponent = $derived(
    $generatingComponentFilePath === path,
  );

  // Connector files for external MCP servers get a side panel with the server's status and tools
  let isMcpConnector = $derived(
    resourceKind === ResourceKind.Connector &&
      resource?.connector?.spec?.driver === "mcp",
  );

  // Connector files for SMTP servers get a side panel with what sends through them and a test send
  let isSmtpConnector = $derived(
    resourceKind === ResourceKind.Connector &&
      resource?.connector?.spec?.driver === "smtp",
  );

  onMount(() => {
    expandDirectory(path);
  });

  afterNavigate(() => {
    expandDirectory(path);
  });

  function expandDirectory(filePath: string) {
    const directory = filePath.split("/").slice(0, -1).join("/");
    directoryState.expand(directory);
  }
</script>

<svelte:head>
  <!-- i18n-ignore: product name in the document title -->
  <title>Rill Developer | {fileName}</title>
</svelte:head>

<div class="flex h-full overflow-hidden">
  <div class="flex-1 overflow-hidden">
    {#if isGeneratingThisFile}
      <GeneratingMessage title={m.add_asset_generating_canvas_dashboard()} />
    {:else if isImportingThisComponent}
      <GeneratingMessage
        title={m.component_importing_example_with_ai()}
        description=""
      />
    {:else if fileArtifact.isPreviewableDataFile}
      <ParquetWorkspace {fileArtifact} />
    {:else if WorkspaceComponent}
      <WorkspaceComponent {fileArtifact} />
    {:else}
      <WorkspaceContainer inspector={isMcpConnector || isSmtpConnector}>
        <FileWorkspaceHeader
          slot="header"
          {fileArtifact}
          {resource}
          resourceKind={resourceKind ?? $inferredResourceKind ?? undefined}
          hasUnsavedChanges={$hasUnsavedChanges}
        />
        <svelte:fragment slot="body">
          {#if managed && notice}
            <div class="flex flex-col size-full items-center justify-center">
              {@render notice()}
            </div>
          {:else}
            <div class="size-full overflow-hidden flex flex-col">
              <WorkspaceEditorContainer
                {resource}
                {parseError}
                remoteContent={$remoteContent}
              >
                <Editor
                  {fileArtifact}
                  {extensions}
                  bind:editor
                  bind:autoSave={$autoSave}
                />
              </WorkspaceEditorContainer>
              <!-- Such as rill.yaml's warnings about defaults that name missing resources. -->
              <ReconcileWarningPanel {fileArtifact} />
            </div>
          {/if}
        </svelte:fragment>
        <svelte:fragment slot="inspector">
          {#if isMcpConnector && $resourceName?.name}
            <McpConnectorInspector
              {resource}
              connectorName={$resourceName.name}
            />
          {:else if isSmtpConnector && $resourceName?.name}
            <SmtpConnectorInspector
              {resource}
              connectorName={$resourceName.name}
            />
          {/if}
        </svelte:fragment>
      </WorkspaceContainer>
    {/if}
  </div>
</div>
