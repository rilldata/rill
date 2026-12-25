import type {
  VBIChartBuilder,
  VBIFieldType,
  VBIHavingClause,
  VBIHavingFilter,
  VBIHavingGroup,
  VBIWhereClause,
  VBIWhereFilter,
  VBIWhereGroup,
} from "@visactor/vbi";
import type { VbiColumnSchema } from "./types";

export type VbiFilterRole = "whereFilter" | "havingFilter";
export type VbiFilterLogicOp = "and" | "or";
export type VbiFilterTreeGroup = VBIWhereGroup | VBIHavingGroup;
export type VbiFilterTreeClause = VBIWhereClause | VBIHavingClause;
export type VbiFilterTreeLeaf = VBIWhereFilter | VBIHavingFilter;

export type VbiHavingAggFunc =
  | "sum"
  | "avg"
  | "count"
  | "countDistinct"
  | "min"
  | "max"
  | "median"
  | "stddev";

export interface VbiFilterOperatorOption {
  value: string;
  label: string;
  arity: "none" | "single" | "multi" | "range";
}

const STRING_OPERATORS: readonly VbiFilterOperatorOption[] = [
  { value: "=", label: "=", arity: "single" },
  { value: "!=", label: "≠", arity: "single" },
  { value: "in", label: "in", arity: "multi" },
  { value: "not in", label: "not in", arity: "multi" },
  { value: "contains", label: "contains", arity: "single" },
  { value: "not contains", label: "not contains", arity: "single" },
  { value: "is null", label: "is null", arity: "none" },
  { value: "is not null", label: "is not null", arity: "none" },
];

const NUMBER_OPERATORS: readonly VbiFilterOperatorOption[] = [
  { value: ">", label: ">", arity: "single" },
  { value: ">=", label: "≥", arity: "single" },
  { value: "<", label: "<", arity: "single" },
  { value: "<=", label: "≤", arity: "single" },
  { value: "=", label: "=", arity: "single" },
  { value: "!=", label: "≠", arity: "single" },
  { value: "between", label: "between", arity: "range" },
  { value: "is null", label: "is null", arity: "none" },
  { value: "is not null", label: "is not null", arity: "none" },
];

const DATE_OPERATORS: readonly VbiFilterOperatorOption[] = [
  { value: "=", label: "=", arity: "single" },
  { value: "!=", label: "≠", arity: "single" },
  { value: ">=", label: "on or after", arity: "single" },
  { value: "<=", label: "on or before", arity: "single" },
  { value: "between", label: "between", arity: "range" },
  { value: "is null", label: "is null", arity: "none" },
  { value: "is not null", label: "is not null", arity: "none" },
];

export const HAVING_AGG_OPTIONS: readonly {
  value: VbiHavingAggFunc;
  label: string;
}[] = [
  { value: "sum", label: "SUM" },
  { value: "avg", label: "AVG" },
  { value: "count", label: "COUNT" },
  { value: "countDistinct", label: "COUNT(DISTINCT)" },
  { value: "min", label: "MIN" },
  { value: "max", label: "MAX" },
  { value: "median", label: "MEDIAN" },
  { value: "stddev", label: "STDDEV" },
];

let filterIdCounter = 0;

export function nextFilterId(prefix: string): string {
  filterIdCounter += 1;
  return `${prefix}_${filterIdCounter}`;
}

export function isFilterGroup(
  clause: VbiFilterTreeClause | undefined,
): clause is VbiFilterTreeGroup {
  return Boolean(
    clause && "conditions" in clause && Array.isArray(clause.conditions),
  );
}

export function getOperatorsForFieldType(
  fieldType: VBIFieldType | undefined,
  role: VbiFilterRole,
): readonly VbiFilterOperatorOption[] {
  if (role === "havingFilter") {
    return NUMBER_OPERATORS;
  }
  if (fieldType === "number") return NUMBER_OPERATORS;
  if (
    fieldType === "date" ||
    fieldType === "datetime" ||
    fieldType === "timestamp"
  ) {
    return DATE_OPERATORS;
  }
  return STRING_OPERATORS;
}

export function getOperatorOption(
  op: string,
  fieldType: VBIFieldType | undefined,
  role: VbiFilterRole,
): VbiFilterOperatorOption {
  const list = getOperatorsForFieldType(fieldType, role);
  return list.find((item) => item.value === op) ?? list[0];
}

export function countFilterLeaves(node: VbiFilterTreeClause): number {
  if (!isFilterGroup(node)) return 1;
  let total = 0;
  for (const child of node.conditions) {
    total += countFilterLeaves(child);
  }
  return total;
}

export function createDefaultFilterLeaf(
  role: VbiFilterRole,
  schema: readonly VbiColumnSchema[],
  distinctValuesByField: ReadonlyMap<string, readonly string[]>,
): VbiFilterTreeLeaf | null {
  if (schema.length === 0) return null;

  if (role === "havingFilter") {
    const numCol = schema.find((c) => c.type === "number") ?? schema[0];
    const leaf: VBIHavingFilter = {
      id: nextFilterId("hf"),
      field: numCol.name,
      aggregate: { func: "sum" },
      op: ">=",
      value: 0,
    };
    return leaf;
  }

  const col = schema.find((c) => c.type === "string") ?? schema[0];
  if (col.type === "number") {
    return {
      id: nextFilterId("wf"),
      field: col.name,
      op: ">=",
      value: 0,
    };
  }
  const sample = distinctValuesByField.get(col.name)?.[0] ?? "";
  return {
    id: nextFilterId("wf"),
    field: col.name,
    op: "=",
    value: sample,
  };
}

export function createEmptyFilterGroup<TGroup extends VbiFilterTreeGroup>(
  op: VbiFilterLogicOp,
  conditions: TGroup["conditions"] = [] as unknown as TGroup["conditions"],
): TGroup {
  return {
    id: nextFilterId("fg"),
    op,
    conditions: [...conditions],
  } as TGroup;
}

export function toggleGroupOperator<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
  groupId: string,
  nextOp?: VbiFilterLogicOp,
): TGroup {
  if (root.id === groupId) {
    const op = nextOp ?? (root.op === "and" ? "or" : "and");
    return op === root.op ? root : ({ ...root, op } as TGroup);
  }
  let changed = false;
  const conditions = root.conditions.map((child) => {
    if (!isFilterGroup(child)) return child;
    const updated = toggleGroupOperator(child as TGroup, groupId, nextOp);
    if (updated !== child) changed = true;
    return updated;
  });
  return changed ? ({ ...root, conditions } as TGroup) : root;
}

export function appendClauseToGroup<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
  groupId: string,
  clause: VbiFilterTreeClause,
): TGroup {
  if (root.id === groupId) {
    return {
      ...root,
      conditions: [...root.conditions, clause],
    } as TGroup;
  }
  let changed = false;
  const conditions = root.conditions.map((child) => {
    if (!isFilterGroup(child)) return child;
    const updated = appendClauseToGroup(child as TGroup, groupId, clause);
    if (updated !== child) changed = true;
    return updated;
  });
  return changed ? ({ ...root, conditions } as TGroup) : root;
}

export function updateLeafInTree<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
  leafId: string,
  nextLeaf: VbiFilterTreeLeaf,
): TGroup {
  let changed = false;
  const conditions = root.conditions.map((child) => {
    if (isFilterGroup(child)) {
      const updated = updateLeafInTree(child as TGroup, leafId, nextLeaf);
      if (updated !== child) changed = true;
      return updated;
    }
    if (child.id === leafId) {
      changed = true;
      return nextLeaf;
    }
    return child;
  });
  return changed ? ({ ...root, conditions } as TGroup) : root;
}

export function removeClauseFromTree<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
  clauseId: string,
): TGroup {
  let changed = false;
  const conditions: VbiFilterTreeClause[] = [];
  for (const child of root.conditions) {
    if (child.id === clauseId) {
      changed = true;
      continue;
    }
    if (isFilterGroup(child)) {
      const updated = removeClauseFromTree(child as TGroup, clauseId);
      if (updated !== child) changed = true;
      conditions.push(updated);
    } else {
      conditions.push(child);
    }
  }
  return changed ? ({ ...root, conditions } as TGroup) : root;
}

export function unwrapGroupInTree<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
  groupId: string,
): TGroup {
  if (root.id === groupId) return root;
  let changed = false;
  const conditions: VbiFilterTreeClause[] = [];
  for (const child of root.conditions) {
    if (isFilterGroup(child)) {
      if (child.id === groupId) {
        changed = true;
        conditions.push(...child.conditions);
      } else {
        const updated = unwrapGroupInTree(child as TGroup, groupId);
        if (updated !== child) changed = true;
        conditions.push(updated);
      }
    } else {
      conditions.push(child);
    }
  }
  return changed ? ({ ...root, conditions } as TGroup) : root;
}

function formatScalarValue(value: unknown): string {
  if (value === null || value === undefined) return "NULL";
  if (typeof value === "number") return String(value);
  return `'${String(value)}'`;
}

/**
 * Formats a recursive VBI WHERE or HAVING tree into a concise parenthesized boolean expression.
 */
export function formatFilterExpression(
  node: VbiFilterTreeClause,
  schemaByName: ReadonlyMap<string, VbiColumnSchema>,
  depth = 0,
): string {
  if (isFilterGroup(node)) {
    if (node.conditions.length === 0) return "";
    const joiner = ` ${node.op.toUpperCase()} `;
    const parts = node.conditions
      .map((child) => formatFilterExpression(child, schemaByName, depth + 1))
      .filter(Boolean);
    if (parts.length === 0) return "";
    const joined = parts.join(joiner);
    return depth === 0 || parts.length === 1 ? joined : `(${joined})`;
  }

  const col = schemaByName.get(node.field);
  const label = col?.label ?? node.field;
  const lhs =
    "aggregate" in node && node.aggregate?.func
      ? `${node.aggregate.func.toUpperCase()}(${label})`
      : label;

  if (node.op === "is null") return `${lhs} IS NULL`;
  if (node.op === "is not null") return `${lhs} IS NOT NULL`;

  if (node.op === "in" || node.op === "not in") {
    const items = Array.isArray(node.value)
      ? node.value
      : node.value !== undefined && node.value !== ""
        ? [node.value]
        : [];
    const formatted = items.map(formatScalarValue).join(", ");
    return `${lhs} ${node.op.toUpperCase()} (${formatted})`;
  }

  if (node.op === "between") {
    const val = node.value;
    const [minVal, maxVal] = Array.isArray(val)
      ? [val[0], val[1]]
      : typeof val === "object" && val !== null
        ? [(val as { min?: unknown }).min, (val as { max?: unknown }).max]
        : [undefined, undefined];
    return `${lhs} BETWEEN ${formatScalarValue(minVal)} AND ${formatScalarValue(maxVal)}`;
  }

  return `${lhs} ${node.op.toUpperCase()} ${formatScalarValue(node.value)}`;
}

/**
 * Prunes incomplete leaf clauses before syncing to VQuery so intermediate edits
 * (e.g. an empty `in` list or unfinished `between`) never throw query compilation errors.
 */
export function pruneExecutableFilterTree<TGroup extends VbiFilterTreeGroup>(
  root: TGroup,
): TGroup {
  const conditions: VbiFilterTreeClause[] = [];
  for (const child of root.conditions) {
    if (isFilterGroup(child)) {
      const pruned = pruneExecutableFilterTree(child as TGroup);
      if (pruned.conditions.length > 0) {
        conditions.push(pruned);
      }
      continue;
    }

    if (child.op === "is null" || child.op === "is not null") {
      conditions.push(child);
      continue;
    }

    if (child.op === "in" || child.op === "not in") {
      if (Array.isArray(child.value) && child.value.length > 0) {
        conditions.push(child);
      }
      continue;
    }

    if (child.op === "between") {
      if (
        Array.isArray(child.value) &&
        child.value.length === 2 &&
        child.value[0] !== "" &&
        child.value[0] !== undefined &&
        child.value[1] !== "" &&
        child.value[1] !== undefined
      ) {
        conditions.push(child);
      }
      continue;
    }

    if (
      child.value !== "" &&
      child.value !== undefined &&
      child.value !== null
    ) {
      conditions.push(child);
    }
  }
  return { ...root, conditions } as TGroup;
}

/**
 * Atomically applies a full recursive WHERE or HAVING tree onto a `VBIChartBuilder`
 * in a single Yjs transaction (`replaceDSL`), creating exactly one Undo/Redo step.
 *
 * Strips any reactive framework proxies (e.g. Svelte 5 `$state` proxies) via JSON
 * cloning before writing to Yjs so downstream `structuredClone()` never throws `DataCloneError`.
 */
export function applyFilterTreeToBuilder(
  builder: VBIChartBuilder,
  role: VbiFilterRole,
  nextGroup: VbiFilterTreeGroup,
): void {
  const current = builder.build();
  const executable = pruneExecutableFilterTree(nextGroup);
  const plainTree = JSON.parse(
    JSON.stringify(executable),
  ) as VbiFilterTreeGroup;
  builder.replaceDSL({
    ...current,
    [role]: plainTree,
  });
}
