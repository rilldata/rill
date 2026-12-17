import { protoBase64 } from "@bufbuild/protobuf";
import { toExpressionProto } from "@rilldata/web-common/features/dashboards/proto-state/toProto";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import {
  createAndExpression,
  createBinaryExpression,
  createInExpression,
  createSubQueryExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_PUBLISHER_DIMENSION,
  AD_BIDS_TIME_RANGE_SUMMARY,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { getInitExploreStateForTest } from "@rilldata/web-common/features/dashboards/stores/test-data/helpers";
import { convertURLSearchParamsToExploreState } from "@rilldata/web-common/features/dashboards/url-state/convertURLSearchParamsToExploreState";
import {
  applyURLToExploreState,
  getCleanMetricsExploreForAssertion,
  useTestFilterManager,
} from "@rilldata/web-common/features/dashboards/url-state/test/url-state-test-utils";
import type { DashboardTimeControls } from "@rilldata/web-common/lib/time/types";
import {
  DashboardDimensionFilter,
  DashboardState,
  DashboardState_ActivePage,
} from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import {
  type V1ExploreSpec,
  V1Operation,
} from "@rilldata/web-common/runtime-client";
import { beforeEach, describe, expect, it } from "vitest";
import {
  type PivotChipData,
  PivotChipType,
  type PivotState,
  type PivotTableMode,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";

// The filter manager validates the filter param against the metrics view specs, so an invalid
// filter has to be invalid for it as well.
const getFilterManager = useTestFilterManager({
  [AD_BIDS_METRICS_NAME]: AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
});

const PUBLISHER_CHIP: PivotChipData = {
  id: "publisher",
  title: "publisher",
  type: PivotChipType.Dimension,
};
const DOMAIN_CHIP: PivotChipData = {
  id: "domain",
  title: "domain",
  type: PivotChipType.Dimension,
};
const IMPRESSIONS_CHIP: PivotChipData = {
  id: "impressions",
  title: "impressions",
  type: PivotChipType.Measure,
};
const BID_PRICE_CHIP: PivotChipData = {
  id: "bid_price",
  title: "bid_price",
  type: PivotChipType.Measure,
};
const DAY_CHIP: PivotChipData = {
  id: V1TimeGrain.TIME_GRAIN_DAY,
  title: "day",
  type: PivotChipType.Time,
};

function pivotStateWith(
  rows: PivotChipData[],
  columns: PivotChipData[],
  tableMode: PivotTableMode = "nest",
): PivotState {
  return {
    rows,
    columns,
    sorting: [],
    expanded: {},
    columnPage: 1,
    rowPage: 1,
    enableComparison: true,
    activeCell: null,
    showTotalsColumn: true,
    showTotalsRow: true,
    totalsRowPosition: "top",
    tableMode,
  };
}

const TestCases: {
  title: string;
  url: string;
  errors: string[];
  entity: Partial<ExploreState>;
}[] = [
  {
    title: "Pivot: a field repeated in rows or columns is kept once",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher,domain,publisher&cols=impressions,time.day,impressions&table_mode=nest",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith(
        [PUBLISHER_CHIP, DOMAIN_CHIP],
        [IMPRESSIONS_CHIP, DAY_CHIP],
      ),
    },
  },
  {
    title: "Pivot: a field repeated in a flat table is kept once",
    url: "http://localhost/explore/AdBids_explore?view=pivot&cols=domain,publisher,impressions,bid_price,publisher&table_mode=flat",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith(
        [],
        [DOMAIN_CHIP, PUBLISHER_CHIP, IMPRESSIONS_CHIP, BID_PRICE_CHIP],
        "flat",
      ),
    },
  },
  {
    title: "Pivot: a dimension in both rows and columns stays in rows only",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher&cols=publisher,impressions&table_mode=nest",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith([PUBLISHER_CHIP], [IMPRESSIONS_CHIP]),
    },
  },
  {
    title:
      "Pivot: empty field names from a leading or trailing comma are dropped",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher,&cols=,impressions,bid_price&table_mode=nest",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith(
        [PUBLISHER_CHIP],
        [IMPRESSIONS_CHIP, BID_PRICE_CHIP],
      ),
    },
  },
  {
    title:
      "Pivot: unknown fields are still reported next to dropped empty names",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher,,pub&cols=impressions,&table_mode=nest",
    errors: [`Selected pivot row: "pub" is not valid.`],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith([PUBLISHER_CHIP], [IMPRESSIONS_CHIP]),
    },
  },
  {
    title:
      "Pivot: a measure in rows takes the column measures along to the rows, after the row dimensions",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=impressions,domain&cols=time.day,bid_price&table_mode=nest",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith(
        [DOMAIN_CHIP, IMPRESSIONS_CHIP, BID_PRICE_CHIP],
        [DAY_CHIP],
      ),
    },
  },
  {
    title: "Pivot: a flat table lists the fields of both zones as columns",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=impressions,domain&cols=time.day,bid_price&table_mode=flat",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: pivotStateWith(
        [],
        [DAY_CHIP, DOMAIN_CHIP, BID_PRICE_CHIP, IMPRESSIONS_CHIP],
        "flat",
      ),
    },
  },
  {
    title: "Invalid filter syntax: unknown syntax",
    url: "http://localhost/explore/AdBids_explore?f=abc",
    errors: ["Failed to parse filter: abc"],
    entity: {},
  },
  {
    title: "Invalid filter syntax: incorrect syntax",
    url: "http://localhost/explore/AdBids_explore?f=publisher+I+('ABC')",
    errors: [
      `Selected filter is invalid: Syntax error at line 1 col 12:

1 publisher I ('ABC')
             ^

Unexpected " ".`,
    ],
    entity: {},
  },
  {
    title: "Invalid filter: missing dimension",
    url: "http://localhost/explore/AdBids_explore?f=pub+IN+('ABC')",
    errors: [`Selected filter dimension: "pub" is not valid.`],
    entity: {},
  },
  {
    title: "Invalid filter: missing dimension in measure filter",
    url: "http://localhost/explore/AdBids_explore?f=publisher+IN+('ABC')+AND+pub+having+(impressions+lt+10)",
    errors: [`Selected filter dimension: "pub" is not valid.`],
    entity: {
      // partial valid filter is retained
      whereFilter: createAndExpression([
        createInExpression("publisher", ["ABC"]),
      ]),
    },
  },
  {
    title: "Invalid filter: missing measure in measure filter",
    url: "http://localhost/explore/AdBids_explore?f=publisher+IN+('ABC')+AND+publisher+having+(imp+lt+10)",
    errors: [`Selected filter field: "imp" is not valid.`],
    entity: {
      // partial valid filter is retained
      whereFilter: createAndExpression([
        createInExpression("publisher", ["ABC"]),
      ]),
    },
  },

  {
    title: "Time range without a grain is adaptive",
    url: "http://localhost/explore/AdBids_explore?tr=7D",
    errors: [],
    entity: {
      selectedTimeRange: {
        interval: "TIME_GRAIN_DAY",
        name: "7D",
      } as DashboardTimeControls,
      adaptiveTimeGrain: true,
    },
  },
  {
    title: "Fixed grain",
    url: "http://localhost/explore/AdBids_explore?tr=7D&grain=hour",
    errors: [],
    entity: {
      selectedTimeRange: {
        interval: "TIME_GRAIN_HOUR",
        name: "7D",
      } as DashboardTimeControls,
      adaptiveTimeGrain: false,
    },
  },
  {
    title: "Invalid time ranges",
    url: "http://localhost/explore/AdBids_explore?tr=abc&grain=xyz",
    errors: [
      `Selected time range: "abc" is not valid.`,
      `Selected time grain: "xyz" is not valid.`,
    ],
    entity: {},
  },
  {
    title: "Invalid time ranges: only comparison is invalid",
    url: "http://localhost/explore/AdBids_explore?tr=P4W&grain=week&compare_tr=xyz",
    errors: [`Selected compare time range: "xyz" is not valid.`],
    entity: {
      selectedTimeRange: {
        interval: "TIME_GRAIN_WEEK",
        name: "P4W",
      } as DashboardTimeControls,
      adaptiveTimeGrain: false,
    },
  },

  {
    title: "Invalid measure/dimension visibility selections",
    url: "http://localhost/explore/AdBids_explore?dims=pub,domain&measures=imps,bid_price",
    errors: [
      `Selected measure: "imps" is not valid.`,
      `Selected dimension: "pub" is not valid.`,
      // The url has no sort, so the rill default one fills it in, but the url hides that measure.
      `Selected sort by measure: "impressions" is not valid. It is hidden.`,
    ],
    entity: {
      visibleMeasures: ["bid_price"],
      allMeasuresVisible: false,
      // Moved off the hidden measure by correctExploreState.
      leaderboardSortByMeasureName: "bid_price",
      leaderboardMeasureNames: ["bid_price"],
      visibleDimensions: ["domain"],
      allDimensionsVisible: false,
    },
  },
  {
    title: "Duplicate measure/dimension visibility selections",
    url: "http://localhost/explore/AdBids_explore?dims=publisher,domain,publisher&measures=impressions,bid_price,impressions",
    errors: [],
    entity: {
      visibleMeasures: ["impressions", "bid_price"],
      allMeasuresVisible: true,
      visibleDimensions: ["publisher", "domain"],
      allDimensionsVisible: true,
    },
  },
  {
    title: "Invalid sort by",
    url: "http://localhost/explore/AdBids_explore?sort_by=bp",
    errors: [`Selected sort by measure: "bp" is not valid.`],
    entity: {
      // defaults to 1st measure
      leaderboardSortByMeasureName: "impressions",
    },
  },
  {
    title: "Invalid expanded dimension",
    url: "http://localhost/explore/AdBids_explore?expand_dim=pub",
    errors: [`Selected expanded dimension: "pub" is not valid.`],
    entity: {
      // active page is set to default
      activePage: DashboardState_ActivePage.DEFAULT,
      selectedDimensionName: "",
    },
  },
  {
    title: "Invalid pivot sort: measure not in the pivot",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher&cols=domain,impressions&sort_by=bid_price&sort_dir=DESC&table_mode=nest",
    errors: [`Selected pivot sort field: "bid_price" is not valid.`],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: {
        rows: [
          {
            id: "publisher",
            title: "publisher",
            type: PivotChipType.Dimension,
          },
        ],
        columns: [
          { id: "domain", title: "domain", type: PivotChipType.Dimension },
          {
            id: "impressions",
            title: "impressions",
            type: PivotChipType.Measure,
          },
        ],
        // The sort is dropped since the pivot's queries cannot sort by it.
        sorting: [],
        expanded: {},
        columnPage: 1,
        rowPage: 1,
        enableComparison: true,
        activeCell: null,
        showTotalsColumn: true,
        showTotalsRow: true,
        totalsRowPosition: "top",
        tableMode: "nest",
        rowLimit: undefined,
        measureFormatting: undefined,
      },
    },
  },
  {
    title: "Valid pivot sort: comparison column of a measure in the pivot",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher&cols=impressions&sort_by=impressions__delta_abs&sort_dir=DESC&table_mode=nest",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: {
        rows: [
          {
            id: "publisher",
            title: "publisher",
            type: PivotChipType.Dimension,
          },
        ],
        columns: [
          {
            id: "impressions",
            title: "impressions",
            type: PivotChipType.Measure,
          },
        ],
        sorting: [{ id: "impressions__delta_abs", desc: true }],
        expanded: {},
        columnPage: 1,
        rowPage: 1,
        enableComparison: true,
        activeCell: null,
        showTotalsColumn: true,
        showTotalsRow: true,
        totalsRowPosition: "top",
        tableMode: "nest",
        rowLimit: undefined,
        measureFormatting: undefined,
      },
    },
  },
  {
    title: "Pivot time pills with their own order",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher&cols=time.month:desc,time.day:asc,domain:desc,time.week:latest,impressions&table_mode=nest",
    // Only a time entry carries an order, and only a known one.
    errors: [
      `Selected pivot columns: "domain:desc,time.week:latest" are not valid.`,
    ],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: {
        rows: [
          {
            id: "publisher",
            title: "publisher",
            type: PivotChipType.Dimension,
          },
        ],
        columns: [
          {
            id: V1TimeGrain.TIME_GRAIN_MONTH,
            title: TIME_GRAIN.TIME_GRAIN_MONTH.label,
            type: PivotChipType.Time,
            timeOrder: "desc",
          },
          {
            id: V1TimeGrain.TIME_GRAIN_DAY,
            title: TIME_GRAIN.TIME_GRAIN_DAY.label,
            type: PivotChipType.Time,
          },
          {
            id: "impressions",
            title: "impressions",
            type: PivotChipType.Measure,
          },
        ],
        sorting: [],
        expanded: {},
        columnPage: 1,
        rowPage: 1,
        enableComparison: true,
        activeCell: null,
        showTotalsColumn: true,
        showTotalsRow: true,
        totalsRowPosition: "top",
        tableMode: "nest",
        rowLimit: undefined,
        measureFormatting: undefined,
      },
    },
  },
  {
    title: "Legacy pivot time column order overrides the order of each pill",
    url: "http://localhost/explore/AdBids_explore?view=pivot&rows=publisher&cols=time.month,time.day:asc,impressions&table_mode=nest&time_column_order=desc",
    errors: [],
    entity: {
      activePage: DashboardState_ActivePage.PIVOT,
      pivot: {
        rows: [
          {
            id: "publisher",
            title: "publisher",
            type: PivotChipType.Dimension,
          },
        ],
        columns: [
          {
            id: V1TimeGrain.TIME_GRAIN_MONTH,
            title: TIME_GRAIN.TIME_GRAIN_MONTH.label,
            type: PivotChipType.Time,
            timeOrder: "desc",
          },
          {
            id: V1TimeGrain.TIME_GRAIN_DAY,
            title: TIME_GRAIN.TIME_GRAIN_DAY.label,
            type: PivotChipType.Time,
            timeOrder: "desc",
          },
          {
            id: "impressions",
            title: "impressions",
            type: PivotChipType.Measure,
          },
        ],
        sorting: [],
        expanded: {},
        columnPage: 1,
        rowPage: 1,
        enableComparison: true,
        activeCell: null,
        showTotalsColumn: true,
        showTotalsRow: true,
        totalsRowPosition: "top",
        tableMode: "nest",
        rowLimit: undefined,
        measureFormatting: undefined,
      },
    },
  },
];

/**
 * Has tests that call convertURLSearchParamsToExploreState directly.
 * Unlike url-state-variations that tests actions on explore state.
 * TODO: find a good unification of test cases so that a single set of cases run all variations.
 */
describe("direct convertURLSearchParamsToExploreState variations", () => {
  beforeEach(() => {
    metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
  });

  for (const { title, url, errors, entity } of TestCases) {
    it(title, () => {
      metricsExplorerStore.init(
        AD_BIDS_EXPLORE_NAME,
        getInitExploreStateForTest(
          AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
          AD_BIDS_EXPLORE_INIT,
          AD_BIDS_TIME_RANGE_SUMMARY,
        ),
      );
      const initState = getCleanMetricsExploreForAssertion();

      const errorsFromUrl = applyURLToExploreState(
        new URL(url),
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
        AD_BIDS_EXPLORE_INIT,
        getFilterManager(),
      );
      expect(errorsFromUrl.map((e) => e.message)).toEqual(errors);
      const currentState = getCleanMetricsExploreForAssertion();
      // current state should match the initial state
      expect(currentState).toEqual({
        ...initState,
        ...entity,
      });
    });
  }
});

describe("legacy state url param", () => {
  it("drops filters on fields the metrics view no longer has", () => {
    // The explore's last valid spec still names the stale fields, but its metrics view dropped them.
    const staleExploreSpec: V1ExploreSpec = {
      ...AD_BIDS_EXPLORE_INIT,
      measures: [...AD_BIDS_EXPLORE_INIT.measures!, "stale_measure"],
      dimensions: [...AD_BIDS_EXPLORE_INIT.dimensions!, "stale_dimension"],
    };
    const legacyState = new DashboardState({
      where: toExpressionProto(
        createAndExpression([
          createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Yahoo"]),
          createInExpression("stale_dimension", ["Google"]),
        ]),
      ),
      // Becomes a measure filter that selects both measures.
      having: [
        new DashboardDimensionFilter({
          name: AD_BIDS_DOMAIN_DIMENSION,
          filter: toExpressionProto(
            createAndExpression([
              createBinaryExpression(
                AD_BIDS_IMPRESSIONS_MEASURE,
                V1Operation.OPERATION_GT,
                10,
              ),
              createBinaryExpression(
                "stale_measure",
                V1Operation.OPERATION_GT,
                5,
              ),
            ]),
          ),
        }),
      ],
    });

    const { partialExploreState, errors } =
      convertURLSearchParamsToExploreState(
        new URLSearchParams({
          state: protoBase64.enc(legacyState.toBinary()),
        }),
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
        staleExploreSpec,
      );

    expect(partialExploreState.whereFilter).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Yahoo"]),
        createSubQueryExpression(
          AD_BIDS_DOMAIN_DIMENSION,
          [AD_BIDS_IMPRESSIONS_MEASURE],
          createAndExpression([
            createBinaryExpression(
              AD_BIDS_IMPRESSIONS_MEASURE,
              V1Operation.OPERATION_GT,
              10,
            ),
          ]),
        ),
      ]),
    );
    expect(errors.map((e) => e.message)).toEqual(
      expect.arrayContaining([
        `Selected filter dimension: "stale_dimension" is not valid.`,
        `Selected filter field: "stale_measure" is not valid.`,
      ]),
    );
  });
});

describe("single-select filters", () => {
  it("drops a filter that excludes values, and narrows one with several values to the last one", () => {
    const { partialExploreState } = convertURLSearchParamsToExploreState(
      new URLSearchParams({
        f: `${AD_BIDS_PUBLISHER_DIMENSION} NIN ('Google','Facebook') AND ${AD_BIDS_DOMAIN_DIMENSION} IN ('google.com','facebook.com')`,
      }),
      AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
      {
        ...AD_BIDS_EXPLORE_INIT,
        singleSelectFilters: [
          AD_BIDS_PUBLISHER_DIMENSION,
          AD_BIDS_DOMAIN_DIMENSION,
        ],
      },
    );

    // Including the excluded value instead would show the opposite.
    expect(partialExploreState.whereFilter).toEqual(
      createAndExpression([
        createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["facebook.com"]),
      ]),
    );
  });
});
