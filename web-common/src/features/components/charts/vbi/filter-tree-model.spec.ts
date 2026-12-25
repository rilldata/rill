import { afterEach, describe, expect, it } from "vitest";
import type { VBIWhereGroup } from "@visactor/vbi";
import { createInMemoryVbiContext, type InMemoryVbiContext } from "./connector";
import { createDefaultVbiDSLFromRows } from "./dsl";
import {
  appendClauseToGroup,
  applyFilterTreeToBuilder,
  countFilterLeaves,
  createEmptyFilterGroup,
  formatFilterExpression,
  pruneExecutableFilterTree,
  removeClauseFromTree,
  toggleGroupOperator,
  unwrapGroupInTree,
  updateLeafInTree,
} from "./filter-tree-model";
import type { VbiColumnSchema } from "./types";

const SCHEMA: VbiColumnSchema[] = [
  { name: "region", type: "string", label: "Region" },
  { name: "channel", type: "string", label: "Channel" },
  { name: "revenue", type: "number", label: "Revenue" },
];
const SCHEMA_MAP = new Map(SCHEMA.map((col) => [col.name, col]));

const ROWS = [
  { region: "North America", channel: "Search", revenue: 180000 },
  { region: "Europe", channel: "Social", revenue: 95000 },
  { region: "APAC", channel: "Video", revenue: 70000 },
];

describe("filter-tree-model (Nested AND/OR WHERE & HAVING trees)", () => {
  const contexts: InMemoryVbiContext[] = [];

  afterEach(async () => {
    while (contexts.length > 0) {
      const ctx = contexts.pop();
      if (ctx) await ctx.dispose();
    }
  });

  it("builds, mutates, formats, unwraps, and prunes nested AND/OR trees cleanly", () => {
    let root: VBIWhereGroup = { id: "root", op: "and", conditions: [] };
    root = appendClauseToGroup(root, "root", {
      id: "wf-1",
      field: "region",
      op: "in",
      value: ["North America", "Europe"],
    });

    const orSub = createEmptyFilterGroup<VBIWhereGroup>("or", [
      { id: "wf-2", field: "channel", op: "=", value: "Search" },
      { id: "wf-3", field: "revenue", op: ">=", value: 120000 },
    ]);
    root = appendClauseToGroup(root, "root", orSub);

    expect(countFilterLeaves(root)).toBe(3);
    expect(formatFilterExpression(root, SCHEMA_MAP)).toBe(
      "Region IN ('North America', 'Europe') AND (Channel = 'Search' OR Revenue >= 120000)",
    );

    // Toggle nested group operator OR -> AND
    const toggled = toggleGroupOperator(root, orSub.id);
    expect(formatFilterExpression(toggled, SCHEMA_MAP)).toContain(
      "(Channel = 'Search' AND Revenue >= 120000)",
    );

    // Update leaf value inside nested group
    const updated = updateLeafInTree(root, "wf-3", {
      id: "wf-3",
      field: "revenue",
      op: "between",
      value: [100000, 200000],
    });
    expect(formatFilterExpression(updated, SCHEMA_MAP)).toContain(
      "Revenue BETWEEN 100000 AND 200000",
    );

    // Unwrap lifts nested children into parent
    const unwrapped = unwrapGroupInTree(root, orSub.id);
    expect(unwrapped.conditions.length).toBe(3);

    // Prune drops incomplete empty leaf conditions
    const withEmpty = appendClauseToGroup(root, "root", {
      id: "wf-empty",
      field: "channel",
      op: "in",
      value: [],
    });
    const pruned = pruneExecutableFilterTree(withEmpty);
    expect(countFilterLeaves(pruned)).toBe(3);

    // Remove clause by id
    const removed = removeClauseFromTree(root, "wf-2");
    expect(countFilterLeaves(removed)).toBe(2);
  });

  it("applies recursive filter trees atomically onto VBIChartBuilder with single-step Undo/Redo", async () => {
    const ctx = createInMemoryVbiContext({ rows: ROWS, schema: SCHEMA });
    contexts.push(ctx);

    const dsl = createDefaultVbiDSLFromRows(ROWS, {
      connectorId: ctx.connectorId,
      schema: SCHEMA,
    });
    const builder = ctx.createBuilder(dsl);

    const nestedWhere: VBIWhereGroup = {
      id: "root",
      op: "and",
      conditions: [
        {
          id: "wf-r",
          field: "region",
          op: "in",
          value: ["North America", "Europe"],
        },
        {
          id: "fg-nested",
          op: "or",
          conditions: [
            { id: "wf-c", field: "channel", op: "=", value: "Search" },
            { id: "wf-v", field: "revenue", op: ">=", value: 150000 },
          ],
        },
      ],
    };

    applyFilterTreeToBuilder(builder, "whereFilter", nestedWhere);
    expect(countFilterLeaves(builder.build().whereFilter)).toBe(3);

    const seed = await builder.buildVSeed();
    expect(seed.dataset.length).toBe(1);

    // Single Undo clears the entire nested filter tree atomically
    expect(builder.undoManager.canUndo()).toBe(true);
    builder.undoManager.undo();
    expect(countFilterLeaves(builder.build().whereFilter)).toBe(0);

    builder.undoManager.destroy();
    builder.doc.destroy();
  });
});
