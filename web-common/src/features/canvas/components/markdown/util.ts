import { defaultMarkdownAlignment } from "@rilldata/web-common/features/canvas/components/markdown";
import type { ComponentAlignment } from "@rilldata/web-common/features/canvas/components/types";
import type { MarkdownCanvasComponent } from "@rilldata/web-common/features/canvas/components/markdown";
import { createMeasureValueFormatter } from "@rilldata/web-common/lib/number-formatting/format-measure-value";
import type {
  MetricsViewSpecMeasure,
  V1Expression,
  V1MetricsView,
  V1TimeRange,
  QueryServiceResolveTemplatedStringBody,
} from "@rilldata/web-common/runtime-client";
import { getQueryServiceResolveTemplatedStringQueryOptions } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { derived } from "svelte/store";
import type { Readable } from "svelte/store";

export function getPositionClasses(alignment: ComponentAlignment | undefined) {
  if (!alignment) alignment = defaultMarkdownAlignment;
  let classString = "";

  switch (alignment.horizontal) {
    case "left":
      classString = "items-start";
      break;
    case "center":
      classString = "items-center";
      break;
    case "right":
      classString = "items-end";
  }

  switch (alignment.vertical) {
    case "top":
      classString += " justify-start";
      break;
    case "middle":
      classString += " justify-center";
      break;
    case "bottom":
      classString += " justify-end";
  }

  return classString;
}

export function hasTemplatingSyntax(content: string): boolean {
  return /\{\{[\s\S]*?\}\}/.test(content);
}

// A measure value the runtime wraps for formatting when `apply_formatting` is on;
// see runtime/resolvers/text.go.
const FORMAT_TOKEN = /__RILL__FORMAT__\(([^)]+)\)/g;

export function formatResolvedContent(
  text: string,
  metricsViews: Record<string, V1MetricsView | undefined>,
): string {
  if (!text) return text;

  return text.replace(FORMAT_TOKEN, (fullMatch, tokenContent: string) => {
    try {
      const trimmed = tokenContent.trim();
      const {
        metrics_view,
        field,
        value,
      }: {
        metrics_view: string;
        field: string;
        value: number | string | null;
      } = JSON.parse(trimmed) as {
        metrics_view: string;
        field: string;
        value: number | string | null;
      };

      const metricsView = metricsViews[metrics_view];
      const metricsViewSpec = metricsView?.state?.validSpec;
      if (!metricsViewSpec) return fullMatch;

      const measure = metricsViewSpec.measures?.find(
        (m: MetricsViewSpecMeasure) => m.name === field,
      );
      if (!measure) return fullMatch;

      if (value === null) {
        const formatter = createMeasureValueFormatter<null>(measure);
        const formatted = formatter(null);
        return formatted ?? "";
      }

      const numericValue =
        typeof value === "number" ? value : parseFloat(String(value));
      if (isNaN(numericValue)) return fullMatch;

      const formatter = createMeasureValueFormatter(measure);
      return formatter(numericValue);
    } catch {
      return fullMatch;
    }
  });
}

// Replaces each format token with the raw value it wraps,
// so exported data keeps the full precision the formatted text rounds away.
export function unformatResolvedContent(text: string): string {
  return text.replace(FORMAT_TOKEN, (fullMatch, tokenContent: string) => {
    try {
      const { value } = JSON.parse(tokenContent.trim()) as {
        value: number | string | null;
      };
      return value === null ? "" : String(value);
    } catch {
      return fullMatch;
    }
  });
}

function buildRequestBody(params: {
  content: string;
  applyFormatting: boolean;
  timeRange: V1TimeRange | undefined;
  exprByMetricsView: Record<string, V1Expression>;
  metricsViews: Record<string, V1MetricsView | undefined>;
}): QueryServiceResolveTemplatedStringBody | null {
  const { content, applyFormatting, timeRange, exprByMetricsView } = params;

  return {
    body: content,
    useFormatTokens: applyFormatting,
    additionalTimeRange: timeRange,
    ...(Object.keys(exprByMetricsView).length > 0 && {
      additionalWhereByMetricsView: exprByMetricsView,
    }),
  };
}

export function getResolveTemplatedStringQueryOptions(
  component: MarkdownCanvasComponent,
  client: RuntimeClient,
): Readable<
  ReturnType<typeof getQueryServiceResolveTemplatedStringQueryOptions>
> {
  return derived(
    [component.parent.expressionFilterManager.exprByMetricsViewStore],
    ([exprByMetricsView], set) => {
      return derived(
        [
          component.specStore,
          component.parent?.specStore ?? null,
          // A markdown component has no metrics view of its own, so it follows the canvas time filters.
          component.parent.timeFilterManager.getTimeControlStore(),
        ],
        ([spec, parentSpec, { hasTimeSeries, interval, timeZone }]) => {
          const content = spec?.content ?? "";
          const applyFormatting = spec?.apply_formatting === true;
          const needsTemplating = hasTemplatingSyntax(content);

          const metricsViews = parentSpec?.data?.metricsViews ?? {};
          // The canvas lists the metrics views its Markdown queries. Without any, there is no time range to wait for:
          // the time controls never resolve, and the queries the runtime couldn't attribute run over all the data.
          const canvasHasNoMetricsViews =
            !!parentSpec?.data && Object.keys(metricsViews).length === 0;

          const requestBody = buildRequestBody({
            content,
            applyFormatting,
            timeRange: interval
              ? {
                  start: interval.start.toUTC().toISO(),
                  end: interval.end.toUTC().toISO(),
                  timeZone,
                }
              : undefined,
            exprByMetricsView,
            metricsViews,
          });

          const enabled =
            !!needsTemplating &&
            !!content &&
            !!client.instanceId &&
            !!requestBody &&
            // `hasTimeSeries` is undefined until the specs resolve, which must not fire the query early.
            (canvasHasNoMetricsViews || hasTimeSeries === false || !!interval);

          const body: QueryServiceResolveTemplatedStringBody =
            !enabled || !requestBody
              ? { body: content, useFormatTokens: applyFormatting }
              : requestBody;

          const queryEnabled = enabled && !!requestBody;

          // Cast needed: QueryServiceResolveTemplatedStringBody uses string
          // timestamps while the v2 proto request expects Timestamp objects;
          // the v2 fromJson layer handles the conversion at runtime.
          return getQueryServiceResolveTemplatedStringQueryOptions(
            client,
            body as any,
            {
              query: {
                enabled: queryEnabled,
              },
            },
          );
        },
      ).subscribe(set);
    },
  );
}
