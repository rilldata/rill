<!--
  Nested AND/OR Tree Filter Workbench (`whereFilter` + `havingFilter`) for Svelte 5 Headless VBI.
  Mirrors `@visactor/vbi-component`'s recursive FilterTreeEditor with visual logic rails,
  multi-select distinct value chips, live parenthesized expression preview, and atomic Yjs Undo/Redo.
-->
<script lang="ts">
  import type {
    VBIChartBuilder,
    VBIHavingGroup,
    VBIWhereGroup,
  } from "@visactor/vbi";
  import {
    appendClauseToGroup,
    applyFilterTreeToBuilder,
    countFilterLeaves,
    createDefaultFilterLeaf,
    createEmptyFilterGroup,
    formatFilterExpression,
    removeClauseFromTree,
    toggleGroupOperator,
    unwrapGroupInTree,
    updateLeafInTree,
    type VbiFilterRole,
    type VbiFilterTreeGroup,
    type VbiFilterTreeLeaf,
  } from "./filter-tree-model";
  import type { VbiColumnSchema } from "./types";
  import VbiFilterTreeNode from "./VbiFilterTreeNode.svelte";

  interface Props {
    builder: VBIChartBuilder;
    whereFilter: VBIWhereGroup;
    havingFilter: VBIHavingGroup;
    schema: readonly VbiColumnSchema[];
    distinctValuesByField: ReadonlyMap<string, readonly string[]>;
  }

  let {
    builder,
    whereFilter,
    havingFilter,
    schema,
    distinctValuesByField,
  }: Props = $props();

  let activeRole = $state<VbiFilterRole>("whereFilter");

  let schemaByName = $derived.by(() => {
    const map = new Map<string, VbiColumnSchema>();
    for (const col of schema) map.set(col.name, col);
    return map;
  });

  // Use `$state.raw` so Svelte 5 never wraps nested filter clauses in reactive Proxies
  // that would cause `structuredClone()` DataCloneError inside Yjs / VBI.
  let whereDraft = $state.raw<VBIWhereGroup>({
    id: "root",
    op: "and",
    conditions: [],
  });
  let havingDraft = $state.raw<VBIHavingGroup>({
    id: "root",
    op: "and",
    conditions: [],
  });

  // Sync incoming builder DSL changes (e.g. Undo/Redo or preset switches) into drafts.
  let lastSyncedWhereJson = "";
  let lastSyncedHavingJson = "";

  $effect(() => {
    const incomingJson = JSON.stringify(whereFilter);
    if (incomingJson !== lastSyncedWhereJson) {
      lastSyncedWhereJson = incomingJson;
      whereDraft = JSON.parse(incomingJson) as VBIWhereGroup;
    }
  });

  $effect(() => {
    const incomingJson = JSON.stringify(havingFilter);
    if (incomingJson !== lastSyncedHavingJson) {
      lastSyncedHavingJson = incomingJson;
      havingDraft = JSON.parse(incomingJson) as VBIHavingGroup;
    }
  });

  let whereCount = $derived(countFilterLeaves(whereFilter));
  let havingCount = $derived(countFilterLeaves(havingFilter));
  let activeGroup = $derived<VbiFilterTreeGroup>(
    activeRole === "whereFilter" ? whereDraft : havingDraft,
  );
  let expressionPreview = $derived(
    formatFilterExpression(activeGroup, schemaByName),
  );

  function commitTree(nextGroup: VbiFilterTreeGroup): void {
    if (activeRole === "whereFilter") {
      whereDraft = nextGroup as VBIWhereGroup;
    } else {
      havingDraft = nextGroup as VBIHavingGroup;
    }
    applyFilterTreeToBuilder(builder, activeRole, nextGroup);
    const synced = builder.build();
    lastSyncedWhereJson = JSON.stringify(synced.whereFilter);
    lastSyncedHavingJson = JSON.stringify(synced.havingFilter);
  }

  function handleToggleOp(groupId: string): void {
    commitTree(toggleGroupOperator(activeGroup, groupId));
  }

  function handleAddCondition(groupId: string): void {
    const leaf = createDefaultFilterLeaf(
      activeRole,
      schema,
      distinctValuesByField,
    );
    if (!leaf) return;
    commitTree(appendClauseToGroup(activeGroup, groupId, leaf));
  }

  function handleAddSubGroup(groupId: string): void {
    const nextOp = activeGroup.op === "and" ? "or" : "and";
    const firstLeaf = createDefaultFilterLeaf(
      activeRole,
      schema,
      distinctValuesByField,
    );
    const subGroup = createEmptyFilterGroup(
      nextOp,
      firstLeaf ? [firstLeaf] : [],
    );
    commitTree(appendClauseToGroup(activeGroup, groupId, subGroup));
  }

  function handleUpdateLeaf(leafId: string, nextLeaf: VbiFilterTreeLeaf): void {
    commitTree(updateLeafInTree(activeGroup, leafId, nextLeaf));
  }

  function handleRemoveClause(clauseId: string): void {
    commitTree(removeClauseFromTree(activeGroup, clauseId));
  }

  function handleUnwrapGroup(groupId: string): void {
    commitTree(unwrapGroupInTree(activeGroup, groupId));
  }

  function handleClearRole(): void {
    commitTree({
      id: "root",
      op: "and",
      conditions: [],
    } as VbiFilterTreeGroup);
  }
</script>

<div
  class="space-y-2 rounded-md border border-border bg-surface-subtle/70 p-2.5"
  data-testid="vbi-filter-tree"
>
  <!-- WHERE / HAVING role switcher & controls -->
  <div class="flex flex-wrap items-center justify-between gap-2">
    <div class="inline-flex items-center gap-1" role="tablist">
      <button
        type="button"
        role="tab"
        aria-selected={activeRole === "whereFilter"}
        class="inline-flex items-center gap-1.5 rounded px-2 py-0.5 text-[11px] font-medium transition-colors"
        class:bg-surface-active={activeRole === "whereFilter"}
        class:text-fg-accent={activeRole === "whereFilter"}
        class:text-fg-secondary={activeRole !== "whereFilter"}
        onclick={() => (activeRole = "whereFilter")}
        data-testid="vbi-filter-tab-where"
      >
        <span>WHERE · Row Filter</span>
        {#if whereCount > 0}
          <span
            class="rounded-full bg-accent-primary px-1.5 text-[10px] font-semibold text-white"
          >
            {whereCount}
          </span>
        {/if}
      </button>

      <button
        type="button"
        role="tab"
        aria-selected={activeRole === "havingFilter"}
        class="inline-flex items-center gap-1.5 rounded px-2 py-0.5 text-[11px] font-medium transition-colors"
        class:bg-surface-active={activeRole === "havingFilter"}
        class:text-fg-accent={activeRole === "havingFilter"}
        class:text-fg-secondary={activeRole !== "havingFilter"}
        onclick={() => (activeRole = "havingFilter")}
        data-testid="vbi-filter-tab-having"
      >
        <span>HAVING · Post-Agg Filter</span>
        {#if havingCount > 0}
          <span
            class="rounded-full bg-accent-primary px-1.5 text-[10px] font-semibold text-white"
          >
            {havingCount}
          </span>
        {/if}
      </button>
    </div>

    {#if activeGroup.conditions.length > 0}
      <button
        type="button"
        class="rounded px-2 py-0.5 text-[10px] font-medium text-fg-muted hover:text-destructive"
        onclick={handleClearRole}
        data-testid="vbi-filter-clear"
      >
        Clear {activeRole === "whereFilter" ? "WHERE" : "HAVING"}
      </button>
    {/if}
  </div>

  <!-- Live parenthesized expression preview -->
  {#if expressionPreview}
    <div
      class="flex items-center gap-2 rounded border border-border bg-surface-card px-2.5 py-1 text-[11px] font-mono text-fg-secondary overflow-x-auto"
      data-testid="vbi-filter-expression-preview"
    >
      <span
        class="shrink-0 rounded bg-surface-subtle px-1.5 py-0.5 text-[10px] font-semibold uppercase text-fg-muted"
      >
        {activeRole === "whereFilter" ? "WHERE" : "HAVING"}
      </span>
      <span class="whitespace-nowrap text-fg-primary">{expressionPreview}</span>
    </div>
  {/if}

  <!-- Recursive Nested AND/OR Tree -->
  <VbiFilterTreeNode
    group={activeGroup}
    role={activeRole}
    {schema}
    {schemaByName}
    {distinctValuesByField}
    depth={0}
    onToggleOp={handleToggleOp}
    onAddCondition={handleAddCondition}
    onAddSubGroup={handleAddSubGroup}
    onUpdateLeaf={handleUpdateLeaf}
    onRemoveClause={handleRemoveClause}
    onUnwrapGroup={handleUnwrapGroup}
  />
</div>
