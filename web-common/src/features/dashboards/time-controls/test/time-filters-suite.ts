import {
  type V1ResolvedTimeRange,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import type { PageMockForComponentTests } from "@rilldata/web-common/features/dashboards/state-managers/loaders/test/PageMockForComponentTests.ts";
import {
  DEFAULT_TIME_RANGE,
  resolvedTimeRange,
} from "@rilldata/web-common/features/dashboards/time-controls/test/rill-time-mocks";
import {
  getTimeGrainOptions,
  selectAdaptiveTimeGrain,
  selectComparisonTimeRange,
  selectSnapRefOrGrain,
  selectTimeGrain,
  selectTimeRange,
  snapOffsetToggleIsDisabled,
  toggleComparison,
  toggleSnapOffset,
  waitForTimeGrainLabel,
} from "@rilldata/web-common/features/dashboards/time-controls/test/time-filter-test-utils";
import { describe, expect, it } from "vitest";
import { act, waitFor } from "@testing-library/svelte";
import {
  DashboardShortcutAction,
  performDashboardShortcut,
} from "../../shortcuts/dashboard-shortcuts";

/**
 * How a test reads the filter state back.
 * Explore takes it from the dashboard store the filter bar writes to,
 * while a standalone filter bar has the manager itself as the only holder of the state.
 * TODO: this should not be needed and all variants should read/write from the manager.
 */
export interface TimeFilterManagerAccessor {
  getTimeRange(): V1ResolvedTimeRange | undefined;
  getTimeGrain(): V1TimeGrain | undefined;
  getComparisonTimeRange(): V1ResolvedTimeRange | undefined;
  getComparisonEnabled(): boolean;
}

export interface TimeFiltersRenderOptions {
  /** Url search to load the dashboard with, on top of the initial one. */
  initUrlSearch?: string;
  /** The label of the range `initUrlSearch` loads with; the label of the yaml default when omitted. */
  initTimeRangeLabel?: RegExp;
  /** The `time_grains` the metrics view declares; the standard grains when omitted. */
  timeGrains?: V1TimeGrain[];
  /** Sets `lock_time_zone` on the explore; a canvas has no such setting and ignores it. */
  lockTimeZone?: boolean;
}

/**
 * One way of rendering the filter bar.
 * The tests in this file drive the UI identically for every variant,
 * so a variant only covers where the filter state ends up and how it reaches the url.
 */
export interface TimeFiltersVariant {
  /** Renders the filter bar and resolves once it is ready for interaction. */
  render(options?: TimeFiltersRenderOptions): Promise<void>;
  timeFilterManager: TimeFilterManagerAccessor;
  /** Url search of the dashboard before any filter is applied. */
  initialUrlSearch: string;
  /** Url searches the dashboard goes through before the first filter is applied. */
  initialUrlSearchHistory: string[];
  /**
   * Url search once `timeParams`, the time params of the filter bar, are applied.
   * An `undefined` value removes the param.
   */
  urlSearchWithTimeParams(
    timeParams: Record<string, string | undefined>,
  ): string;
  /** A method rather than a field, since the page mock is rebuilt for every test. */
  pageMock(): PageMockForComponentTests;
  /** If true, the url search assertions will be no-op. */
  noUrlSync?: boolean;
  /**
   * If true, the url keeps a fixed grain that a new range does not allow,
   * rather than the grain in effect for that range.
   * TODO: remove once the grain rule for a disallowed url grain is settled (see `TimeFilterManager.timeGrain`).
   */
  urlKeepsDisallowedGrain?: boolean;
}

/**
 * The assertions that differ between variants, bound to one of them.
 * Every test asserts through these, so the test bodies themselves stay variant agnostic.
 */
function variantAssertions(variant: TimeFiltersVariant) {
  return {
    initialUrlSearch: variant.initialUrlSearch,
    urlSearchWithTimeParams: (timeParams: Record<string, string | undefined>) =>
      variant.urlSearchWithTimeParams(timeParams),

    assertTimeRange: (expected: V1ResolvedTimeRange) =>
      waitFor(() =>
        expect(variant.timeFilterManager.getTimeRange()).toEqual(expected),
      ),

    assertTimeGrain: (expected: V1TimeGrain) =>
      expect(variant.timeFilterManager.getTimeGrain()).toEqual(expected),

    assertComparisonTimeRange: (expected: V1ResolvedTimeRange) =>
      expect(variant.timeFilterManager.getComparisonTimeRange()).toEqual(
        expected,
      ),

    assertComparisonEnabled: (expected: boolean) =>
      expect(variant.timeFilterManager.getComparisonEnabled()).toEqual(
        expected,
      ),

    assertUrlSearch: (expectedSearch: string) => {
      if (variant.noUrlSync) return;
      variant.pageMock().assertSearchParams(expectedSearch);
    },

    /**
     * Asserts that the dashboard went through exactly `searches` after it loaded,
     * which is how the tests catch extra history entries.
     */
    assertUrlSearchHistory: (...searches: string[]) => {
      if (variant.noUrlSync) return;
      variant
        .pageMock()
        .assertSearchHistory([...variant.initialUrlSearchHistory, ...searches]);
    },
  };
}

export function testTimeRangeFilters(variant: TimeFiltersVariant) {
  const {
    urlSearchWithTimeParams,
    assertTimeRange,
    assertTimeGrain,
    assertUrlSearch,
    assertUrlSearchHistory,
  } = variantAssertions(variant);

  describe("Time range filters", () => {
    it("Should change time range and keep snap", async () => {
      await variant.render();

      // The dashboard loads on the yaml default, snapped to the day and padded to include today.
      await assertTimeRange(resolvedTimeRange(DEFAULT_TIME_RANGE));
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_DAY);

      // A range coarser than the snap keeps the whole `as of` clause, so the new range is anchored
      // at the same point in time as the one it replaces.
      await selectTimeRange(/Last 4 weeks/);

      const weeksTimeRange = "4W as of latest/D+1D";
      await assertTimeRange(resolvedTimeRange(weeksTimeRange));
      // Day is still a grain the wider interval allows, so the grain carries over as well.
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_DAY);
      const weeksUrlSearch = urlSearchWithTimeParams({ tr: weeksTimeRange });
      assertUrlSearch(weeksUrlSearch);
      // Applying the range should add a single entry to history.
      assertUrlSearchHistory(weeksUrlSearch);

      // A range finer than the snap narrows it to the grain of the range, keeping the offset.
      await selectTimeRange(/Last 12 hours/);

      const hoursTimeRange = "12h as of latest/h+1h";
      await assertTimeRange(resolvedTimeRange(hoursTimeRange));
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_HOUR);
      const hoursUrlSearch = urlSearchWithTimeParams({
        tr: hoursTimeRange,
        grain: variant.urlKeepsDisallowedGrain ? "day" : "hour",
      });
      assertUrlSearch(hoursUrlSearch);
      assertUrlSearchHistory(weeksUrlSearch, hoursUrlSearch);
    });

    it("Should change reference and snap grains", async () => {
      await variant.render();

      // Select 'watermark' as reference
      await selectSnapRefOrGrain("current time", "as of current day end");

      const nowTimeRange = "7D as of now/D+1D";
      await assertTimeRange(resolvedTimeRange(nowTimeRange));
      // Day is still the grain.
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_DAY);
      const nowUrlSearch = urlSearchWithTimeParams({
        tr: nowTimeRange,
      });
      assertUrlSearch(nowUrlSearch);
      // Applying the changes should add a single entry to history.
      assertUrlSearchHistory(nowUrlSearch);

      // Watermark snap doesn't allow snap to end
      await snapOffsetToggleIsDisabled();

      // Select 'hour' as snap grain
      await selectSnapRefOrGrain("hour", "as of current hour end");
      const nowHourTimeRange = "7D as of now/h+1h";
      await assertTimeRange(resolvedTimeRange(nowHourTimeRange));
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_DAY); // Snap doesnt change the selected grain
      const nowHourUrlSearch = urlSearchWithTimeParams({
        tr: nowHourTimeRange,
        grain: "day",
      });
      assertUrlSearch(nowHourUrlSearch);
      assertUrlSearchHistory(nowUrlSearch, nowHourUrlSearch);
    });

    it("Should change snap offset", async () => {
      await variant.render();

      // Toggle to start of time range
      await toggleSnapOffset("start");

      const defaultStartTimeRange = "7D as of latest/D";
      await assertTimeRange(resolvedTimeRange(defaultStartTimeRange));
      // Day is still the grain.
      assertTimeGrain(V1TimeGrain.TIME_GRAIN_DAY);
      const defaultStartUrlSearch = urlSearchWithTimeParams({
        tr: defaultStartTimeRange,
      });
      assertUrlSearch(defaultStartUrlSearch);
      // Applying the changes should add a single entry to history.
      assertUrlSearchHistory(defaultStartUrlSearch);
    });
  });
}

export function testComparisonTimeRangeFilters(variant: TimeFiltersVariant) {
  const {
    urlSearchWithTimeParams,
    assertComparisonTimeRange,
    assertComparisonEnabled,
    assertUrlSearch,
    assertUrlSearchHistory,
  } = variantAssertions(variant);

  describe("Comparison Time range filters", () => {
    // Explore resets its percent of total sort once the comparison turns on, dropping the sort params.
    // A canvas has no sort params, so this leaves its url as is.
    const urlSearchWithComparison = (
      timeParams: Record<string, string | undefined>,
    ) =>
      urlSearchWithTimeParams({
        ...timeParams,
        sort_type: undefined,
        sort_dir: undefined,
      });

    it("toggles comparison through the dashboard shortcut target", async () => {
      await variant.render();
      assertComparisonEnabled(false);
      await act(() => {
        expect(
          performDashboardShortcut(DashboardShortcutAction.ToggleComparison),
        ).toBe(true);
      });
      await waitFor(() => assertComparisonEnabled(true));
      await act(() => {
        expect(
          performDashboardShortcut(DashboardShortcutAction.ToggleComparison),
        ).toBe(true);
      });
      await waitFor(() => assertComparisonEnabled(false));
    });

    it("Should toggle comparison time range", async () => {
      await variant.render();

      assertComparisonEnabled(false);
      // Comparison time range is always calculated
      assertComparisonTimeRange({
        expression: "rill-PP",
        start: "2024-03-18T00:00:00.000Z",
        end: "2024-03-25T00:00:00.000Z",
      });
      await toggleComparison();
      assertComparisonEnabled(true);
      // Comparison time range didnt change after toggling.
      assertComparisonTimeRange({
        expression: "rill-PP",
        start: "2024-03-18T00:00:00.000Z",
        end: "2024-03-25T00:00:00.000Z",
      });

      // Url is updated with comparison after enabling
      const defaultComparisonUrl = urlSearchWithComparison({
        compare_tr: "rill-PP",
      });
      assertUrlSearch(defaultComparisonUrl);

      await selectTimeRange(/Last 4 weeks/);
      assertComparisonEnabled(true);
      // Comparison time range did change after changing time range.
      assertComparisonTimeRange({
        expression: "rill-PP",
        start: "2024-02-05T00:00:00.000Z",
        end: "2024-03-04T00:00:00.000Z",
      });

      // Url is updated with comparison after enabling
      const last4WeeksComparisonUrl = urlSearchWithComparison({
        tr: "4W as of latest/D+1D",
        compare_tr: "rill-PP",
      });
      assertUrlSearch(last4WeeksComparisonUrl);

      // Only 2 entries are present
      assertUrlSearchHistory(defaultComparisonUrl, last4WeeksComparisonUrl);
    });

    it("Should change comparison range on selection", async () => {
      await variant.render();

      await toggleComparison();
      assertComparisonEnabled(true);
      const defaultComparisonUrl = urlSearchWithComparison({
        compare_tr: "rill-PP",
      });

      await selectComparisonTimeRange("Previous week");
      assertComparisonTimeRange({
        expression: "rill-PW",
        start: "2024-03-18T00:00:00.000Z",
        end: "2024-03-25T00:00:00.000Z",
      });
      assertComparisonEnabled(true);

      const previousWeekComparisonUrl = urlSearchWithComparison({
        compare_tr: "rill-PW",
      });
      assertUrlSearch(previousWeekComparisonUrl);

      await selectTimeRange(/Last 24 hours/);
      // Previous week selection was retained and calculated for 24 hrs instead
      assertComparisonTimeRange({
        expression: "rill-PW",
        start: "2024-03-23T15:00:00.000Z",
        end: "2024-03-24T15:00:00.000Z",
      });

      const last24PreviousWeekComparisonUrl = urlSearchWithComparison({
        tr: "24h as of latest/h+1h",
        compare_tr: "rill-PW",
      });
      assertUrlSearch(last24PreviousWeekComparisonUrl);

      // Only 3 entries are present
      assertUrlSearchHistory(
        defaultComparisonUrl,
        previousWeekComparisonUrl,
        last24PreviousWeekComparisonUrl,
      );
    });
  });
}

export function testTimeGrainSelector(variant: TimeFiltersVariant) {
  const {
    urlSearchWithTimeParams,
    assertTimeRange,
    assertTimeGrain,
    assertUrlSearch,
    assertUrlSearchHistory,
  } = variantAssertions(variant);

  /** Asserts both the time range and the grain the dashboard aggregates it by. */
  async function assertTimeRangeAndGrain(
    timeRange: string,
    grain: V1TimeGrain,
  ) {
    await assertTimeRange({ ...resolvedTimeRange(timeRange), grain });
    assertTimeGrain(grain);
  }

  describe("Time grain selector", () => {
    it("Should select a grain from the ones the time range allows", async () => {
      await variant.render();

      // The url the dashboard loads with fixes the grain, so it is not adaptive.
      await assertTimeRangeAndGrain(
        DEFAULT_TIME_RANGE,
        V1TimeGrain.TIME_GRAIN_DAY,
      );
      await waitForTimeGrainLabel("day", false);

      // 7 days is too many minutes and too few months, so only hour, day and week are offered.
      expect(await getTimeGrainOptions()).toEqual(["hour", "day", "week"]);

      await selectTimeGrain("hour");

      // Changing the grain keeps the time range.
      await assertTimeRangeAndGrain(
        DEFAULT_TIME_RANGE,
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      const hourUrlSearch = urlSearchWithTimeParams({ grain: "hour" });
      assertUrlSearch(hourUrlSearch);
      // Applying the grain should add a single entry to history.
      assertUrlSearchHistory(hourUrlSearch);
    });

    it("Should follow the time range in auto mode", async () => {
      await variant.render();

      // A fixed grain carries over to a range that still allows it.
      await selectTimeGrain("hour");
      await selectTimeRange(/Last 4 weeks/);

      const weeksTimeRange = "4W as of latest/D+1D";
      await assertTimeRangeAndGrain(
        weeksTimeRange,
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      await waitForTimeGrainLabel("hour", false);
      assertUrlSearch(
        urlSearchWithTimeParams({ tr: weeksTimeRange, grain: "hour" }),
      );

      // Switching to auto picks the grain that reads best for the range:
      // 4 weekly points are too few, so 28 daily points win over 672 hourly ones.
      await selectAdaptiveTimeGrain();

      await assertTimeRangeAndGrain(weeksTimeRange, V1TimeGrain.TIME_GRAIN_DAY);
      await waitForTimeGrainLabel("day", true);
      // The grain is derived from the range, so it is left out of the url.
      assertUrlSearch(
        urlSearchWithTimeParams({ tr: weeksTimeRange, grain: undefined }),
      );

      // In auto mode the grain keeps following the range.
      await selectTimeRange(/Last 12 hours/);

      const hoursTimeRange = "12h as of latest/h+1h";
      await assertTimeRangeAndGrain(
        hoursTimeRange,
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      await waitForTimeGrainLabel("hour", true);
      assertUrlSearch(
        urlSearchWithTimeParams({ tr: hoursTimeRange, grain: undefined }),
      );
    });

    it("Should only use the grains the metrics view declares", async () => {
      await variant.render({
        timeGrains: [V1TimeGrain.TIME_GRAIN_HOUR, V1TimeGrain.TIME_GRAIN_WEEK],
      });

      // The url asks for day, which is not declared, so the finest declared grain is used instead.
      await assertTimeRangeAndGrain(
        DEFAULT_TIME_RANGE,
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      expect(await getTimeGrainOptions()).toEqual(["hour", "week"]);

      // Auto would pick day for 7 days, so it settles on the closest declared grain:
      // 168 hourly points are nearer the ideal than a single weekly one.
      await selectAdaptiveTimeGrain();
      await assertTimeRangeAndGrain(
        DEFAULT_TIME_RANGE,
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      await waitForTimeGrainLabel("hour", true);

      // Auto would pick day for 4 weeks, so it settles on week instead.
      await selectTimeRange(/Last 4 weeks/);

      await assertTimeRangeAndGrain(
        "4W as of latest/D+1D",
        V1TimeGrain.TIME_GRAIN_WEEK,
      );
      await waitForTimeGrainLabel("week", true);
      expect(await getTimeGrainOptions()).toEqual(["hour", "week"]);

      // Minute fits 12 hours but is not declared, and a week is longer than the range.
      await selectTimeRange(/Last 12 hours/);

      await assertTimeRangeAndGrain(
        "12h as of latest/h+1h",
        V1TimeGrain.TIME_GRAIN_HOUR,
      );
      await waitForTimeGrainLabel("hour", true);
      expect(await getTimeGrainOptions()).toEqual(["hour"]);
    });

    it("Should select a multiple of a grain the metrics view declares", async () => {
      await variant.render({
        timeGrains: [
          V1TimeGrain.TIME_GRAIN_10_MINUTE,
          V1TimeGrain.TIME_GRAIN_HOUR,
          V1TimeGrain.TIME_GRAIN_DAY,
          V1TimeGrain.TIME_GRAIN_WEEK,
        ],
      });

      await selectTimeRange(/Last 24 hours/);

      // The declared grains that fit 24 hours: 10 minutes is offered in place of minute,
      // and a week is longer than the range.
      const hoursTimeRange = "24h as of latest/h+1h";
      expect(await getTimeGrainOptions()).toEqual([
        "10 minutes",
        "hour",
        "day",
      ]);

      await selectTimeGrain("10 minutes");

      await assertTimeRangeAndGrain(
        hoursTimeRange,
        V1TimeGrain.TIME_GRAIN_10_MINUTE,
      );
      // The multiple rides in the url in its rilltime form.
      assertUrlSearch(
        urlSearchWithTimeParams({ tr: hoursTimeRange, grain: "10m" }),
      );
    });

    it("Should restore a multiple of a grain from the url", async () => {
      await variant.render({
        timeGrains: [
          V1TimeGrain.TIME_GRAIN_10_MINUTE,
          V1TimeGrain.TIME_GRAIN_HOUR,
          V1TimeGrain.TIME_GRAIN_DAY,
          V1TimeGrain.TIME_GRAIN_WEEK,
        ],
        // 10 minutes is too fine for the 7 day default, so the url asks for a range it fits.
        initUrlSearch: urlSearchWithTimeParams({
          tr: "24h as of latest/h+1h",
          grain: "10m",
        }),
        initTimeRangeLabel: /Last 24 hours/,
      });

      await assertTimeRangeAndGrain(
        "24h as of latest/h+1h",
        V1TimeGrain.TIME_GRAIN_10_MINUTE,
      );
      await waitForTimeGrainLabel("10 minutes", false);
    });
  });
}
