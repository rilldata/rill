import type { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import type { V1Expression } from "@rilldata/web-common/runtime-client";

/**
 * Extracts the filters of a canvas filter manager, scoped per metrics view.
 * Returns a map of metrics view name to filter expression.
 */
export function getCanvasFilters(
  expressionFilterManager: ExpressionFilterManager,
): Record<string, V1Expression> | undefined {
  const exprByMv = expressionFilterManager.topLevelJoiner.expr;

  // Check if there are any non-empty filters
  const hasFilters = Object.values(exprByMv).some(
    (expr) => expr?.cond?.exprs && expr.cond.exprs.length > 0,
  );

  if (!hasFilters) {
    return undefined;
  }

  return Object.keys(exprByMv).length > 0 ? exprByMv : undefined;
}

/**
 * Keeps one filter per metrics view, in their original order.
 * Metrics view names are case-insensitive, and a canvas can list one metrics view under several spellings:
 * a widget's `metrics_view` keeps its own, and Markdown queries use the resource name.
 * The spellings share their filters, and the canvas rejects default filters for two of them.
 * A filter is keyed by its spelling in `savedNames`, the keys the YAML already has, so saving doesn't rename a key.
 * A new one is keyed by the first spelling in sort order.
 */
export function oneFilterPerMetricsView<T>(
  filters: Record<string, T>,
  savedNames: string[] = [],
): [string, T][] {
  const saved = new Map(savedNames.map((name) => [name.toLowerCase(), name]));
  const kept = new Map<string, string>();
  for (const name of Object.keys(filters)) {
    const key = name.toLowerCase();
    const current = kept.get(key);
    if (current === undefined || name < current) kept.set(key, name);
  }
  return Object.entries(filters)
    .filter(([name]) => kept.get(name.toLowerCase()) === name)
    .map(([name, filter]) => [saved.get(name.toLowerCase()) ?? name, filter]);
}
