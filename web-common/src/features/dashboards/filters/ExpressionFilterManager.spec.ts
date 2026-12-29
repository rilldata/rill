import { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import { DimensionFilterManager } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterManager.svelte.ts";
import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants.ts";
import { MeasureFilterManager } from "@rilldata/web-common/features/dashboards/filters/measure-filters/MeasureFilterManager.svelte.ts";
import {
  MeasureFilterOperation,
  MeasureFilterType,
} from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-options.ts";
import { getMissingRequiredFilters } from "@rilldata/web-common/features/dashboards/filters/utils.ts";
import { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
import {
  createAndExpression,
  createBinaryExpression,
  createInExpression,
  createSubQueryExpression,
  flattenExpression,
  getAllIdentifiers,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_COUNTRY_DIMENSION,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_WITH_DELETED_DIMENSION,
  AD_BIDS_EXPLORE_WITH_DELETED_MEASURE,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_INIT,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_PUBLISHER_COUNT_MEASURE,
  AD_BIDS_PUBLISHER_DIMENSION,
  AD_BIDS_TIMESTAMP_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { compressUrlParams } from "@rilldata/web-common/features/dashboards/url-state/compression.ts";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters.ts";
import { convertURLSearchParamsToExploreState } from "@rilldata/web-common/features/dashboards/url-state/convertURLSearchParamsToExploreState.ts";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params.ts";
import { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
import {
  MetricsViewSpecDimensionType,
  type V1ExploreSpec,
  type V1MetricsViewSpec,
  V1Operation,
} from "@rilldata/web-common/runtime-client";
import {
  createInEffectRoot,
  createTestMetricsViewsProvider,
  renderInRuntimeContext,
  useMetricsViewMocks,
  waitForMetricsViewSpecs,
} from "@rilldata/web-common/features/metrics-views/providers/test/metrics-views-test-utils.svelte.ts";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { flushSync } from "svelte";
import { get } from "svelte/store";
import {
  afterAll,
  afterEach,
  beforeAll,
  describe,
  expect,
  it,
  vi,
} from "vitest";

// ---------------------------------------------------------------------------
// Test metrics views
//
// AdBids and its mirror share `publisher` and `impressions`. Everything else is
// defined by exactly one of them, which is what makes the per-metrics-view
// behaviour observable:
//
//   publisher       both        domain          AdBids only
//   impressions     both        bid_price       AdBids only
//                               country         mirror only
//                               publisher_count mirror only
// ---------------------------------------------------------------------------

const AD_BIDS_MIRROR_METRICS_NAME = "AdBids_mirror_metrics";

// AdBids also has a time dimension, which explores do not take in filters.
const AD_BIDS_METRICS_WITH_TIME_DIMENSION: V1MetricsViewSpec = {
  ...AD_BIDS_METRICS_INIT,
  dimensions: [
    ...AD_BIDS_METRICS_INIT.dimensions!,
    {
      name: AD_BIDS_TIMESTAMP_DIMENSION,
      type: MetricsViewSpecDimensionType.DIMENSION_TYPE_TIME,
    },
  ],
};

useMetricsViewMocks({
  [AD_BIDS_METRICS_NAME]: AD_BIDS_METRICS_WITH_TIME_DIMENSION,
  [AD_BIDS_MIRROR_METRICS_NAME]: {
    ...AD_BIDS_METRICS_INIT,
    dimensions: [
      { name: AD_BIDS_PUBLISHER_DIMENSION },
      { name: AD_BIDS_COUNTRY_DIMENSION },
    ],
    measures: [
      { name: AD_BIDS_IMPRESSIONS_MEASURE, expression: "count(*)" },
      {
        name: AD_BIDS_PUBLISHER_COUNT_MEASURE,
        expression: "count_distinct(publisher)",
      },
    ],
  },
});

// The specs are read-only, so a single provider serves every test in this file.
// Each test still gets its own ExpressionFilterManager.
let metricsViewsProvider: MetricsViewsProvider;
let destroyProvider: () => void;
const cleanups: (() => void)[] = [];

beforeAll(async () => {
  const provider = await createTestMetricsViewsProvider([
    AD_BIDS_METRICS_NAME,
    AD_BIDS_MIRROR_METRICS_NAME,
  ]);
  metricsViewsProvider = provider.value;
  destroyProvider = provider.destroy;
});

afterEach(() => {
  cleanups.splice(0).forEach((destroy) => destroy());
});

afterAll(() => destroyProvider());

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

/** A real filter manager over the two metrics views above, torn down after the test. */
function createFilterManager(
  yamlConfigProvider: YAMLConfigProvider = new YAMLConfigProvider(),
) {
  const { value, destroy } = createInEffectRoot(
    () => new ExpressionFilterManager(metricsViewsProvider, yamlConfigProvider),
  );
  cleanups.push(destroy);
  return value;
}

/** The `f.<metricsView>` params, one filter string per metrics view. */
function perMetricsViewParams(filterByMetricsView: Record<string, string>) {
  const searchParams = new URLSearchParams();
  for (const [metricsViewName, filter] of Object.entries(filterByMetricsView)) {
    searchParams.set(
      `${ExploreStateURLParams.Filters}.${metricsViewName}`,
      filter,
    );
  }
  return searchParams;
}

/** The singular `f` param, which every metrics view falls back to. */
function sharedParam(filter: string) {
  return new URLSearchParams({ [ExploreStateURLParams.Filters]: filter });
}

function names(managers: { name: string }[]) {
  return managers.map((manager) => manager.name);
}

function identifiersFor(
  filterManager: ExpressionFilterManager,
  metricsViewName: string,
) {
  return getAllIdentifiers(filterManager.topLevelJoiner.expr[metricsViewName]);
}

function exprOf(
  filterManager: ExpressionFilterManager,
  metricsViewName: string,
) {
  return filterManager.topLevelJoiner.expr[metricsViewName];
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe("setUrlParams", () => {
  it("builds a dimension chip from a per metrics view param", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);
    expect(filterManager.sortedFilterManagers.dimensions[0].mode).toBe(
      DimensionFilterMode.Select,
    );
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
    expect(filterManager.isComplexFilter).toBe(false);
  });

  it("builds a measure chip from a having param", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_IMPRESSIONS_MEASURE} gt 10)`,
      }),
    );

    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_IMPRESSIONS_MEASURE,
    ]);
    const measureManager = filterManager.sortedFilterManagers.measures[0];
    expect(measureManager.dimension).toBe(AD_BIDS_PUBLISHER_DIMENSION);
    expect(measureManager.operation).toBe(MeasureFilterOperation.GreaterThan);
    expect(measureManager.value1).toBe("10");
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
  });

  describe("comparison measure filters", () => {
    // The having clause references a suffixed accessor of the base measure.
    // The chip is keyed by the base measure and the suffix decides the filter type.
    // Relative values are stored as decimals in the param and shown as percentages.
    const cases = [
      {
        suffix: "_delta",
        type: MeasureFilterType.AbsoluteChange,
        paramValue: "10",
        value1: "10",
      },
      {
        suffix: "_delta_perc",
        type: MeasureFilterType.PercentChange,
        paramValue: "0.1",
        value1: "10",
      },
      {
        suffix: "_percent_of_total",
        type: MeasureFilterType.PercentOfTotal,
        paramValue: "0.25",
        value1: "25",
      },
    ];

    for (const { suffix, type, paramValue, value1 } of cases) {
      it(`builds a chip for the base measure from a ${suffix} filter`, () => {
        const filterManager = createFilterManager();

        filterManager.storeSync.setUrlParams(
          perMetricsViewParams({
            [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_IMPRESSIONS_MEASURE}${suffix} gt ${paramValue})`,
          }),
        );

        expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
          AD_BIDS_IMPRESSIONS_MEASURE,
        ]);
        const measureManager = filterManager.sortedFilterManagers.measures[0];
        expect(measureManager.dimension).toBe(AD_BIDS_PUBLISHER_DIMENSION);
        expect(measureManager.type).toBe(type);
        expect(measureManager.operation).toBe(
          MeasureFilterOperation.GreaterThan,
        );
        expect(measureManager.value1).toBe(value1);

        // The condition is applied to the metrics view with the suffixed accessor, exactly once.
        expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
          createAndExpression([
            createSubQueryExpression(
              AD_BIDS_PUBLISHER_DIMENSION,
              [AD_BIDS_IMPRESSIONS_MEASURE],
              createBinaryExpression(
                `${AD_BIDS_IMPRESSIONS_MEASURE}${suffix}`,
                V1Operation.OPERATION_GT,
                Number(paramValue),
              ),
            ),
          ]),
        );
      });

      it(`writes a ${suffix} filter back to the param unchanged`, () => {
        const filterManager = createFilterManager();
        const param = `${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE}${suffix} GT ${paramValue})`;
        filterManager.storeSync.setUrlParams(
          perMetricsViewParams({ [AD_BIDS_METRICS_NAME]: param }),
        );

        const searchParams = new URLSearchParams();
        filterManager.applyFilterToParams(searchParams);

        expect(searchParams.toString()).toEqual(
          perMetricsViewParams({ [AD_BIDS_METRICS_NAME]: param }).toString(),
        );
      });
    }
  });

  it("reads an in-list filter back as in-list mode", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN LIST ('Google','Facebook')`,
      }),
    );

    expect(filterManager.sortedFilterManagers.dimensions[0].mode).toBe(
      DimensionFilterMode.InList,
    );
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google", "Facebook"]);
  });

  it("applies the singular param to every metrics view and shares one manager", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
    );

    expect(Object.keys(filterManager.topLevelJoiner.expr)).toEqual([
      AD_BIDS_METRICS_NAME,
      AD_BIDS_MIRROR_METRICS_NAME,
    ]);
    // One chip, backed by a single manager instance, so editing it updates the
    // filter for both metrics views at once.
    expect(filterManager.sortedFilterManagers.dimensions).toHaveLength(1);
    expect(filterManager.topLevelJoiner.param).toEqual({
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    });
  });

  it("reads the filter out of a compressed param", () => {
    const filterManager = createFilterManager();

    // Compression replaces the whole search string, so `f.<metricsView>` is only inside `gzipped_state`.
    const compressed = new URLSearchParams({
      [ExploreStateURLParams.GzippedParams]: compressUrlParams(
        perMetricsViewParams({
          [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        }).toString(),
      ),
    });
    filterManager.storeSync.setUrlParams(compressed);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);
  });

  it("merges the per metrics view param with the singular one", () => {
    const filterManager = createFilterManager();

    const searchParams = sharedParam(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
    searchParams.set(
      `${ExploreStateURLParams.Filters}.${AD_BIDS_MIRROR_METRICS_NAME}`,
      `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
    );
    filterManager.storeSync.setUrlParams(searchParams);

    // The mirror reads its own param rather than the singular one. The two are then merged into
    // the one filter the chips edit, and each metrics view gets the part of it that it defines:
    // `country` is mirror only, so AdBids is left with `publisher` alone.
    expect(identifiersFor(filterManager, AD_BIDS_METRICS_NAME)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
    // Chips are the union across metrics views, sorted by name.
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
  });

  it("lets the per metrics view params override the singular one", () => {
    const filterManager = createFilterManager();

    // An embed host passes the legacy singular param, and the dashboard has since written its own
    // per metrics view params. The latter are the newer state, so the singular param must not be
    // ANDed in as a second condition on the same dimension: the chips cannot show that, and the
    // two value sets together match nothing.
    const searchParams = sharedParam(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
    const ownParams = perMetricsViewParams({
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
      [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    });
    ownParams.forEach((value, key) => searchParams.set(key, value));
    filterManager.storeSync.setUrlParams(searchParams);

    expect(filterManager.isComplexFilter).toBe(false);
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Facebook"]);
    expect(filterManager.topLevelJoiner.param).toEqual({
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
      [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    });
  });

  it("drops filters on identifiers the metrics view does not define", () => {
    const filterManager = createFilterManager();

    // `country` belongs to the mirror only, so AdBids cannot filter on it.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );

    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toBeUndefined();
    // The filter itself is not dropped: the chips are shared, so the mirror still applies it.
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });

  // The messages match `convertURLSearchParamsToExploreState`, since embedders get them from `buildValidatedExploreUrl`.
  // Every case uses the singular param, so it is checked against the url parser as well,
  // except where the url parser groups several fields into one error.
  describe("reports the params it drops", () => {
    const cases: {
      title: string;
      params: URLSearchParams;
      errors: (string | RegExp)[];
      // The explore whose dimensions and measures restrict the filter fields.
      explore?: V1ExploreSpec;
      // Whether the url parser reports the same errors.
      matchesUrlParser?: boolean;
    }[] = [
      {
        title: "nothing for a valid filter",
        params: sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
        errors: [],
      },
      {
        title: "a filter that does not parse",
        params: sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') ??`),
        errors: [/^Selected filter is invalid: /],
      },
      {
        title: "an incomplete filter",
        params: sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google'`),
        errors: [
          `Failed to parse filter: ${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google'`,
        ],
      },
      {
        title: "unknown dimensions of IN filters, keeping the rest",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND unknown_one IN ('a') AND unknown_two NIN ('b')`,
        ),
        errors: [
          'Selected filter dimension: "unknown_one" is not valid.',
          'Selected filter dimension: "unknown_two" is not valid.',
        ],
        matchesUrlParser: false,
      },
      {
        title: "an unknown dimension of several conditions once",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND (unknown_one IN ('a') OR unknown_one IN ('b'))`,
        ),
        errors: ['Selected filter dimension: "unknown_one" is not valid.'],
      },
      {
        title: "an unknown field of another condition",
        params: sharedParam(`unknown_field LIKE '%a%'`),
        errors: ['Selected filter field: "unknown_field" is not valid.'],
      },
      {
        title: "an unknown measure of a measure filter",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} having (unknown_measure GT 10)`,
        ),
        errors: ['Selected filter field: "unknown_measure" is not valid.'],
      },
      {
        title: "the dimension of a measure filter",
        params: sharedParam(
          `unknown_dimension having (${AD_BIDS_IMPRESSIONS_MEASURE} GT 10)`,
        ),
        errors: [
          'Selected filter dimension: "unknown_dimension" is not valid.',
        ],
      },
      {
        title: "a dimension of the metrics view the explore does not expose",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        ),
        errors: [
          `Selected filter dimension: "${AD_BIDS_DOMAIN_DIMENSION}" is not valid.`,
        ],
        explore: AD_BIDS_EXPLORE_WITH_DELETED_DIMENSION,
      },
      {
        title: "a measure of the metrics view the explore does not expose",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} GT 10)`,
        ),
        errors: [
          `Selected filter field: "${AD_BIDS_BID_PRICE_MEASURE}" is not valid.`,
        ],
        explore: AD_BIDS_EXPLORE_WITH_DELETED_MEASURE,
      },
      {
        title: "a time dimension the explore exposes",
        params: sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_TIMESTAMP_DIMENSION} IN ('2026-12-07')`,
        ),
        errors: [
          `Selected filter dimension: "${AD_BIDS_TIMESTAMP_DIMENSION}" is not valid.`,
        ],
        explore: {
          ...AD_BIDS_EXPLORE_INIT,
          dimensions: [
            ...AD_BIDS_EXPLORE_INIT.dimensions!,
            AD_BIDS_TIMESTAMP_DIMENSION,
          ],
        },
      },
      {
        title: "a dimension of an explore that exposes none",
        params: sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
        errors: [
          `Selected filter dimension: "${AD_BIDS_PUBLISHER_DIMENSION}" is not valid.`,
        ],
        explore: { ...AD_BIDS_EXPLORE_INIT, dimensions: [] },
      },
    ];

    for (const {
      title,
      params,
      errors,
      explore = AD_BIDS_EXPLORE_INIT,
      matchesUrlParser = true,
    } of cases) {
      it(title, () => {
        const yamlConfigProvider = new YAMLConfigProvider();
        yamlConfigProvider.update({
          restrictedDimensions: explore.dimensions,
          restrictedMeasures: explore.measures,
        });
        const filterManager = createFilterManager(yamlConfigProvider);

        const returnedErrors = filterManager.storeSync.setUrlParams(params);

        expect(returnedErrors).toHaveLength(errors.length);
        errors.forEach((error, i) =>
          expect(returnedErrors[i].message).toMatch(error),
        );
        expect(filterManager.storeSync.errors).toEqual(returnedErrors);

        if (!matchesUrlParser) return;
        const { errors: parserErrors } = convertURLSearchParamsToExploreState(
          params,
          AD_BIDS_METRICS_WITH_TIME_DIMENSION,
          explore,
        );
        expect(returnedErrors.map((e) => e.message)).toEqual(
          parserErrors.map((e) => e.message),
        );
      });
    }

    it("keeps the valid conditions next to the dropped ones", () => {
      const filterManager = createFilterManager();

      filterManager.storeSync.setUrlParams(
        sharedParam(
          `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND unknown_dimension IN ('a')`,
        ),
      );

      expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
        AD_BIDS_PUBLISHER_DIMENSION,
      ]);
    });
  });

  it("keeps a dimension filter each metrics view defines on its own", () => {
    const filterManager = createFilterManager();

    // `domain` is AdBids only and `country` is mirror only, so the merged filter splits back into
    // one condition per metrics view.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );

    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
    );
    expect(exprOf(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_COUNTRY_DIMENSION, ["US"]),
      ]),
    );
    // Each dimension carries a single filter, so both are editable as chips.
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(filterManager.isComplexFilter).toBe(false);
  });

  it("keeps a measure filter each metrics view defines on its own", () => {
    const filterManager = createFilterManager();

    // `bid_price` on `domain` is AdBids only, `publisher_count` on `country` is mirror only.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} gt 10)`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} having (${AD_BIDS_PUBLISHER_COUNT_MEASURE} lt 5)`,
      }),
    );

    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_BID_PRICE_MEASURE,
      AD_BIDS_PUBLISHER_COUNT_MEASURE,
    ]);
    // A measure filter is a subquery grouped by a dimension, so it reaches only the metrics view
    // that defines both the measure and the dimension.
    expect(identifiersFor(filterManager, AD_BIDS_METRICS_NAME)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.isComplexFilter).toBe(false);
  });

  it("flags an OR filter as complex", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') OR ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );

    expect(filterManager.isComplexFilter).toBe(true);
  });

  it("flags two filters on the same dimension as complex", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Facebook')`,
      }),
    );

    expect(filterManager.isComplexFilter).toBe(true);
  });

  it("flags a dimension filtered differently in each metrics view as complex", () => {
    const filterManager = createFilterManager();

    // A single chip can only show one of the two, and editing it would leave the mirror on
    // `Facebook`, so the whole filter falls back to the read only advanced filter.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
      }),
    );

    expect(filterManager.isComplexFilter).toBe(true);
  });

  it("does not flag the same filter in every metrics view as complex", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(filterManager.isComplexFilter).toBe(false);
    expect(filterManager.sortedFilterManagers.dimensions).toHaveLength(1);
  });

  it("clears the temporary filter name", () => {
    const filterManager = createFilterManager();

    filterManager.addNewFilter(AD_BIDS_DOMAIN_DIMENSION);
    expect(filterManager.temporaryFilterName).toBe(AD_BIDS_DOMAIN_DIMENSION);

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(filterManager.temporaryFilterName).toBeUndefined();
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
  });
});

describe("single param form", () => {
  function createSingleParamFilterManager(
    yamlConfigProvider: YAMLConfigProvider = new YAMLConfigProvider(),
  ) {
    const { value, destroy } = createInEffectRoot(
      () =>
        new ExpressionFilterManager(
          metricsViewsProvider,
          yamlConfigProvider,
          true,
        ),
    );
    cleanups.push(destroy);
    return value;
  }

  it("ignores per metrics view params", () => {
    const filterManager = createSingleParamFilterManager();

    // Explore only reads the singular param, so the chips must not pick up anything else.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
  });

  it("reads and writes back the singular param", () => {
    const filterManager = createSingleParamFilterManager();
    const filter = `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`;

    filterManager.storeSync.setUrlParams(sharedParam(filter));
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);

    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);
    expect(searchParams.toString()).toEqual(sharedParam(filter).toString());
  });

  it("keeps an explore's required and pinned chips through a clear and reports the required filter as missing", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.update({
      pinnedFilters: [AD_BIDS_DOMAIN_DIMENSION],
      requiredFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });
    const filterManager = createSingleParamFilterManager(yamlConfigProvider);
    const missingRequiredFilters = () =>
      getMissingRequiredFilters(
        filterManager,
        metricsViewsProvider,
        yamlConfigProvider,
      );

    // Without a value for the required filter, the explore is not shown.
    expect(missingRequiredFilters()).toEqual([AD_BIDS_PUBLISHER_DIMENSION]);

    // The explore's default filter arrives through the singular param.
    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Contoso')`),
    );
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(missingRequiredFilters()).toEqual([]);

    filterManager.clear();

    // The chips stay, without a value, and the required filter is missing again.
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(filterManager.hasSomeFilter).toBe(false);
    expect(missingRequiredFilters()).toEqual([AD_BIDS_PUBLISHER_DIMENSION]);
  });
});

describe("metrics view names change", () => {
  // These tests change the metrics views, so each gets its own provider.
  async function createFilterManagerWithOwnProvider(
    metricsViewNames: string[],
  ) {
    const provider = await createTestMetricsViewsProvider(metricsViewNames);
    const { value, destroy } = createInEffectRoot(
      () =>
        new ExpressionFilterManager(provider.value, new YAMLConfigProvider()),
    );
    cleanups.push(() => {
      destroy();
      provider.value.cleanup();
      provider.destroy();
    });
    return { provider: provider.value, filterManager: value };
  }

  it("queues params until the specs of the new metrics views load", async () => {
    const { provider, filterManager } =
      await createFilterManagerWithOwnProvider([AD_BIDS_METRICS_NAME]);
    expect(filterManager.ready).toBe(true);

    // A metrics view that is never mocked stays loading.
    provider.setMetricsViewNames([AD_BIDS_METRICS_NAME, "missing_metrics"]);
    expect(provider.specsReady).toBe(false);
    expect(filterManager.ready).toBe(false);

    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`),
    );
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);

    provider.setMetricsViewNames([AD_BIDS_METRICS_NAME]);
    expect(filterManager.ready).toBe(true);
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
  });

  it("drops filters the new metrics views do not define", async () => {
    const { provider, filterManager } =
      await createFilterManagerWithOwnProvider([
        AD_BIDS_METRICS_NAME,
        AD_BIDS_MIRROR_METRICS_NAME,
      ]);
    filterManager.storeSync.setUrlParams(
      sharedParam(
        `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      ),
    );
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);

    const internalChanges: string[] = [];
    cleanups.push(
      filterManager.storeSync.on("internal-change", (params) =>
        internalChanges.push(params.toString()),
      ),
    );

    // Only the mirror defines country.
    provider.setMetricsViewNames([AD_BIDS_METRICS_NAME]);
    await new Promise<void>((resolve) => queueMicrotask(resolve));

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(internalChanges).toEqual([
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }).toString(),
    ]);
  });
});

describe("yaml config change", () => {
  // A canvas applies its metrics views and then its config, both from the same ResolveCanvas
  // response. When the metrics view specs are already loaded, applying the names parses the
  // queued params right away, before the config is known.
  it("adds required and pinned chips when the config lands after the params", async () => {
    const provider = await createTestMetricsViewsProvider([
      AD_BIDS_METRICS_NAME,
    ]);
    provider.value.setMetricsViewNames([]);
    const yamlConfigProvider = new YAMLConfigProvider();
    const { value: filterManager, destroy } = createInEffectRoot(
      () => new ExpressionFilterManager(provider.value, yamlConfigProvider),
    );
    cleanups.push(() => {
      destroy();
      provider.value.cleanup();
      provider.destroy();
    });
    expect(filterManager.ready).toBe(false);

    // Queued until the specs are ready, which they are as soon as the names are applied.
    filterManager.storeSync.setUrlParams(new URLSearchParams());
    provider.value.setMetricsViewNames([AD_BIDS_METRICS_NAME]);
    expect(filterManager.ready).toBe(true);
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);

    yamlConfigProvider.update({
      pinnedFilters: [AD_BIDS_PUBLISHER_DIMENSION, AD_BIDS_IMPRESSIONS_MEASURE],
      requiredFilters: [AD_BIDS_DOMAIN_DIMENSION],
    });

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_IMPRESSIONS_MEASURE,
    ]);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toBeUndefined();
  });

  it("keeps the chips it has when the config is applied again", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.update({
      pinnedFilters: [AD_BIDS_PUBLISHER_DIMENSION],
      requiredFilters: [],
    });
    const filterManager = createFilterManager(yamlConfigProvider);
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );
    const chipsBefore = filterManager.sortedFilterManagers.dimensions;
    expect(names(chipsBefore)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);

    yamlConfigProvider.update({
      pinnedFilters: [AD_BIDS_PUBLISHER_DIMENSION],
      requiredFilters: [],
    });

    const chipsAfter = filterManager.sortedFilterManagers.dimensions;
    expect(chipsAfter.length).toBe(chipsBefore.length);
    chipsAfter.forEach((chip, i) => expect(chip).toBe(chipsBefore[i]));
  });

  it("skips pinned filters the metrics views do not define", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    const filterManager = createFilterManager(yamlConfigProvider);

    yamlConfigProvider.update({
      pinnedFilters: ["not_a_field"],
      requiredFilters: [],
    });

    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
  });
});

describe("single-select filters", () => {
  function createSingleSelectFilterManager() {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.update({
      singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });
    return createFilterManager(yamlConfigProvider);
  }

  function publisherParam(filterManager: ExpressionFilterManager) {
    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);
    return searchParams.get(
      `${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`,
    );
  }

  it("replaces the value when another one is picked", () => {
    const filterManager = createSingleSelectFilterManager();

    filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (dfm) =>
      dfm.toggleValue("Google", false),
    );
    filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (dfm) =>
      dfm.toggleValue("Facebook", false),
    );

    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    );
  });

  it("keeps one of the values appended at once and reports only that one", () => {
    const filterManager = createSingleSelectFilterManager();

    const added = filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (dfm) => dfm.appendSelectedValues(["Google", "Facebook"]),
    );

    expect(added).toEqual(["Facebook"]);
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    );
  });

  it("narrows a param with several values to the last one, and drops an exclude or a contains", () => {
    const filterManager = createSingleSelectFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google','Facebook')`,
      }),
    );
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    );

    // Including an excluded value instead would show the opposite.
    // `NEQ` is the url form of `!=`, which alert and report links write for one excluded value.
    for (const param of [
      `${AD_BIDS_PUBLISHER_DIMENSION} NEQ 'Google'`,
      `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google','Facebook')`,
      `${AD_BIDS_PUBLISHER_DIMENSION} LIKE '%oo%'`,
    ]) {
      filterManager.storeSync.setUrlParams(
        perMetricsViewParams({ [AD_BIDS_METRICS_NAME]: param }),
      );
      expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toBeUndefined();
    }
  });

  it("drops an exclude when the config lands after the params", async () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    const filterManager = createFilterManager(yamlConfigProvider);
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google')`,
      }),
    );

    yamlConfigProvider.update({
      singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });

    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toBeUndefined();
    // `stateChanged` writes the params in a microtask.
    await Promise.resolve();
    expect(
      filterManager.storeSync.searchParams?.get(
        `${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`,
      ),
    ).toBeNull();
  });

  it("leaves the other dimensions multi-select", () => {
    const filterManager = createSingleSelectFilterManager();

    filterManager.dimensionFilterAction(AD_BIDS_DOMAIN_DIMENSION, (dfm) =>
      dfm.appendSelectedValues(["google.com", "facebook.com"]),
    );

    expect(
      (
        filterManager.filterManagersMap[
          AD_BIDS_DOMAIN_DIMENSION
        ] as DimensionFilterManager
      ).selectedValues,
    ).toEqual(["google.com", "facebook.com"]);
  });

  it("narrows the params when the config is loaded before them", () => {
    const filterManager = createSingleSelectFilterManager();
    const urlParams = perMetricsViewParams({
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google','Facebook') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com','facebook.com')`,
    });

    filterManager.storeSync.setUrlParams(urlParams);

    // The params the next state change is compared against hold the value the chip shows.
    expect(
      filterManager.storeSync.searchParams?.get(
        `${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`,
      ),
    ).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com','facebook.com')`,
    );
    expect(
      (
        filterManager.filterManagersMap[
          AD_BIDS_PUBLISHER_DIMENSION
        ] as DimensionFilterManager
      ).selectedValues,
    ).toEqual(["Facebook"]);

    // The same url again normalizes to the current params, so it is not parsed again.
    const joinerBefore = filterManager.topLevelJoiner;
    filterManager.storeSync.setUrlParams(urlParams);
    expect(filterManager.topLevelJoiner).toBe(joinerBefore);
  });

  it("does not publish a param that already holds a single value", async () => {
    const filterManager = createSingleSelectFilterManager();
    const internalChange = vi.fn();
    cleanups.push(
      filterManager.storeSync.on("internal-change", internalChange),
    );

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );
    await Promise.resolve();

    expect(internalChange).not.toHaveBeenCalled();
  });

  it("applies a config that only changes the single-select filters", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.update({ singleSelectFilters: [] });

    yamlConfigProvider.update({
      singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });

    expect(
      yamlConfigProvider.isSingleSelectFilter(AD_BIDS_PUBLISHER_DIMENSION),
    ).toBe(true);
  });

  it("only treats the listed names as single-select", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.update({
      singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });

    expect(
      yamlConfigProvider.isSingleSelectFilter(AD_BIDS_PUBLISHER_DIMENSION),
    ).toBe(true);
    // Inherited properties of a plain object must not match.
    expect(yamlConfigProvider.isSingleSelectFilter("constructor")).toBe(false);
    expect(yamlConfigProvider.isSingleSelectFilter("toString")).toBe(false);
  });

  it("narrows the filter and writes the param when the config lands after the params", async () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    const filterManager = createFilterManager(yamlConfigProvider);
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google','Facebook')`,
      }),
    );
    const notify = vi.fn();
    const unsub = eventBus.on("notification", notify);
    cleanups.push(unsub);

    yamlConfigProvider.update({
      singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });

    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    );
    // `stateChanged` writes the param in a microtask.
    await Promise.resolve();
    expect(
      filterManager.storeSync.searchParams?.get(
        `${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`,
      ),
    ).toEqual(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`);
    expect(notify).not.toHaveBeenCalled();
  });
});

describe("exclude mode for a filter without values", () => {
  function publisherParam(filterManager: ExpressionFilterManager) {
    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);
    return searchParams.get(
      `${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`,
    );
  }

  function toggleExclude(filterManager: ExpressionFilterManager) {
    filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (dfm) =>
      dfm.toggleExclude(),
    );
  }

  function toggleValue(filterManager: ExpressionFilterManager, value: string) {
    filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (dfm) =>
      dfm.toggleValue(value, false),
    );
  }

  it("applies exclude toggled before the first value is picked", () => {
    const filterManager = createFilterManager();
    filterManager.keepExcludeModeWhileEmpty(AD_BIDS_PUBLISHER_DIMENSION);

    toggleExclude(filterManager);
    expect(publisherParam(filterManager)).toBeNull();
    expect(filterManager.isDimensionExcluded(AD_BIDS_PUBLISHER_DIMENSION)).toBe(
      true,
    );

    toggleValue(filterManager, "Google");
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google')`,
    );
  });

  it("keeps exclude after the last value is removed", () => {
    const filterManager = createFilterManager();
    filterManager.keepExcludeModeWhileEmpty(AD_BIDS_PUBLISHER_DIMENSION);

    toggleValue(filterManager, "Google");
    toggleExclude(filterManager);
    toggleValue(filterManager, "Google");
    expect(publisherParam(filterManager)).toBeNull();
    expect(filterManager.isDimensionExcluded(AD_BIDS_PUBLISHER_DIMENSION)).toBe(
      true,
    );

    toggleValue(filterManager, "Facebook");
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Facebook')`,
    );
  });

  it("starts a chip added from the filter bar in exclude", () => {
    const filterManager = createFilterManager();
    filterManager.keepExcludeModeWhileEmpty(AD_BIDS_PUBLISHER_DIMENSION);

    toggleExclude(filterManager);
    filterManager.addNewFilter(AD_BIDS_PUBLISHER_DIMENSION);
    expect(filterManager.isDimensionExcluded(AD_BIDS_PUBLISHER_DIMENSION)).toBe(
      true,
    );

    // The chip is dismissed without a value, so its empty manager stays until the next change.
    toggleValue(filterManager, "Facebook");
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Facebook')`,
    );
  });

  it("follows the mode committed from the chip", () => {
    const filterManager = createFilterManager();
    filterManager.keepExcludeModeWhileEmpty(AD_BIDS_PUBLISHER_DIMENSION);

    toggleExclude(filterManager);
    filterManager.addNewFilter(AD_BIDS_PUBLISHER_DIMENSION);
    // The chip edits its manager directly.
    const chipManager = filterManager.filterManagersMap[
      AD_BIDS_PUBLISHER_DIMENSION
    ] as DimensionFilterManager;
    chipManager.setSelectedValues(["Google"], false);
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
    chipManager.clear();
    expect(filterManager.isDimensionExcluded(AD_BIDS_PUBLISHER_DIMENSION)).toBe(
      false,
    );

    toggleValue(filterManager, "Facebook");
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Facebook')`,
    );
  });

  it("forgets exclude once the view stops tracking it", () => {
    const filterManager = createFilterManager();
    const stopTracking = filterManager.keepExcludeModeWhileEmpty(
      AD_BIDS_PUBLISHER_DIMENSION,
    );

    toggleExclude(filterManager);
    stopTracking();
    expect(filterManager.isDimensionExcluded(AD_BIDS_PUBLISHER_DIMENSION)).toBe(
      false,
    );

    toggleValue(filterManager, "Google");
    expect(publisherParam(filterManager)).toEqual(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
  });
});

describe("applyFilterToParams", () => {
  it("writes a param per metrics view and drops the legacy singular one", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
    );

    // The singular param seeded every metrics view, so keeping it would be a second source of
    // truth: removing the chip could not delete it, and the next read would restore the filter.
    const searchParams = sharedParam(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
    filterManager.applyFilterToParams(searchParams);

    expect(searchParams.toString()).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }).toString(),
    );
  });

  it("leaves nothing behind once the filter is removed", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
    );
    filterManager.sortedFilterManagers.dimensions[0].clear();

    const searchParams = sharedParam(
      `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );
    filterManager.applyFilterToParams(searchParams);

    expect(searchParams.toString()).toEqual("");
  });

  it("writes back the filter each metrics view holds on its own", () => {
    const filterManager = createFilterManager();
    const filterByMetricsView = {
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
    };
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams(filterByMetricsView),
    );

    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);

    expect(searchParams.toString()).toEqual(
      perMetricsViewParams(filterByMetricsView).toString(),
    );
  });

  it("writes back a measure filter each metrics view holds on its own", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} gt 10)`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} having (${AD_BIDS_PUBLISHER_COUNT_MEASURE} lt 5)`,
      }),
    );

    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);

    // The param is written with the canonical uppercase operator, whichever case it was read in.
    expect(searchParams.toString()).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} GT 10)`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} having (${AD_BIDS_PUBLISHER_COUNT_MEASURE} LT 5)`,
      }).toString(),
    );
  });
});

describe("dimension params with a binary operator", () => {
  /** The param the filter is written back as. */
  function roundTrip(filterManager: ExpressionFilterManager) {
    const searchParams = new URLSearchParams();
    filterManager.applyFilterToParams(searchParams);
    return searchParams.toString();
  }

  it("reads EQ as a single value selection and writes it back as IN", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} EQ 'google.com'`,
      }),
    );

    const [chip] = filterManager.sortedFilterManagers.dimensions;
    expect(chip.name).toBe(AD_BIDS_DOMAIN_DIMENSION);
    expect(chip.mode).toBe(DimensionFilterMode.Select);
    expect(chip.selectedValues).toEqual(["google.com"]);
    expect(chip.exclude).toBe(false);
    expect(filterManager.isComplexFilter).toBe(false);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
    );
    expect(roundTrip(filterManager)).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }).toString(),
    );
  });

  it("reads NEQ as an excluded single value selection and writes it back as NIN", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} NEQ 'google.com'`,
      }),
    );

    const [chip] = filterManager.sortedFilterManagers.dimensions;
    expect(chip.mode).toBe(DimensionFilterMode.Select);
    expect(chip.selectedValues).toEqual(["google.com"]);
    expect(chip.exclude).toBe(true);
    expect(filterManager.isComplexFilter).toBe(false);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"], true),
      ]),
    );
    expect(roundTrip(filterManager)).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} NIN ('google.com')`,
      }).toString(),
    );
  });

  it("applies a canvas default written with an equality", () => {
    const filterManager = createFilterManager();

    // A canvas `defaults.filters` of `domain = 'google.com' AND publisher IN ('Google')` reaches the
    // filter bar as the backend expression, flattened and converted to a param.
    const param = convertExpressionToFilterParam(
      flattenExpression(
        createAndExpression([
          createBinaryExpression(
            AD_BIDS_DOMAIN_DIMENSION,
            V1Operation.OPERATION_EQ,
            "google.com",
          ),
          createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
        ]),
      ),
      [],
    );
    expect(param).toEqual(
      `${AD_BIDS_DOMAIN_DIMENSION} EQ 'google.com' AND ${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
    );

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({ [AD_BIDS_METRICS_NAME]: param }),
    );

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(filterManager.isComplexFilter).toBe(false);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
      ]),
    );
  });

  it("keeps an operator the chips cannot show and flags the filter as complex", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} GT 'g' AND ${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(filterManager.isComplexFilter).toBe(true);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createBinaryExpression(
          AD_BIDS_DOMAIN_DIMENSION,
          V1Operation.OPERATION_GT,
          "g",
        ),
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
      ]),
    );
    // `publisher` is defined by both metrics views, so the mirror carries it too.
    expect(roundTrip(filterManager)).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} GT 'g' AND ${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }).toString(),
    );
  });

  it("keeps the operator through the dropdown clone and drops it once the chip is edited", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} LTE 'g'`,
      }),
    );
    const [chip] = filterManager.sortedFilterManagers.dimensions;

    // Opening and applying the dropdown without a change is a no-op.
    chip.apply(chip.clone());
    expect(roundTrip(filterManager)).toEqual(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} LTE 'g'`,
      }).toString(),
    );

    // A selection replaces the condition.
    chip.toggleValue("google.com", false);
    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
    );

    chip.clear();
    expect(roundTrip(filterManager)).toEqual("");
  });
});

describe("setExprForMetricsView / setParamForMetricsView", () => {
  it("sets the filter for one metrics view without touching the others", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`),
    );
    filterManager.setParamForMetricsView(
      AD_BIDS_MIRROR_METRICS_NAME,
      `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
    );

    expect(identifiersFor(filterManager, AD_BIDS_METRICS_NAME)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });

  it("sets a measure filter for one metrics view without touching the others", () => {
    const filterManager = createFilterManager();

    filterManager.setParamForMetricsView(
      AD_BIDS_METRICS_NAME,
      `${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} gt 10)`,
    );
    filterManager.setParamForMetricsView(
      AD_BIDS_MIRROR_METRICS_NAME,
      `${AD_BIDS_COUNTRY_DIMENSION} having (${AD_BIDS_PUBLISHER_COUNT_MEASURE} lt 5)`,
    );

    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_BID_PRICE_MEASURE,
      AD_BIDS_PUBLISHER_COUNT_MEASURE,
    ]);
    expect(identifiersFor(filterManager, AD_BIDS_METRICS_NAME)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });

  it("converts an expression to a param", () => {
    const filterManager = createFilterManager();

    filterManager.setExprForMetricsView(
      AD_BIDS_METRICS_NAME,
      createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google", "Facebook"]),
      ]),
    );

    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google", "Facebook"]);
  });

  it("converts an expression per metrics view to a param", () => {
    const filterManager = createFilterManager();

    filterManager.setExprForMetricsView(
      AD_BIDS_METRICS_NAME,
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
    );
    filterManager.setExprForMetricsView(
      AD_BIDS_MIRROR_METRICS_NAME,
      createAndExpression([
        createInExpression(AD_BIDS_COUNTRY_DIMENSION, ["US"]),
      ]),
    );

    expect(filterManager.topLevelJoiner.param).toEqual({
      [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
    });
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
  });

  it("clears the filter for a metrics view when given no expression", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );
    filterManager.setExprForMetricsView(AD_BIDS_METRICS_NAME, undefined);

    expect(exprOf(filterManager, AD_BIDS_METRICS_NAME)).toBeUndefined();
    expect(identifiersFor(filterManager, AD_BIDS_MIRROR_METRICS_NAME)).toEqual([
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });
});

describe("chip order", () => {
  it("shows pinned chips in the order of the pinned list, then the param filters by name", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.pinnedFilters = [
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ];
    const filterManager = createFilterManager(yamlConfigProvider);

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });

  it("leads with the required filters that are not pinned, in the order of the required list", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.requiredFilters = [
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ];
    yamlConfigProvider.pinnedFilters = [AD_BIDS_COUNTRY_DIMENSION];
    const filterManager = createFilterManager(yamlConfigProvider);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
      AD_BIDS_COUNTRY_DIMENSION,
    ]);
  });

  it("places a filter that is both required and pinned by the pinned list", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.requiredFilters = [AD_BIDS_DOMAIN_DIMENSION];
    yamlConfigProvider.pinnedFilters = [
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ];
    const filterManager = createFilterManager(yamlConfigProvider);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
  });

  it("moves a filter pinned in the editor after the pinned ones", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.pinnedFilters = [AD_BIDS_PUBLISHER_DIMENSION];
    const filterManager = createFilterManager(yamlConfigProvider);

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );
    yamlConfigProvider.togglePinnedFilter(AD_BIDS_COUNTRY_DIMENSION);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
      AD_BIDS_COUNTRY_DIMENSION,
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
  });

  it("gives required and pinned filters a chip without a value", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.requiredFilters = [AD_BIDS_DOMAIN_DIMENSION];
    yamlConfigProvider.pinnedFilters = [AD_BIDS_IMPRESSIONS_MEASURE];
    const filterManager = createFilterManager(yamlConfigProvider);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].expr,
    ).toBeUndefined();
    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_IMPRESSIONS_MEASURE,
    ]);
    expect(filterManager.sortedFilterManagers.measures[0].expr).toBeUndefined();
  });

  it("skips required filters that no metrics view defines", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.requiredFilters = ["not_a_field"];
    const filterManager = createFilterManager(yamlConfigProvider);

    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
  });

  it("sorts the param measures by name", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_IMPRESSIONS_MEASURE} gt 10) AND ${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} lt 2)`,
      }),
    );

    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_BID_PRICE_MEASURE,
      AD_BIDS_IMPRESSIONS_MEASURE,
    ]);
  });

  it("keys filterManagersMap by chip name", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_DOMAIN_DIMENSION} having (${AD_BIDS_BID_PRICE_MEASURE} lt 2)`,
      }),
    );

    expect(Object.keys(filterManager.filterManagersMap).sort()).toEqual([
      AD_BIDS_BID_PRICE_MEASURE,
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.filterManagersMap[AD_BIDS_PUBLISHER_DIMENSION],
    ).toBeInstanceOf(DimensionFilterManager);
    expect(
      filterManager.filterManagersMap[AD_BIDS_BID_PRICE_MEASURE],
    ).toBeInstanceOf(MeasureFilterManager);
  });
});

describe("addNewFilter", () => {
  it("opens a chip for a dimension that has no value yet", () => {
    const filterManager = createFilterManager();

    filterManager.addNewFilter(AD_BIDS_DOMAIN_DIMENSION);

    expect(filterManager.temporaryFilterName).toBe(AD_BIDS_DOMAIN_DIMENSION);
    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].expr,
    ).toBeUndefined();
  });

  it("opens a chip for a measure that has no value yet", () => {
    const filterManager = createFilterManager();

    filterManager.addNewFilter(AD_BIDS_BID_PRICE_MEASURE);

    expect(names(filterManager.sortedFilterManagers.measures)).toEqual([
      AD_BIDS_BID_PRICE_MEASURE,
    ]);
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
  });

  it("ignores a name no metrics view defines", () => {
    const filterManager = createFilterManager();

    filterManager.addNewFilter("not_a_field");

    expect(filterManager.temporaryFilterName).toBeUndefined();
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
  });

  it("does not duplicate a chip the param already covers", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );
    filterManager.addNewFilter(AD_BIDS_PUBLISHER_DIMENSION);

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);
  });
});

describe("dimensionFilterAction", () => {
  it("creates and keeps a manager for a dimension the param does not cover", () => {
    const filterManager = createFilterManager();

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.setSelectedValues(["Google"], false),
    );

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);
    expect(
      filterManager.filterManagersMap[AD_BIDS_PUBLISHER_DIMENSION],
    ).toBeInstanceOf(DimensionFilterManager);
  });

  it("drops the new manager when the callback leaves it without an expression", () => {
    const filterManager = createFilterManager();

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.clear(),
    );

    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
  });

  it("reuses the manager the param created", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );
    const existing = filterManager.sortedFilterManagers.dimensions[0];

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => {
        expect(manager).toBe(existing);
        manager.toggleValue("Facebook", false);
      },
    );

    expect(existing.selectedValues).toEqual(["Google", "Facebook"]);
    expect(filterManager.sortedFilterManagers.dimensions).toHaveLength(1);
  });

  it("returns the callback result", () => {
    const filterManager = createFilterManager();

    const result = filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.selectedValues.length,
    );

    expect(result).toBe(0);
  });

  it("does nothing for a measure or an unknown name", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_IMPRESSIONS_MEASURE} gt 10)`,
      }),
    );
    const callback = vi.fn();

    expect(
      filterManager.dimensionFilterAction(
        AD_BIDS_IMPRESSIONS_MEASURE,
        callback,
      ),
    ).toBeUndefined();
    expect(
      filterManager.dimensionFilterAction("not_a_field", callback),
    ).toBeUndefined();
    expect(callback).not.toHaveBeenCalled();
  });

  it("set => unset => set filters should add filter", () => {
    const filterManager = createFilterManager();

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.toggleValue("Google", false),
    );
    expect(
      filterManager.sortedFilterManagers.dimensions[0],
    ).not.toBeUndefined();
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.toggleValue("Google", false),
    );
    expect(filterManager.sortedFilterManagers.dimensions[0]).toBeUndefined();

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.toggleValue("Google", false),
    );
    expect(
      filterManager.sortedFilterManagers.dimensions[0],
    ).not.toBeUndefined();
    expect(
      filterManager.sortedFilterManagers.dimensions[0].selectedValues,
    ).toEqual(["Google"]);
  });

  // Click to filter from a chart, table, leaderboard or search while the dimension has a
  // Contains filter. The click selects a concrete value, so the filter converts to Select
  // the way it did before the filter managers existed, and the user is told about it.
  describe("with a Contains filter applied", () => {
    function createWithContainsFilter() {
      const filterManager = createFilterManager();
      filterManager.storeSync.setUrlParams(
        perMetricsViewParams({
          [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} LIKE '%oo%'`,
        }),
      );
      const manager = filterManager.sortedFilterManagers.dimensions[0];
      expect(manager.mode).toBe(DimensionFilterMode.Contains);
      expect(manager.inputText).toBe("oo");

      const emit = vi.spyOn(eventBus, "emit");
      cleanups.push(() => emit.mockRestore());
      return { filterManager, manager, emit };
    }

    it("toggleValue converts the filter to Select with the clicked value", () => {
      const { filterManager, manager, emit } = createWithContainsFilter();

      filterManager.dimensionFilterAction(
        AD_BIDS_PUBLISHER_DIMENSION,
        (manager) => manager.toggleValue("Google", false),
      );

      expect(manager.mode).toBe(DimensionFilterMode.Select);
      expect(manager.inputText).toBe("");
      expect(manager.selectedValues).toEqual(["Google"]);
      expect(manager.expr).toEqual(
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
      );
      expect(filterManager.topLevelJoiner.param[AD_BIDS_METRICS_NAME]).toBe(
        `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      );
      expect(emit).toHaveBeenCalledWith(
        "notification",
        expect.objectContaining({ message: m.filter_converted_to_select() }),
      );
    });

    it("toggleValue keeps exclude when converting", () => {
      const filterManager = createFilterManager();
      filterManager.storeSync.setUrlParams(
        perMetricsViewParams({
          [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} NLIKE '%oo%'`,
        }),
      );

      filterManager.dimensionFilterAction(
        AD_BIDS_PUBLISHER_DIMENSION,
        (manager) => manager.toggleValue("Google", false),
      );

      expect(filterManager.topLevelJoiner.param[AD_BIDS_METRICS_NAME]).toBe(
        `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google')`,
      );
    });

    it("appendSelectedValues converts the filter to Select with the added values", () => {
      const { filterManager, manager, emit } = createWithContainsFilter();

      // The callback return type is `any`, hence the cast.
      const added = filterManager.dimensionFilterAction(
        AD_BIDS_PUBLISHER_DIMENSION,
        (manager) => manager.appendSelectedValues(["Google", "Facebook"]),
      ) as string[];

      expect(added).toEqual(["Google", "Facebook"]);
      expect(manager.mode).toBe(DimensionFilterMode.Select);
      expect(manager.selectedValues).toEqual(["Google", "Facebook"]);
      expect(filterManager.topLevelJoiner.param[AD_BIDS_METRICS_NAME]).toBe(
        `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google','Facebook')`,
      );
      expect(emit).toHaveBeenCalledWith(
        "notification",
        expect.objectContaining({ message: m.filter_converted_to_select() }),
      );
    });

    it("removeSelectedValues leaves the Contains filter alone", () => {
      const { filterManager, manager, emit } = createWithContainsFilter();

      filterManager.dimensionFilterAction(
        AD_BIDS_PUBLISHER_DIMENSION,
        (manager) => manager.removeSelectedValues(["Google"]),
      );

      expect(manager.mode).toBe(DimensionFilterMode.Contains);
      expect(filterManager.topLevelJoiner.param[AD_BIDS_METRICS_NAME]).toBe(
        `${AD_BIDS_PUBLISHER_DIMENSION} LIKE '%oo%'`,
      );
      expect(emit).not.toHaveBeenCalledWith("notification", expect.anything());
    });
  });
});

describe("clear", () => {
  it("removes every chip and the temporary filter", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );
    filterManager.addNewFilter(AD_BIDS_DOMAIN_DIMENSION);

    filterManager.clear();

    expect(filterManager.temporaryFilterName).toBeUndefined();
    expect(filterManager.topLevelJoiner.expr).toEqual({});
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
  });

  it("resets the complex flag", () => {
    const filterManager = createFilterManager();

    // A top level OR has no chip, so the bar shows the read only advanced filter.
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') OR ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );
    expect(filterManager.isComplexFilter).toBe(true);

    filterManager.clear();

    // The navigation after a clear does not parse the params again, so `clear` resets the flag itself.
    expect(filterManager.isComplexFilter).toBe(false);
    expect(filterManager.topLevelJoiner.expr).toEqual({});
    expect(filterManager.sortedFilterManagers.dimensions).toEqual([]);
    expect(filterManager.sortedFilterManagers.measures).toEqual([]);
  });

  it("keeps the required and pinned chips", () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    yamlConfigProvider.requiredFilters = [AD_BIDS_DOMAIN_DIMENSION];
    const filterManager = createFilterManager(yamlConfigProvider);

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );
    filterManager.clear();

    expect(names(filterManager.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_DOMAIN_DIMENSION,
    ]);
    expect(
      filterManager.sortedFilterManagers.dimensions[0].expr,
    ).toBeUndefined();
  });
});

describe("getOtherDimensionsFilter", () => {
  function setupThreeDimensions() {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );
    return filterManager;
  }

  it("ands the other dimension filters that apply to the metrics view", () => {
    const filterManager = setupThreeDimensions();

    // `country` is a mirror-only dimension, so it is left out of the AdBids filter.
    expect(
      filterManager.getOtherDimensionsFilter(
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_METRICS_NAME,
      ),
    ).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
    );
  });

  it("only includes dimensions the given metrics view defines", () => {
    const filterManager = setupThreeDimensions();

    expect(
      filterManager.getOtherDimensionsFilter(
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_MIRROR_METRICS_NAME,
      ),
    ).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_COUNTRY_DIMENSION, ["US"]),
      ]),
    );
  });

  it("returns undefined when no other dimension is filtered", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );

    expect(
      filterManager.getOtherDimensionsFilter(
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_METRICS_NAME,
      ),
    ).toBeUndefined();
  });
});

describe("getSelectedDimensionValuesStore", () => {
  // Only a Contains filter queries, so the other cases never touch the client.
  const client = {} as RuntimeClient;

  function selectedValues(
    filterManager: ExpressionFilterManager,
    dimensionName: string,
  ) {
    return get(
      filterManager.getSelectedDimensionValuesStore(
        client,
        AD_BIDS_METRICS_NAME,
        dimensionName,
      ),
    ).data;
  }

  it.each([
    ["a select filter", `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google','Yahoo')`],
    [
      "an exclude filter",
      `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google','Yahoo')`,
    ],
    [
      "an in list filter",
      `${AD_BIDS_PUBLISHER_DIMENSION} IN LIST ('Google','Yahoo')`,
    ],
  ])("reads the values of %s", (_, filter) => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({ [AD_BIDS_METRICS_NAME]: filter }),
    );

    expect(selectedValues(filterManager, AD_BIDS_PUBLISHER_DIMENSION)).toEqual([
      "Google",
      "Yahoo",
    ]);
    expect(selectedValues(filterManager, AD_BIDS_DOMAIN_DIMENSION)).toEqual([]);
  });

  it("selects nothing in a complex filter", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') OR ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );

    expect(selectedValues(filterManager, AD_BIDS_PUBLISHER_DIMENSION)).toEqual(
      [],
    );
  });
});

describe("createLocalFilterStore", () => {
  it("scopes a new manager to a single metrics view and shares the yaml config", async () => {
    const yamlConfigProvider = new YAMLConfigProvider();
    // MetricsViewsProvider calls createQuery,
    // so it has to be created inside a component rather than a bare effect root.
    const rendered = renderInRuntimeContext(({ runtimeClient }) => {
      const provider = new MetricsViewsProvider(runtimeClient, [
        AD_BIDS_METRICS_NAME,
        AD_BIDS_MIRROR_METRICS_NAME,
      ]);
      const filterManager = new ExpressionFilterManager(
        provider,
        yamlConfigProvider,
      );
      return {
        provider,
        filterManager,
        local: filterManager.createLocalFilterStore(
          new MetricsViewsProvider(runtimeClient, [AD_BIDS_METRICS_NAME]),
        ),
      };
    });
    cleanups.push(() => {
      rendered.value.local.metricsViewsProvider.cleanup();
      rendered.value.provider.cleanup();
      rendered.destroy();
    });

    const { local } = rendered.value;
    await waitForMetricsViewSpecs(local.metricsViewsProvider, [
      AD_BIDS_METRICS_NAME,
    ]);

    expect(local.metricsViewsProvider.metricsViewNames).toEqual([
      AD_BIDS_METRICS_NAME,
    ]);
    expect(local.yamlConfigProvider).toBe(yamlConfigProvider);

    // The mirror-only dimension is out of scope for the local store.
    local.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`),
    );
    expect(local.sortedFilterManagers.dimensions).toEqual([]);

    local.storeSync.setUrlParams(
      sharedParam(`${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`),
    );
    expect(names(local.sortedFilterManagers.dimensions)).toEqual([
      AD_BIDS_PUBLISHER_DIMENSION,
    ]);
    // The parent manager is untouched.
    expect(
      rendered.value.filterManager.sortedFilterManagers.dimensions,
    ).toEqual([]);
  });
});

describe("exprByMetricsView", () => {
  it("builds an expression per metrics view", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
        [AD_BIDS_MIRROR_METRICS_NAME]: `${AD_BIDS_COUNTRY_DIMENSION} IN ('US')`,
      }),
    );

    expect(filterManager.exprByMetricsView).toEqual({
      [AD_BIDS_METRICS_NAME]: createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["google.com"]),
      ]),
      // `publisher` is defined by both metrics views, so it applies to the mirror as well.
      [AD_BIDS_MIRROR_METRICS_NAME]: createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
        createInExpression(AD_BIDS_COUNTRY_DIMENSION, ["US"]),
      ]),
    });
    expect(filterManager.hasSomeFilter).toBe(true);
  });

  it("omits metrics views with no filter", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );

    expect(Object.keys(filterManager.exprByMetricsView)).toEqual([
      AD_BIDS_METRICS_NAME,
    ]);
  });

  it("is empty before any filter is set", () => {
    const filterManager = createFilterManager();

    expect(filterManager.exprByMetricsView).toEqual({});
    expect(filterManager.hasSomeFilter).toBe(false);
  });

  it("picks up a filter added outside the params", async () => {
    const filterManager = createFilterManager();

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.setSelectedValues(["Google"], false),
    );

    // `publisher` belongs to both metrics views, so both get the filter.
    expect(filterManager.exprByMetricsView).toEqual({
      [AD_BIDS_METRICS_NAME]: createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
      ]),
      [AD_BIDS_MIRROR_METRICS_NAME]: createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
      ]),
    });
  });

  it("mirrors exprByMetricsView into the svelte 4 store", () => {
    const filterManager = createFilterManager();

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com')`,
      }),
    );
    flushSync();

    expect(get(filterManager.exprByMetricsViewStore)).toEqual(
      filterManager.exprByMetricsView,
    );
  });
});

describe("filter-changed", () => {
  /** Records the source of every `filter-changed` the manager reports. */
  function recordSources(filterManager: ExpressionFilterManager) {
    const sources: (string | undefined)[] = [];
    cleanups.push(
      filterManager.on("filter-changed", ({ source }) => {
        sources.push(source);
      }),
    );
    return sources;
  }

  it("reports a chip edit with no source", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );
    const sources = recordSources(filterManager);

    // The chips hold the managers and mutate them directly, without going through the root.
    filterManager.sortedFilterManagers.dimensions[0].toggleValue(
      "Facebook",
      false,
    );

    expect(sources).toEqual([undefined]);
  });

  it("reports the source an action was applied with", () => {
    const filterManager = createFilterManager();
    const sources = recordSources(filterManager);

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.setSelectedValues(["Google"], false),
      "component-1",
    );
    filterManager.measureFilterAction(
      AD_BIDS_IMPRESSIONS_MEASURE,
      (manager) =>
        manager.setMeasureFilter(AD_BIDS_PUBLISHER_DIMENSION, {
          measure: AD_BIDS_IMPRESSIONS_MEASURE,
          type: MeasureFilterType.Value,
          operation: MeasureFilterOperation.GreaterThan,
          value1: "10",
          value2: "",
        }),
      "component-2",
    );

    expect(sources).toEqual(["component-1", "component-2"]);
  });

  it("does not carry the source past the action it was given to", () => {
    const filterManager = createFilterManager();
    const sources = recordSources(filterManager);

    filterManager.dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.setSelectedValues(["Google"], false),
      "component-1",
    );
    // Same manager, edited from the chip this time.
    filterManager.filterManagersMap[AD_BIDS_PUBLISHER_DIMENSION].clear();

    expect(sources).toEqual(["component-1", undefined]);
  });

  it("reports clear with no source", () => {
    const filterManager = createFilterManager();
    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`,
      }),
    );
    const sources = recordSources(filterManager);

    filterManager.clear();

    expect(sources).toEqual([undefined]);
  });

  it("stays quiet while the param is parsed into managers", () => {
    const filterManager = createFilterManager();
    const sources = recordSources(filterManager);

    filterManager.storeSync.setUrlParams(
      perMetricsViewParams({
        [AD_BIDS_METRICS_NAME]: `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google') AND ${AD_BIDS_PUBLISHER_DIMENSION} having (${AD_BIDS_IMPRESSIONS_MEASURE} gt 10)`,
      }),
    );
    // Reading the chips rebuilds every manager from the param.
    expect(filterManager.sortedFilterManagers.dimensions).toHaveLength(1);
    expect(filterManager.sortedFilterManagers.measures).toHaveLength(1);
    flushSync();

    // A component that filters writes its change back to the url, which lands here.
    // Reporting the reparse would look like a second, sourceless change.
    expect(sources).toEqual([]);
  });
});
