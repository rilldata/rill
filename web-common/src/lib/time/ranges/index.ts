/**
 * Utility functinos around handling time ranges.
 *
 * FIXME:
 * - there's some legacy stuff that needs to get deprecated out of this.
 * - we need tests for this.
 */
import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import { getSmallestTimeGrain } from "@rilldata/web-common/lib/time/ranges/iso-ranges";
import { clampToTimestampBounds } from "@rilldata/web-common/lib/time/timestamp-bounds";
import {
  addZoneOffset,
  removeLocalTimezoneOffset,
} from "@rilldata/web-common/lib/time/timezone";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client/gen/index.schemas";
import { DEFAULT_TIME_RANGES, TIME_GRAIN } from "../config";
import {
  durationToMillis,
  getAllowedTimeGrains,
  isGrainBigger,
} from "../grains";
import {
  getDurationMultiple,
  getEndOfPeriod,
  getOffset,
  getStartOfPeriod,
  getTimeWidth,
  relativePointInTimeToAbsolute,
} from "../transforms";
import {
  RangePresetType,
  TimeOffsetType,
  type TimeRange,
  type TimeRangeMeta,
  type TimeRangeOption,
  TimeRangePreset,
} from "../types";
import { DateTime, type DateTimeUnit, Interval } from "luxon";
import { floorToGrain, plusGrain } from "../new-grains";

// Loop through all presets to check if they can be a part of subset of given start and end date
export function getChildTimeRanges(
  start: Date,
  end: Date,
  ranges: Record<string, TimeRangeMeta>,
  minTimeGrain: V1TimeGrain,
  zone: string,
): TimeRangeOption[] {
  const timeRanges: TimeRangeOption[] = [];

  const allowedTimeGrains = getAllowedTimeGrains(start, end);
  const allowedMaxGrain = allowedTimeGrains[allowedTimeGrains.length - 1];
  for (const timePreset in ranges) {
    const timeRange = ranges[timePreset];
    if (timeRange.rangePreset == RangePresetType.ALL_TIME) {
      // End date is exclusive, so we need to add 1 millisecond to it
      const exclusiveEndDate = new Date(end.getTime() + 1);

      // All time is always an option
      timeRanges.push({
        name: timePreset as TimeRangePreset,
        label: timeRange.label,
        start,
        end: exclusiveEndDate,
      });
    } else if (timeRange.start && timeRange.end) {
      const timeRangeDates = relativePointInTimeToAbsolute(
        end,
        timeRange.start,
        timeRange.end,
        zone,
      );

      // check if time range is possible with given minTimeGrain
      const thisRangeAllowedGrains = getAllowedTimeGrains(
        timeRangeDates.startDate,
        timeRangeDates.endDate,
      );

      const hasSomeGrainMatches = thisRangeAllowedGrains.some((grain) => {
        return (
          !isGrainBigger(minTimeGrain, grain.grain) &&
          durationToMillis(grain.duration) <=
            getTimeWidth(timeRangeDates.startDate, timeRangeDates.endDate)
        );
      });

      const isGrainPossible = !isGrainBigger(
        minTimeGrain,
        allowedMaxGrain.grain,
      );

      const isRangeValid =
        isWithinRange(timeRangeDates.startDate, start, end) ||
        isWithinRange(timeRangeDates.endDate, start, end);

      if (isRangeValid && isGrainPossible && hasSomeGrainMatches) {
        timeRanges.push({
          name: timePreset as TimeRangePreset,
          label: timeRange.label,
          start: timeRangeDates.startDate,
          end: timeRangeDates.endDate,
        });
      }
    }
  }

  return timeRanges;
}

// TODO: investigate whether we need this after we've removed the need
// for the config's default_time_Range to be an ISO duration.
export function ISODurationToTimePreset(
  isoDuration: string | undefined,
  defaultToAllTime = true,
): TimeRangePreset | undefined {
  switch (isoDuration) {
    case "PT6H":
      return TimeRangePreset.LAST_SIX_HOURS;
    case "PT24H":
      return TimeRangePreset.LAST_24_HOURS;
    case "P1D":
      return TimeRangePreset.LAST_24_HOURS;
    case "P7D":
      return TimeRangePreset.LAST_7_DAYS;
    case "P14D":
      return TimeRangePreset.LAST_14_DAYS;
    case "P4W":
      return TimeRangePreset.LAST_4_WEEKS;
    case "P2W":
      return TimeRangePreset.LAST_14_DAYS;
    case "inf":
      return TimeRangePreset.ALL_TIME;
    default:
      return defaultToAllTime ? TimeRangePreset.ALL_TIME : undefined;
  }
}

/* Converts a Time Range preset to a TimeRange object */
export function convertTimeRangePreset(
  timeRangePreset: string,
  start: Date,
  end: Date,
  zone: string | undefined,
  minTimeGrain?: DateTimeUnit,
): TimeRange {
  if (timeRangePreset === TimeRangePreset.ALL_TIME) {
    return {
      name: timeRangePreset,
      start,
      end: DateTime.fromJSDate(end)
        .setZone(zone || "UTC")
        .plus({ [minTimeGrain || "millisecond"]: 1 })
        .startOf(minTimeGrain || "millisecond")
        .toJSDate(),
    };
  }
  const timeRange = DEFAULT_TIME_RANGES[timeRangePreset];
  const timeRangeDates = relativePointInTimeToAbsolute(
    end,
    timeRange.start,
    timeRange.end,
    zone,
  );

  return {
    name: timeRangePreset,
    start: timeRangeDates.startDate,
    end: timeRangeDates.endDate,
  };
}

/**
 * Return start and end date such that the results include
 * extra data points for extrapolating the chart on both ends
 */
export function getAdjustedFetchTime(
  startTime: Date,
  endTime: Date,
  zone: string | undefined,
  interval: V1TimeGrain | undefined,
) {
  if (!startTime || !endTime || !interval)
    return { start: startTime?.toISOString(), end: endTime?.toISOString() };

  // Should only fail if somehow the Luxon unit is invalid
  try {
    // The window grows by one grain on each side. Keep it within the bounds of a protobuf timestamp,
    // which a range starting at a placeholder date such as 0001-01-01 would otherwise cross.
    const start = clampToTimestampBounds(
      floorToGrain(
        plusGrain(
          DateTime.fromJSDate(startTime, { zone: zone || "UTC" }),
          interval,
          -1,
        ),
        interval,
      ),
    );

    const end = clampToTimestampBounds(
      floorToGrain(
        plusGrain(
          DateTime.fromJSDate(endTime, { zone: zone || "UTC" }),
          interval,
          1,
        ),
        interval,
      ),
    );

    return {
      start: start.toUTC().toISO(),
      end: end.toUTC().toISO(),
    };
  } catch {
    return { start: startTime?.toISOString(), end: endTime?.toISOString() };
  }
}

/**
 * Return Interval such that the results include extra data points for extrapolating the chart on both ends.
 * Variant of {@link getAdjustedFetchTime} that takes and returns luxon Interval
 */
export function getAdjustedInterval(
  interval: Interval,
  grain: V1TimeGrain | undefined,
  zone: string,
): Interval | undefined {
  if (!interval?.isValid || !interval.start || !interval.end || !grain) {
    return undefined;
  }

  // Should only fail if somehow the Luxon unit is invalid
  try {
    // The window grows by one grain on each side. Keep it within the bounds of a protobuf timestamp,
    // which a range starting at a placeholder date such as 0001-01-01 would otherwise cross.
    const start = clampToTimestampBounds(
      floorToGrain(plusGrain(interval.start.setZone(zone), grain, -1), grain),
    );
    const end = clampToTimestampBounds(
      floorToGrain(plusGrain(interval.end.setZone(zone), grain, 1), grain),
    );

    return Interval.fromDateTimes(start, end);
  } catch {
    return undefined;
  }
}

/**
 * Return start and end date to be used as extents of the
 * time series charts
 */
export function getAdjustedChartTime(
  start: Date | undefined,
  end: Date | undefined,
  zone: string,
  interval: V1TimeGrain | undefined,
  timePreset: string | undefined,
  defaultTimeRange: string | undefined,
  chartType: TDDChart,
) {
  if (
    !start ||
    !end ||
    !interval ||
    interval === V1TimeGrain.TIME_GRAIN_UNSPECIFIED ||
    interval === V1TimeGrain.TIME_GRAIN_MILLISECOND ||
    interval === V1TimeGrain.TIME_GRAIN_SECOND
  )
    return {
      start,
      end,
    };

  const grainDuration = TIME_GRAIN[interval].duration;
  const offsetDuration = getDurationMultiple(grainDuration, 0.45);

  let adjustedStart = new Date(start);
  let adjustedEnd = new Date(end);

  if (timePreset === TimeRangePreset.ALL_TIME) {
    // No offset has been applied to All time range so far
    // Adjust end according to the interval
    adjustedStart = getStartOfPeriod(adjustedStart, grainDuration, zone);
    adjustedStart = getOffset(
      adjustedStart,
      offsetDuration,
      TimeOffsetType.ADD,
    );
    adjustedEnd = getEndOfPeriod(adjustedEnd, grainDuration, zone);
  } else if (timePreset && timePreset === TimeRangePreset.DEFAULT) {
    // For default presets the iso range can be mixed. There the offset added will be the smallest unit in the range.
    // But for the graph we need the offset based on selected grain.
    const smallestTimeGrain = getSmallestTimeGrain(defaultTimeRange);
    // Only add this if the selected grain is greater than the smallest unit in the iso range
    if (smallestTimeGrain && isGrainBigger(interval, smallestTimeGrain)) {
      adjustedEnd = getEndOfPeriod(adjustedEnd, grainDuration, zone);
    }
  } else {
    // Make sure end is always at the end of the period
    adjustedEnd = getEndOfPeriod(
      new Date(adjustedEnd.getTime() - 1),
      grainDuration,
      zone,
    );
  }

  if (
    chartType === TDDChart.GROUPED_BAR ||
    chartType === TDDChart.STACKED_BAR
  ) {
    adjustedStart = getOffset(
      adjustedStart,
      offsetDuration,
      TimeOffsetType.SUBTRACT,
    );
  }

  /**
   * We need to remove the offset from the end to remove whitespace
   */
  adjustedEnd = getOffset(adjustedEnd, offsetDuration, TimeOffsetType.SUBTRACT);

  return {
    /**
     * Values in the charts are displayed in the local time zone.
     * To get the correct values, we need to remove the local time zone offset
     * and add the offset of the selected time zone.
     */
    start: addZoneOffset(removeLocalTimezoneOffset(adjustedStart), zone),
    end: addZoneOffset(removeLocalTimezoneOffset(adjustedEnd), zone),
  };
}

function isWithinRange(time: Date, start: Date, end: Date) {
  return time.getTime() >= start.getTime() && time.getTime() <= end.getTime();
}
