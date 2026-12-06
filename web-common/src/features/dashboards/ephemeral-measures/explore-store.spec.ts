import { PIVOT_ROW_TOTAL_KEY } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  type PivotChipData,
  PivotChipType,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import {
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
  AD_BIDS_TIME_RANGE_SUMMARY,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { getInitExploreStateForTest } from "@rilldata/web-common/features/dashboards/stores/test-data/helpers";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
import type { NotificationMessage } from "@rilldata/web-common/lib/event-bus/events";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { get } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

const PROFIT = {
  name: "profit",
  displayName: "Profit",
  expression: "impressions * 2",
};

describe("metricsExplorerStore ephemeral measures", () => {
  let notifications: NotificationMessage[];
  let unsubscribe: () => void;

  beforeEach(() => {
    metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
    metricsExplorerStore.init(
      AD_BIDS_EXPLORE_NAME,
      getInitExploreStateForTest(
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
        AD_BIDS_EXPLORE_INIT,
        AD_BIDS_TIME_RANGE_SUMMARY,
      ),
    );
    notifications = [];
    unsubscribe = eventBus.on("notification", (n) => notifications.push(n));
  });

  afterEach(() => unsubscribe());

  const definitions = () =>
    get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME]
      .ephemeralMeasures ?? [];

  it("confirms creates, updates and deletes", () => {
    metricsExplorerStore.addEphemeralMeasure(AD_BIDS_EXPLORE_NAME, PROFIT);
    metricsExplorerStore.updateEphemeralMeasure(AD_BIDS_EXPLORE_NAME, {
      ...PROFIT,
      displayName: "Net profit",
    });
    expect(definitions()).toEqual([{ ...PROFIT, displayName: "Net profit" }]);

    metricsExplorerStore.removeEphemeralMeasure(
      AD_BIDS_EXPLORE_NAME,
      "profit",
      AD_BIDS_EXPLORE_INIT,
    );
    expect(definitions()).toEqual([]);
    expect(notifications.map((n) => n.message)).toEqual([
      m.dashboard_pivot_ephemeral_created({ name: "Profit" }),
      m.dashboard_pivot_ephemeral_updated({ name: "Net profit" }),
      m.dashboard_pivot_ephemeral_deleted({ name: "Net profit" }),
    ]);
  });

  it("removes the uses of a measure whose definition is gone, silently", () => {
    const state = () =>
      get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME];
    state().visibleMeasures = ["profit", ...state().visibleMeasures];

    metricsExplorerStore.removeEphemeralMeasure(
      AD_BIDS_EXPLORE_NAME,
      "profit",
      AD_BIDS_EXPLORE_INIT,
    );

    expect(state().visibleMeasures).not.toContain("profit");
    expect(notifications).toEqual([]);
  });

  describe("in a pivot with measures on rows", () => {
    const chip = (id: string, type: PivotChipType): PivotChipData => ({
      id,
      title: id,
      type,
    });
    const publisher = chip("publisher", PivotChipType.Dimension);
    const domain = chip("domain", PivotChipType.Dimension);
    const impressions = chip("impressions", PivotChipType.Measure);
    const bidPrice = chip("bid_price", PivotChipType.Measure);
    // The chip the store places for the ad hoc measure
    const profit: PivotChipData = {
      id: PROFIT.name,
      title: PROFIT.displayName,
      type: PivotChipType.Measure,
    };
    const pivot = () =>
      get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME].pivot;

    beforeEach(() => {
      metricsExplorerStore.createPivot(
        AD_BIDS_EXPLORE_NAME,
        [publisher, impressions, bidPrice],
        [domain],
      );
    });

    it("adds a new measure to the rows, first among the measures", () => {
      // The totals column sorts by the first measure, which the new one becomes
      metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
        { id: PIVOT_ROW_TOTAL_KEY, desc: true },
      ]);
      metricsExplorerStore.addEphemeralMeasure(AD_BIDS_EXPLORE_NAME, PROFIT);

      expect(pivot().rows).toEqual([publisher, profit, impressions, bidPrice]);
      expect(pivot().columns).toEqual([domain]);
      expect(pivot().sorting).toEqual([]);
    });

    describe("with the ad hoc measure placed in the rows", () => {
      const netProfit = { ...PROFIT, displayName: "Net profit" };
      const renamed = { ...profit, title: netProfit.displayName };
      const rename = () =>
        metricsExplorerStore.updateEphemeralMeasure(
          AD_BIDS_EXPLORE_NAME,
          netProfit,
        );
      const remove = () =>
        metricsExplorerStore.removeEphemeralMeasure(
          AD_BIDS_EXPLORE_NAME,
          "profit",
          AD_BIDS_EXPLORE_INIT,
        );

      beforeEach(() => {
        metricsExplorerStore.createPivot(
          AD_BIDS_EXPLORE_NAME,
          [publisher, profit, impressions],
          [domain],
        );
      });

      it("renames the measure's chip in the rows", () => {
        rename();
        expect(pivot().rows).toEqual([publisher, renamed, impressions]);
      });

      it("removes the measure's chip from the rows", () => {
        metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
          { id: "publisher", desc: false },
        ]);
        remove();
        expect(pivot().rows).toEqual([publisher, impressions]);
        expect(pivot().columns).toEqual([domain]);
        // The row header's sort does not depend on the measures
        expect(pivot().sorting).toEqual([{ id: "publisher", desc: false }]);
      });

      it("switches back from a flat table with the current chips", () => {
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
        expect(pivot().rows).toEqual([]);
        rename();
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
        expect(pivot().tableMode).toBe("nest");
        expect(pivot().rows).toEqual([publisher, renamed, impressions]);
        expect(pivot().columns).toEqual([domain]);
      });

      it("keeps the measures on rows when all of them changed while flat", () => {
        metricsExplorerStore.setPivotRows(AD_BIDS_EXPLORE_NAME, [
          publisher,
          profit,
        ]);
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
        remove();
        metricsExplorerStore.addPivotField(
          AD_BIDS_EXPLORE_NAME,
          bidPrice,
          false,
        );
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
        expect(pivot().rows).toEqual([publisher, bidPrice]);
        expect(pivot().columns).toEqual([domain]);
      });

      it.each([
        ["on rows", [publisher, profit, impressions], [domain]],
        ["on columns", [publisher], [domain, profit, impressions]],
      ])(
        "keeps the measures %s when a field is added to the flat table",
        (_, rows, columns) => {
          metricsExplorerStore.createPivot(AD_BIDS_EXPLORE_NAME, rows, columns);
          metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
          // As the "+" menu and the tag rows add a field to a flat table
          metricsExplorerStore.setPivotColumns(AD_BIDS_EXPLORE_NAME, [
            ...pivot().columns,
            bidPrice,
          ]);
          metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
          const onRows = rows.length > 1;
          expect(pivot().rows).toEqual(onRows ? [...rows, bidPrice] : rows);
          expect(pivot().columns).toEqual(
            onRows ? columns : [...columns, bidPrice],
          );
        },
      );

      it("drops the sorts by the first measure when spec sync removes it from the rows", () => {
        metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
          { id: PIVOT_ROW_TOTAL_KEY, desc: true },
        ]);
        // The explore no longer defines the measure (its chip has no
        // definition here), so spec sync removes it from the rows, and
        // Impressions becomes the first measure
        metricsExplorerStore.sync(AD_BIDS_EXPLORE_NAME, AD_BIDS_EXPLORE_INIT);
        expect(pivot().rows).toEqual([publisher, impressions]);
        expect(pivot().sorting).toEqual([]);
      });

      it.each([
        ["on rows", true],
        ["on columns", false],
      ])(
        "keeps a time row whose grain changed while flat, with the measures %s",
        (_, onRows) => {
          const day = chip("TIME_GRAIN_DAY", PivotChipType.Time);
          const month = chip("TIME_GRAIN_MONTH", PivotChipType.Time);
          metricsExplorerStore.createPivot(
            AD_BIDS_EXPLORE_NAME,
            onRows ? [day, publisher, impressions] : [day, publisher],
            onRows ? [domain] : [domain, impressions],
          );
          metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
          // As the time chip's grain menu changes it
          metricsExplorerStore.setPivotColumns(
            AD_BIDS_EXPLORE_NAME,
            pivot().columns.map((chip) =>
              chip.type === PivotChipType.Time ? month : chip,
            ),
          );
          metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
          expect(pivot().rows).toEqual(
            onRows ? [month, publisher, impressions] : [month, publisher],
          );
          expect(pivot().columns).toEqual(
            onRows ? [domain] : [domain, impressions],
          );
        },
      );

      it.each([
        ["on columns", [publisher, domain], [impressions], "c0v0m0"],
        ["on rows", [publisher, domain, impressions], [], PIVOT_ROW_TOTAL_KEY],
      ])(
        "keeps the sorts when spec sync removes a row dimension, with the measures %s",
        (_, rows, columns, sortId) => {
          const month = chip("TIME_GRAIN_MONTH", PivotChipType.Time);
          metricsExplorerStore.createPivot(AD_BIDS_EXPLORE_NAME, rows, [
            month,
            ...columns,
          ]);
          const sorting = [{ id: sortId, desc: true }];
          metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, sorting);
          // The explore drops the domain dimension
          metricsExplorerStore.sync(AD_BIDS_EXPLORE_NAME, {
            ...AD_BIDS_EXPLORE_INIT,
            dimensions: (AD_BIDS_EXPLORE_INIT.dimensions ?? []).filter(
              (name) => name !== domain.id,
            ),
          });
          expect(pivot().rows).toEqual(rows.filter((chip) => chip !== domain));
          expect(pivot().sorting).toEqual(sorting);
        },
      );

      it("remembers the nested layout of each Explore", () => {
        const other = `${AD_BIDS_EXPLORE_NAME}_other`;
        metricsExplorerStore.init(
          other,
          getInitExploreStateForTest(
            AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
            AD_BIDS_EXPLORE_INIT,
            AD_BIDS_TIME_RANGE_SUMMARY,
          ),
        );
        metricsExplorerStore.createPivot(other, [domain], [impressions]);

        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
        metricsExplorerStore.setPivotFlat(other, true);
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
        expect(pivot().rows).toEqual([publisher, profit, impressions]);
        metricsExplorerStore.remove(other);
      });

      it("forgets the nested layout when the Explore is reset", () => {
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
        // As saving the Explore's YAML resets it
        metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
        metricsExplorerStore.init(
          AD_BIDS_EXPLORE_NAME,
          getInitExploreStateForTest(
            AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
            AD_BIDS_EXPLORE_INIT,
            AD_BIDS_TIME_RANGE_SUMMARY,
          ),
        );
        // As a URL opens a flat table
        metricsExplorerStore.mergePartialExplorerEntity(AD_BIDS_EXPLORE_NAME, {
          pivot: {
            ...pivot(),
            tableMode: "flat",
            rows: [],
            columns: [domain, publisher, impressions],
          },
        });
        metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, false);
        expect(pivot().rows).toEqual([domain, publisher]);
        expect(pivot().columns).toEqual([impressions]);
      });
    });
  });
});
