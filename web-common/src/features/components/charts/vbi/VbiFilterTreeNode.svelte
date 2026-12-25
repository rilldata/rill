<!--
  Recursive Nested AND/OR Filter Tree Group Node (Svelte 5).
  Renders a visual logic rail (clickable AND / OR pill), condition rows with
  field-type-aware operators + distinct-value multi-select, and nested sub-groups.
-->
<script lang="ts">
  import type { VBIHavingFilter, VBIWhereFilter } from "@visactor/vbi";
  import {
    HAVING_AGG_OPTIONS,
    getOperatorOption,
    getOperatorsForFieldType,
    isFilterGroup,
    type VbiFilterRole,
    type VbiFilterTreeClause,
    type VbiFilterTreeGroup,
    type VbiFilterTreeLeaf,
    type VbiHavingAggFunc,
  } from "./filter-tree-model";
  import type { VbiColumnSchema } from "./types";
  import VbiFilterTreeNode from "./VbiFilterTreeNode.svelte";

  interface Props {
    group: VbiFilterTreeGroup;
    role: VbiFilterRole;
    schema: readonly VbiColumnSchema[];
    schemaByName: ReadonlyMap<string, VbiColumnSchema>;
    distinctValuesByField: ReadonlyMap<string, readonly string[]>;
    depth?: number;
    onToggleOp: (groupId: string) => void;
    onAddCondition: (groupId: string) => void;
    onAddSubGroup: (groupId: string) => void;
    onUpdateLeaf: (leafId: string, nextLeaf: VbiFilterTreeLeaf) => void;
    onRemoveClause: (clauseId: string) => void;
    onUnwrapGroup: (groupId: string) => void;
  }

  let {
    group,
    role,
    schema,
    schemaByName,
    distinctValuesByField,
    depth = 0,
    onToggleOp,
    onAddCondition,
    onAddSubGroup,
    onUpdateLeaf,
    onRemoveClause,
    onUnwrapGroup,
  }: Props = $props();

  let isOr = $derived(group.op === "or");
  let selectableFields = $derived(
    role === "havingFilter"
      ? schema.filter((col) => col.type === "number").length > 0
        ? schema.filter((col) => col.type === "number")
        : schema
      : schema,
  );

  function handleFieldChange(leaf: VbiFilterTreeLeaf, nextField: string): void {
    const col = schemaByName.get(nextField);
    const ops = getOperatorsForFieldType(col?.type, role);
    const nextOp = ops.some((o) => o.value === leaf.op)
      ? leaf.op
      : ops[0].value;
    const opMeta = getOperatorOption(nextOp, col?.type, role);

    let nextValue: unknown = "";
    if (opMeta.arity === "none") {
      nextValue = undefined;
    } else if (opMeta.arity === "multi") {
      const sample = distinctValuesByField.get(nextField)?.[0];
      nextValue = sample !== undefined ? [sample] : [];
    } else if (opMeta.arity === "range") {
      nextValue = col?.type === "number" ? [0, 100000] : ["", ""];
    } else if (col?.type === "number" || role === "havingFilter") {
      nextValue = 0;
    } else {
      nextValue = distinctValuesByField.get(nextField)?.[0] ?? "";
    }

    if (role === "havingFilter") {
      const havingLeaf = leaf as VBIHavingFilter;
      onUpdateLeaf(leaf.id, {
        ...havingLeaf,
        field: nextField,
        op: nextOp,
        value: nextValue,
      });
    } else {
      const whereLeaf = leaf as VBIWhereFilter;
      onUpdateLeaf(leaf.id, {
        ...whereLeaf,
        field: nextField,
        op: nextOp,
        value: nextValue,
      } as VBIWhereFilter);
    }
  }

  function handleAggChange(
    leaf: VbiFilterTreeLeaf,
    nextFunc: VbiHavingAggFunc,
  ): void {
    const havingLeaf = leaf as VBIHavingFilter;
    onUpdateLeaf(leaf.id, {
      ...havingLeaf,
      aggregate: { func: nextFunc },
    });
  }

  function handleOpChange(leaf: VbiFilterTreeLeaf, nextOp: string): void {
    const col = schemaByName.get(leaf.field);
    const opMeta = getOperatorOption(nextOp, col?.type, role);
    let nextValue = leaf.value;

    if (opMeta.arity === "none") {
      nextValue = undefined;
    } else if (opMeta.arity === "multi") {
      if (!Array.isArray(nextValue)) {
        const currentStr =
          nextValue !== undefined && nextValue !== ""
            ? [String(nextValue)]
            : [];
        const fallback =
          distinctValuesByField.get(leaf.field)?.slice(0, 2) ?? [];
        nextValue = currentStr.length > 0 ? currentStr : fallback;
      }
    } else if (opMeta.arity === "range") {
      if (!Array.isArray(nextValue) || nextValue.length !== 2) {
        nextValue =
          col?.type === "number" || role === "havingFilter"
            ? [0, 200000]
            : ["", ""];
      }
    } else {
      if (Array.isArray(nextValue)) {
        nextValue = nextValue[0] ?? "";
      }
      if (
        (col?.type === "number" || role === "havingFilter") &&
        (nextValue === "" || nextValue === undefined)
      ) {
        nextValue = 0;
      }
    }

    onUpdateLeaf(leaf.id, {
      ...leaf,
      op: nextOp,
      value: nextValue,
    } as VbiFilterTreeLeaf);
  }

  function handleScalarValueChange(
    leaf: VbiFilterTreeLeaf,
    raw: string,
    isNumeric: boolean,
  ): void {
    const parsed = isNumeric ? (raw.trim() === "" ? "" : Number(raw)) : raw;
    onUpdateLeaf(leaf.id, {
      ...leaf,
      value: parsed,
    } as VbiFilterTreeLeaf);
  }

  function handleRangeChange(
    leaf: VbiFilterTreeLeaf,
    boundIndex: 0 | 1,
    raw: string,
    isNumeric: boolean,
  ): void {
    const current = Array.isArray(leaf.value) ? [...leaf.value] : ["", ""];
    current[boundIndex] = isNumeric
      ? raw.trim() === ""
        ? ""
        : Number(raw)
      : raw;
    onUpdateLeaf(leaf.id, {
      ...leaf,
      value: [current[0] ?? "", current[1] ?? ""],
    } as VbiFilterTreeLeaf);
  }

  function toggleMultiValue(leaf: VbiFilterTreeLeaf, candidate: string): void {
    const current = Array.isArray(leaf.value) ? leaf.value.map(String) : [];
    const exists = current.includes(candidate);
    const next = exists
      ? current.filter((v) => v !== candidate)
      : [...current, candidate];
    onUpdateLeaf(leaf.id, {
      ...leaf,
      value: next,
    } as VbiFilterTreeLeaf);
  }

  function getMultiSelected(leaf: VbiFilterTreeLeaf): string[] {
    return Array.isArray(leaf.value) ? leaf.value.map(String) : [];
  }

  function getRangePair(leaf: VbiFilterTreeLeaf): [string, string] {
    if (Array.isArray(leaf.value)) {
      return [
        leaf.value[0] !== undefined && leaf.value[0] !== null
          ? String(leaf.value[0])
          : "",
        leaf.value[1] !== undefined && leaf.value[1] !== null
          ? String(leaf.value[1])
          : "",
      ];
    }
    return ["", ""];
  }

  function isGroupClause(
    clause: VbiFilterTreeClause,
  ): clause is VbiFilterTreeGroup {
    return isFilterGroup(clause);
  }
</script>

<div
  class="flex items-stretch gap-2 rounded-md border p-2 transition-colors"
  class:border-border={depth === 0}
  class:bg-surface-card={depth === 0}
  class:border-blue-300={depth > 0 && !isOr}
  class:bg-blue-50={depth > 0 && !isOr}
  class:dark:border-blue-800={depth > 0 && !isOr}
  class:dark:bg-blue-950={depth > 0 && !isOr}
  class:border-amber-300={depth > 0 && isOr}
  class:bg-amber-50={depth > 0 && isOr}
  class:dark:border-amber-800={depth > 0 && isOr}
  class:dark:bg-amber-950={depth > 0 && isOr}
  data-testid="vbi-filter-group-{group.id}"
  data-logic-op={group.op}
>
  <!-- Visual vertical Logic Rail (click to toggle AND <-> OR) -->
  <div class="flex flex-col items-center shrink-0 pt-0.5">
    <button
      type="button"
      class="rounded px-1.5 py-0.5 text-[10px] font-bold uppercase tracking-wider border transition-colors"
      class:bg-blue-600={!isOr}
      class:text-white={!isOr}
      class:border-blue-700={!isOr}
      class:bg-amber-500={isOr}
      class:text-slate-950={isOr}
      class:border-amber-600={isOr}
      onclick={() => onToggleOp(group.id)}
      title="Click to switch logical operator (AND / OR)"
      data-testid="vbi-filter-op-toggle-{group.id}"
    >
      {group.op}
    </button>
    <div
      class="w-0.5 flex-1 mt-1 rounded-full min-h-[16px]"
      class:bg-blue-400={!isOr}
      class:bg-amber-400={isOr}
    ></div>
  </div>

  <!-- Conditions & nested sub-groups -->
  <div class="flex-1 min-w-0 space-y-1.5">
    {#if group.conditions.length === 0}
      <div class="text-[11px] text-fg-muted py-1">
        Empty {group.op.toUpperCase()} group — add a condition or nested sub-group.
      </div>
    {:else}
      {#each group.conditions as clause (clause.id)}
        {#if isGroupClause(clause)}
          <VbiFilterTreeNode
            group={clause}
            {role}
            {schema}
            {schemaByName}
            {distinctValuesByField}
            depth={depth + 1}
            {onToggleOp}
            {onAddCondition}
            {onAddSubGroup}
            {onUpdateLeaf}
            {onRemoveClause}
            {onUnwrapGroup}
          />
        {:else}
          {@const col = schemaByName.get(clause.field)}
          {@const isNumeric = role === "havingFilter" || col?.type === "number"}
          {@const operators = getOperatorsForFieldType(col?.type, role)}
          {@const opMeta = getOperatorOption(clause.op, col?.type, role)}
          {@const distinctValues =
            distinctValuesByField.get(clause.field) ?? []}
          <div
            class="flex flex-wrap items-center gap-1.5 rounded border border-border bg-surface-subtle px-2 py-1 text-[11px]"
            data-testid="vbi-filter-row-{clause.id}"
          >
            {#if role === "havingFilter"}
              <select
                aria-label="Having aggregate"
                class="rounded border border-measure-border bg-measure px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-measure-foreground focus:outline-none"
                value={("aggregate" in clause && clause.aggregate?.func) ||
                  "sum"}
                onchange={(e) =>
                  handleAggChange(
                    clause,
                    (e.currentTarget as HTMLSelectElement)
                      .value as VbiHavingAggFunc,
                  )}
                data-testid="vbi-filter-having-agg-{clause.id}"
              >
                {#each HAVING_AGG_OPTIONS as agg (agg.value)}
                  <option value={agg.value}>{agg.label}</option>
                {/each}
              </select>
            {/if}

            <!-- Field picker -->
            <select
              aria-label="Filter field"
              class="rounded border border-border bg-surface-card px-1.5 py-0.5 font-medium text-fg-primary focus:outline-none"
              value={clause.field}
              onchange={(e) =>
                handleFieldChange(
                  clause,
                  (e.currentTarget as HTMLSelectElement).value,
                )}
              data-testid="vbi-filter-field-{clause.id}"
            >
              {#each selectableFields as fieldOpt (fieldOpt.name)}
                <option value={fieldOpt.name}>
                  {fieldOpt.label ?? fieldOpt.name}
                </option>
              {/each}
            </select>

            <!-- Field-type-aware operator picker -->
            <select
              aria-label="Filter operator"
              class="rounded border border-border bg-surface-card px-1.5 py-0.5 font-mono text-[11px] text-fg-secondary focus:outline-none"
              value={clause.op}
              onchange={(e) =>
                handleOpChange(
                  clause,
                  (e.currentTarget as HTMLSelectElement).value,
                )}
              data-testid="vbi-filter-operator-{clause.id}"
            >
              {#each operators as opOpt (opOpt.value)}
                <option value={opOpt.value}>{opOpt.label}</option>
              {/each}
            </select>

            <!-- Value editor adapted to operator arity & field type -->
            {#if opMeta.arity === "multi"}
              {@const selectedVals = getMultiSelected(clause)}
              <div
                class="flex flex-wrap items-center gap-1"
                data-testid="vbi-filter-multi-{clause.id}"
              >
                {#if distinctValues.length > 0}
                  {#each distinctValues as val (val)}
                    {@const checked = selectedVals.includes(val)}
                    <button
                      type="button"
                      class="rounded-full border px-2 py-0.5 text-[10px] font-medium transition-colors"
                      class:border-accent-primary={checked}
                      class:bg-surface-active={checked}
                      class:text-fg-accent={checked}
                      class:border-border={!checked}
                      class:bg-surface-card={!checked}
                      class:text-fg-muted={!checked}
                      onclick={() => toggleMultiValue(clause, val)}
                      data-testid="vbi-filter-chip-{clause.id}-{val}"
                    >
                      {checked ? "✓ " : ""}{val}
                    </button>
                  {/each}
                {:else}
                  <input
                    type="text"
                    class="w-36 rounded border border-border bg-surface-card px-1.5 py-0.5 text-[11px] text-fg-primary focus:outline-none"
                    placeholder="Comma-separated values"
                    value={selectedVals.join(", ")}
                    onchange={(e) => {
                      const list = (e.currentTarget as HTMLInputElement).value
                        .split(",")
                        .map((s) => s.trim())
                        .filter(Boolean);
                      onUpdateLeaf(clause.id, {
                        ...clause,
                        value: list,
                      } as VbiFilterTreeLeaf);
                    }}
                  />
                {/if}
              </div>
            {:else if opMeta.arity === "range"}
              {@const [minVal, maxVal] = getRangePair(clause)}
              <div class="inline-flex items-center gap-1">
                <input
                  type={isNumeric ? "number" : "text"}
                  aria-label="Range minimum"
                  class="w-24 rounded border border-border bg-surface-card px-1.5 py-0.5 font-mono text-[11px] text-fg-primary focus:outline-none"
                  value={minVal}
                  placeholder="Min"
                  onchange={(e) =>
                    handleRangeChange(
                      clause,
                      0,
                      (e.currentTarget as HTMLInputElement).value,
                      isNumeric,
                    )}
                />
                <span class="text-fg-muted text-[10px]">to</span>
                <input
                  type={isNumeric ? "number" : "text"}
                  aria-label="Range maximum"
                  class="w-24 rounded border border-border bg-surface-card px-1.5 py-0.5 font-mono text-[11px] text-fg-primary focus:outline-none"
                  value={maxVal}
                  placeholder="Max"
                  onchange={(e) =>
                    handleRangeChange(
                      clause,
                      1,
                      (e.currentTarget as HTMLInputElement).value,
                      isNumeric,
                    )}
                />
              </div>
            {:else if opMeta.arity === "single"}
              {#if !isNumeric && (clause.op === "=" || clause.op === "!=") && distinctValues.length > 0}
                <select
                  aria-label="Filter value"
                  class="rounded border border-border bg-surface-card px-1.5 py-0.5 text-[11px] text-fg-primary focus:outline-none"
                  value={clause.value !== undefined && clause.value !== null
                    ? String(clause.value)
                    : ""}
                  onchange={(e) =>
                    handleScalarValueChange(
                      clause,
                      (e.currentTarget as HTMLSelectElement).value,
                      false,
                    )}
                  data-testid="vbi-filter-value-{clause.id}"
                >
                  <option value="">Select value…</option>
                  {#each distinctValues as val (val)}
                    <option value={val}>{val}</option>
                  {/each}
                </select>
              {:else}
                <input
                  type={isNumeric ? "number" : "text"}
                  aria-label="Filter value"
                  class="w-28 rounded border border-border bg-surface-card px-1.5 py-0.5 text-[11px] text-fg-primary focus:outline-none"
                  class:font-mono={isNumeric}
                  value={clause.value !== undefined && clause.value !== null
                    ? String(clause.value)
                    : ""}
                  placeholder={isNumeric ? "0" : "Value…"}
                  onchange={(e) =>
                    handleScalarValueChange(
                      clause,
                      (e.currentTarget as HTMLInputElement).value,
                      isNumeric,
                    )}
                  data-testid="vbi-filter-value-{clause.id}"
                />
              {/if}
            {/if}

            <button
              type="button"
              class="ml-auto rounded px-1.5 py-0.5 text-[11px] text-fg-muted hover:text-destructive hover:bg-surface-hover"
              onclick={() => onRemoveClause(clause.id)}
              title="Remove condition"
              aria-label="Remove condition"
              data-testid="vbi-filter-remove-{clause.id}"
            >
              ×
            </button>
          </div>
        {/if}
      {/each}
    {/if}

    <!-- Group action bar -->
    <div class="flex flex-wrap items-center gap-1.5 pt-0.5">
      <button
        type="button"
        class="rounded border border-dashed border-border bg-surface-card px-2 py-0.5 text-[10px] font-medium text-fg-secondary hover:bg-surface-hover"
        onclick={() => onAddCondition(group.id)}
        data-testid="vbi-filter-add-cond-{group.id}"
      >
        + Condition
      </button>
      {#if depth < 2}
        <button
          type="button"
          class="rounded border border-dashed border-border bg-surface-card px-2 py-0.5 text-[10px] font-medium text-fg-secondary hover:bg-surface-hover"
          onclick={() => onAddSubGroup(group.id)}
          data-testid="vbi-filter-add-group-{group.id}"
        >
          + Nested {isOr ? "AND" : "OR"} Group
        </button>
      {/if}
      {#if depth > 0}
        <button
          type="button"
          class="rounded px-1.5 py-0.5 text-[10px] text-fg-muted hover:text-fg-primary"
          onclick={() => onUnwrapGroup(group.id)}
          title="Lift conditions into parent group"
        >
          Unwrap
        </button>
        <button
          type="button"
          class="ml-auto rounded px-1.5 py-0.5 text-[10px] text-fg-muted hover:text-destructive"
          onclick={() => onRemoveClause(group.id)}
          data-testid="vbi-filter-remove-group-{group.id}"
        >
          Remove group
        </button>
      {/if}
    </div>
  </div>
</div>
