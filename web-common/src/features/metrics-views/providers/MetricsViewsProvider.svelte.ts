import {
  createQueryServiceMetricsViewTimeRange,
  createRuntimeServiceListResources,
  type MetricsViewSpecDimension,
  type MetricsViewSpecMeasure,
  type V1MetricsViewSpec,
  type V1Resource,
  type V1TimeGrain,
  type V1TimeRangeSummary,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { isSimpleMeasure } from "@rilldata/web-common/features/dashboards/state-managers/selectors/measures.ts";
import { Duration } from "luxon";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient.ts";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
import { arrayUnorderedEquals } from "@rilldata/web-common/lib/arrayUtils.ts";
import { EventEmitter } from "@rilldata/web-common/lib/event-emitter.ts";
import { writable } from "svelte/store";
import {
  AggregationGrainOrder,
  getAvailableTimeGrains,
  MinSupportedGrain,
  V1TimeGrainToOrder,
} from "@rilldata/web-common/lib/time/new-grains.ts";

export type MetricsViewName = string;
export type DimensionName = string;
export type MeasureName = string;

type MetricsViewsProviderEvents = {
  "update-metrics-views": string[];
  "specs-loaded": void;
  "time-specs-loaded": void;
};

/**
 * Reactive view over a set of metrics views.
 *
 * Specs for every metrics view come from a single ListResources subscription.
 * Time range summaries are fetched per metrics view, and only for the ones that have a time dimension,
 * so the summaries arrive after the specs rather than alongside them.
 *
 * Measures and dimensions are exposed two ways:
 * as deduped flat lists for pickers, and as name -> metrics view -> spec maps for callers that need to
 * know which metrics views a given measure or dimension belongs to.
 */
export class MetricsViewsProvider {
  /** Valid spec per metrics view name. Absent while the resource is loading or invalid. */
  public specs = $state<Record<MetricsViewName, V1MetricsViewSpec>>({});
  /** Time range summary per metrics view name. Absent for metrics views without a time dimension. */
  public timeRangeSummaries = $state<
    Record<MetricsViewName, V1TimeRangeSummary>
  >({});
  /** Error message per metrics view name whose time range summary failed to load. */
  public timeRangeErrors = $state<Record<MetricsViewName, string>>({});
  /** Max queryable time range in milliseconds per metrics view name. Zero when unrestricted. */
  public maxQueryTimeRangeMillis = $state<Record<string, number>>({});

  /** Dimension spec per metrics view, keyed by dimension name (or column when unnamed). */
  public dimensionSpecs = $state<
    Record<DimensionName, Record<MetricsViewName, MetricsViewSpecDimension>>
  >({});
  /**
   * Measure spec per metrics view, keyed by measure name.
   * The same measure name can be defined by more than one metrics view.
   */
  public measureSpecs = $state<
    Record<MeasureName, Record<MetricsViewName, MetricsViewSpecMeasure>>
  >({});

  /** Deduped by name across metrics views; the first metrics view to define a name wins. */
  public measures = $state<MetricsViewSpecMeasure[]>([]);
  public simpleMeasures = $state<MetricsViewSpecMeasure[]>([]);
  public dimensions = $state<MetricsViewSpecDimension[]>([]);

  /** Union of the individual summaries: earliest min, latest max, latest watermark. */
  public timeRangeSummary: V1TimeRangeSummary | undefined;
  /** Smallest restriction across the metrics views, since it has to hold for all of them. */
  public maxQueryTimeRange: Duration | undefined;
  /** Largest `smallest_time_grain` across the metrics views. */
  public largestMinTimeGrain: V1TimeGrain | undefined;
  public largestMinGrainOrder: number;
  /**
   * The aggregation grains every metrics view with a time dimension offers, see `getAvailableTimeGrains`.
   * When they share none, the grains any of them offers,
   * so a grain no metrics view declares is never offered and `time_grains` keeps replacing the default list.
   */
  public availableTimeGrains: V1TimeGrain[];
  /** True once every metrics view has a spec. Stays true until the set of metrics views changes. */
  public specsReady = $state(false);
  /**
   * True once the specs are ready and every time series metrics view has settled its summary,
   * either loading it or failing to.
   * Stays true until the set of metrics views changes.
   */
  public ready = $state(false);
  /**
   * Set while `specsReady` is not and the specs failed to load, or loaded without a valid spec for a metrics view.
   * Cleared once a later response has them.
   */
  public specsError: Error | null;
  public metricsViewNames = $state<string[]>([]);

  // Stores for legacy svelte4 usages
  public largestMinTimeGrainStore = writable<V1TimeGrain | undefined>(
    undefined,
  );

  public cleanup: () => void;

  private events = new EventEmitter<MetricsViewsProviderEvents>();
  public readonly on = this.events.on.bind(
    this.events,
  ) as typeof this.events.on;

  private resources: V1Resource[] = [];
  private resourcesError = $state.raw<Error | null>(null);
  private resourcesSettled = $state(false);
  private readonly timeRangeUnsubs = new Map<string, () => void>();

  public constructor(
    public readonly runtimeClient: RuntimeClient,
    initMetricsViewNames: string[],
  ) {
    this.setMetricsViewNames(initMetricsViewNames);

    const allResourcesQuery = createRuntimeServiceListResources(
      runtimeClient,
      {},
      undefined,
      queryClient,
    );
    const allResourcesUnsub = allResourcesQuery.subscribe(
      (allResourcesResp) => {
        this.resources = allResourcesResp.data?.resources ?? [];
        this.resourcesError = allResourcesResp.error ?? null;
        this.resourcesSettled =
          allResourcesResp.isSuccess && !allResourcesResp.isFetching;
        this.processResources();
      },
    );

    this.specsError = $derived.by(() => {
      if (this.specsReady) return null;
      if (this.resourcesError) return this.resourcesError;
      if (!this.resourcesSettled) return null;
      const missing = this.metricsViewNames.find((name) => !this.specs[name]);
      return missing
        ? new Error(`Metrics view "${missing}" is not valid.`)
        : null;
    });

    this.timeRangeSummary = $derived.by(() => {
      let min: string | undefined;
      let max: string | undefined;
      let watermark: string | undefined;
      let minTime = Infinity;
      let maxTime = -Infinity;
      let watermarkTime = -Infinity;

      for (const metricsViewName of this.metricsViewNames) {
        const summary = this.timeRangeSummaries[metricsViewName];
        if (!summary) continue;

        // Date.parse returns NaN for missing or malformed timestamps,
        // and every comparison against NaN is false, so those simply never win.
        const minCandidate = Date.parse(summary.min ?? "");
        if (minCandidate < minTime) {
          minTime = minCandidate;
          min = summary.min;
        }

        const maxCandidate = Date.parse(summary.max ?? "");
        if (maxCandidate > maxTime) {
          maxTime = maxCandidate;
          max = summary.max;
        }

        const watermarkCandidate = Date.parse(summary.watermark ?? "");
        if (watermarkCandidate > watermarkTime) {
          watermarkTime = watermarkCandidate;
          watermark = summary.watermark;
        }
      }

      if (!min && !max && !watermark) return undefined;
      return { min, max, watermark };
    });

    this.maxQueryTimeRange = $derived.by(() => {
      let smallestMillis = Infinity;
      for (const metricsViewName of this.metricsViewNames) {
        const millis = this.maxQueryTimeRangeMillis[metricsViewName] ?? 0;
        if (millis > 0 && millis < smallestMillis) smallestMillis = millis;
      }
      return smallestMillis === Infinity
        ? undefined
        : Duration.fromMillis(smallestMillis);
    });

    this.availableTimeGrains = $derived.by(() => {
      const specs = this.metricsViewNames
        .map((metricsViewName) => this.specs[metricsViewName])
        .filter(Boolean);
      const grainLists = specs
        .filter((spec) => spec.timeDimension)
        .map((spec) => getAvailableTimeGrains(spec));
      if (!grainLists.length) {
        let largestMinTimeGrain: V1TimeGrain | undefined;
        specs.forEach(({ smallestTimeGrain }) => {
          if (
            smallestTimeGrain &&
            (!largestMinTimeGrain ||
              V1TimeGrainToOrder[smallestTimeGrain] >
                V1TimeGrainToOrder[largestMinTimeGrain])
          ) {
            largestMinTimeGrain = smallestTimeGrain;
          }
        });
        return getAvailableTimeGrains({
          smallestTimeGrain: largestMinTimeGrain,
        });
      }

      const common = grainLists[0].filter((grain) =>
        grainLists.every((grains) => grains.includes(grain)),
      );
      if (common.length) return common;
      return AggregationGrainOrder.filter((grain) =>
        grainLists.some((grains) => grains.includes(grain)),
      );
    });

    this.cleanup = () => {
      allResourcesUnsub();
      this.timeRangeUnsubs.forEach((unsub) => unsub());
      this.timeRangeUnsubs.clear();
    };
  }

  public setMetricsViewNames(metricsViewNames: string[]) {
    metricsViewNames = metricsViewNames.filter(Boolean);
    if (arrayUnorderedEquals(this.metricsViewNames, metricsViewNames)) return;

    // Cleanup time range query store subscribe for removed metrics views.
    // Also create a copy of the entries to easily update in place.
    [...this.timeRangeUnsubs.entries()].forEach(([mv, unsub]) => {
      if (metricsViewNames.includes(mv)) return;
      unsub();
      this.timeRangeUnsubs.delete(mv);
    });

    this.metricsViewNames = metricsViewNames;
    // The specs and summaries for the new set have to load before dependents can use them.
    // `processResources` below marks them ready again if they are already available.
    this.specsReady = false;
    this.ready = false;
    this.events.emit("update-metrics-views", this.metricsViewNames);
    this.processResources();
  }

  private processResources() {
    const specs: Record<string, V1MetricsViewSpec> = {};

    let largestMinTimeGrain: V1TimeGrain | undefined = undefined;
    let largestMinGrainOrder: number | undefined = Infinity;

    const measureSpecs: Record<
      string,
      Record<string, MetricsViewSpecMeasure>
    > = {};
    const measures: MetricsViewSpecMeasure[] = [];
    const simpleMeasures: MetricsViewSpecMeasure[] = [];

    const dimensionSpecs: Record<
      string,
      Record<string, MetricsViewSpecDimension>
    > = {};
    const dimensions: MetricsViewSpecDimension[] = [];

    for (const metricsViewName of this.metricsViewNames) {
      // Resource names are case-insensitive in the runtime, so an explore or canvas can reference
      // a metrics view with different casing than the resource itself. Keep the maps keyed by the
      // requested name, since that is what the callers use to look them up.
      const lowerName = metricsViewName.toLowerCase();
      const res = this.resources.find(
        (resource) =>
          resource.meta?.name?.name?.toLowerCase() === lowerName &&
          resource.meta?.name?.kind === ResourceKind.MetricsView,
      );
      const spec = res?.metricsView?.state?.validSpec;
      if (!spec) continue;
      specs[metricsViewName] = spec;

      spec.measures?.forEach((measure) => {
        if (!measure.name) return;

        let specsForMeasure = measureSpecs[measure.name];
        if (!specsForMeasure) {
          specsForMeasure = measureSpecs[measure.name] = {};
          measures.push(measure);
          if (isSimpleMeasure(measure)) simpleMeasures.push(measure);
        }
        specsForMeasure[metricsViewName] = measure;
      });

      spec.dimensions?.forEach((dimension) => {
        // Filter expressions identify an unnamed dimension by its column.
        const dimensionName = dimension.name || dimension.column;
        if (!dimensionName) return;

        let specsForDimension = dimensionSpecs[dimensionName];
        if (!specsForDimension) {
          specsForDimension = dimensionSpecs[dimensionName] = {};
          dimensions.push(dimension);
        }
        specsForDimension[metricsViewName] = dimension;
      });

      if (spec.smallestTimeGrain) {
        const specGrainOrder = V1TimeGrainToOrder[spec.smallestTimeGrain];

        if (!largestMinTimeGrain) {
          largestMinTimeGrain = spec.smallestTimeGrain;
          largestMinGrainOrder = specGrainOrder;
        } else if (specGrainOrder > largestMinGrainOrder) {
          largestMinTimeGrain = spec.smallestTimeGrain;
          largestMinGrainOrder = specGrainOrder;
        }
      }

      this.subscribeToTimeRange(metricsViewName, spec);
    }

    this.specs = specs;
    this.measureSpecs = measureSpecs;
    this.measures = measures;
    this.simpleMeasures = simpleMeasures;
    this.dimensionSpecs = dimensionSpecs;
    this.dimensions = dimensions;
    this.largestMinTimeGrain = largestMinTimeGrain;
    this.largestMinGrainOrder = largestMinTimeGrain
      ? largestMinGrainOrder
      : V1TimeGrainToOrder[MinSupportedGrain];

    // Set legacy stores
    this.largestMinTimeGrainStore.set(largestMinTimeGrain);

    this.updateReadiness();
  }

  /**
   * Starts the time range query for a metrics view the first time its spec shows up.
   * Metrics views without a time dimension have no summary to fetch.
   */
  private subscribeToTimeRange(
    metricsViewName: string,
    spec: V1MetricsViewSpec,
  ) {
    if (!spec.timeDimension || this.timeRangeUnsubs.has(metricsViewName)) {
      return;
    }

    const timeRangeQuery = createQueryServiceMetricsViewTimeRange(
      this.runtimeClient,
      { metricsViewName },
      undefined,
      queryClient,
    );
    this.timeRangeUnsubs.set(
      metricsViewName,
      timeRangeQuery.subscribe((timeRangeResp) => {
        const summary = timeRangeResp.data?.timeRangeSummary;
        if (summary) {
          this.timeRangeSummaries[metricsViewName] = summary;
          delete this.timeRangeErrors[metricsViewName];
        } else if (timeRangeResp.isError) {
          this.timeRangeErrors[metricsViewName] =
            timeRangeResp.error?.message ?? "Failed to load the time range";
        }
        this.maxQueryTimeRangeMillis[metricsViewName] = Number(
          timeRangeResp.data?.maxQueryTimeRangeMillis ?? 0,
        );
        this.updateReadiness();
      }),
    );
  }

  /**
   * Marks the specs, and then the time ranges, ready once every metrics view has settled them.
   * A failed summary counts as settled,
   * otherwise one broken metrics view would keep the time filters from ever applying the url.
   */
  private updateReadiness() {
    if (!this.metricsViewNames.length) return;

    if (!this.specsReady) {
      if (!this.metricsViewNames.every((name) => !!this.specs[name])) return;
      this.specsReady = true;
      this.events.emit("specs-loaded");
    }

    if (this.ready) return;
    const timeRangesSettled = this.metricsViewNames.every((name) => {
      const spec = this.specs[name];
      return (
        !!spec &&
        (!spec.timeDimension ||
          name in this.timeRangeSummaries ||
          name in this.timeRangeErrors)
      );
    });
    if (!timeRangesSettled) return;
    this.ready = true;
    this.events.emit("time-specs-loaded");
  }
}
