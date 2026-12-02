import { appendEphemeralSpecMeasures } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import { requestExactNames } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
import { allDimensions } from "@rilldata/web-common/features/dashboards/state-managers/selectors/dimensions";
import { exploreExactSurface } from "@rilldata/web-common/features/dashboards/exact-measures/explore-surfaces";
import { exactMeasureContextFor } from "@rilldata/web-common/features/dashboards/state-managers/selectors/exact-measures";
import { allMeasures } from "@rilldata/web-common/features/dashboards/state-managers/selectors/measures";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import {
  dimensionSearchText,
  metricsExplorerStore,
} from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import { timeControlStateSelector } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type { TimeRangeString } from "@rilldata/web-common/lib/time/types";
import { type Readable, derived } from "svelte/store";
import {
  canEnablePivotComparison,
  getPivotConfigKey,
  splitPivotChips,
} from "./pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  PivotChipType,
  type PivotDataStoreConfig,
  type PivotTimeConfig,
} from "./types";

let lastKey: string | undefined = undefined;

/**
 * Extract out config relevant to pivot from dashboard and meta store
 */
export function getPivotConfig(
  ctx: StateManagers,
): Readable<PivotDataStoreConfig> {
  return derived(
    [
      ctx.validSpecStore,
      ctx.timeRangeSummaryStore,
      ctx.dashboardStore,
      dimensionSearchText,
    ],
    ([validSpec, timeRangeSummary, dashboardStore, searchText]) => {
      if (
        !validSpec?.data?.metricsView ||
        !validSpec?.data?.explore ||
        timeRangeSummary.isFetching
      ) {
        return {
          measureNames: [],
          rowDimensionNames: [],
          colDimensionNames: [],
          allMeasures: [],
          allDimensions: [],
          whereFilter: dashboardStore.whereFilter,
          pivot: dashboardStore.pivot,
          time: {} as PivotTimeConfig,
          comparisonTime: undefined,
          enableComparison: false,
          searchText,
          isFlat: false,
        };
      }

      const { metricsView, explore } = validSpec.data;

      // This indirection makes sure only one update of dashboard store triggers this
      const timeControl = timeControlStateSelector([
        metricsView,
        explore,
        timeRangeSummary,
        dashboardStore,
      ]);

      const time: PivotTimeConfig = {
        timeStart: timeControl.timeStart,
        timeEnd: timeControl.timeEnd,
        timeZone: dashboardStore?.selectedTimezone || "UTC",
        timeDimension:
          dashboardStore.selectedTimeDimension ||
          metricsView.timeDimension ||
          "",
      };

      const enableComparison =
        canEnablePivotComparison(
          dashboardStore.pivot,
          timeControl.comparisonTimeStart,
        ) && !!timeControl.showTimeComparison;

      let comparisonTime: TimeRangeString | undefined = undefined;
      if (enableComparison) {
        comparisonTime = {
          start: timeControl.comparisonTimeStart,
          end: timeControl.comparisonTimeEnd,
        };
      }

      const { dimension: colDimensions, measure: colMeasures } =
        splitPivotChips(dashboardStore.pivot.columns);
      const { dimension: rowDimensions, measure: rowMeasures } =
        splitPivotChips(dashboardStore.pivot.rows);

      const isFlat = dashboardStore.pivot.tableMode === "flat";

      // Measures are one axis: the zone that holds them decides the layout.
      // A flat table has no measure axis, so its measures always read as columns.
      const measuresOnRows = !isFlat && rowMeasures.length > 0;
      // The measures form one block at either end of the rows: last when the
      // rows start with a dimension (see placePivotRows).
      const measuresLast =
        measuresOnRows &&
        dashboardStore.pivot.rows[0]?.type !== PivotChipType.Measure;
      const measureChips = measuresOnRows ? rowMeasures : colMeasures;

      const ephemeralMeasures = dashboardStore.ephemeralMeasures ?? [];

      // Measures to request exactly: the pivot's own selection plus the pivot
      // measures that reference a selected measure.
      const exactMeasures = [
        ...requestExactNames(
          measureChips.map((m) => m.id),
          exactMeasureContextFor(
            { dashboard: dashboardStore, validMetricsView: metricsView },
            exploreExactSurface.pivot,
          ),
        ),
      ];

      const measureNames = measureChips.flatMap((m) => {
        const measureName = m.id;
        const group = [measureName];

        if (enableComparison) {
          group.push(
            `${measureName}${COMPARISON_DELTA}`,
            `${measureName}${COMPARISON_PERCENT}`,
          );
        }
        return group;
      });

      // This is temporary until we have a better way to handle time grains
      let rowDimensionNames = rowDimensions.map((d) => {
        if (d.type === PivotChipType.Time) {
          return `${time.timeDimension}_rill_${d.id}`;
        }
        return d.id;
      });

      let colDimensionNames = colDimensions.map((d) => {
        if (d.type === PivotChipType.Time) {
          return `${time.timeDimension}_rill_${d.id}`;
        }
        return d.id;
      });

      /**
       * For flat table, internally rows have all
       * the dimensions and measures are in columns
       */
      if (isFlat) {
        rowDimensionNames = colDimensionNames;
        colDimensionNames = [];
      }

      const config: PivotDataStoreConfig = {
        measureNames,
        rowDimensionNames,
        colDimensionNames,
        // Ephemeral measures get a synthetic spec entry so column definitions
        // (labels, formatters, tooltips) resolve them like any other measure.
        allMeasures: appendEphemeralSpecMeasures(
          allMeasures({
            validMetricsView: metricsView,
            validExplore: explore,
          }),
          ephemeralMeasures,
        ),
        allDimensions: allDimensions({
          validMetricsView: metricsView,
          validExplore: explore,
        }),
        whereFilter: dashboardStore.whereFilter,
        pivot: dashboardStore.pivot,
        enableComparison,
        comparisonTime,
        time,
        searchText,
        isFlat,
        measuresOnRows,
        measuresLast,
        ephemeralMeasures,
        exactMeasures,
      };

      const currentKey = getPivotConfigKey(config);

      if (lastKey !== currentKey) {
        // Reset rowPage when pivot config changes
        lastKey = currentKey;
        if (config.pivot.rowPage !== 1) {
          metricsExplorerStore.setPivotRowPage(dashboardStore.name, 1);
          config.pivot.rowPage = 1;
        }
      }

      return config;
    },
  );
}
