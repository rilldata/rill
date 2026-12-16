import { getAdjustedFetchTime, getAdjustedInterval } from "../ranges";
import { V1TimeGrain } from "../../../runtime-client/gen/index.schemas";
import { DateTime, Interval } from "luxon";
import { describe, it, expect } from "vitest";

const getAdjustedFetchTimeTestCases = [
  {
    test: "should return adjusted dates for a complete period",
    start: new Date("2020-01-04T00:00:00.000Z"),
    end: new Date("2020-01-06T00:00:00.000Z"),
    zone: "UTC",
    interval: V1TimeGrain.TIME_GRAIN_DAY,
    expected: {
      start: "2020-01-03T00:00:00.000Z",
      end: "2020-01-07T00:00:00.000Z",
    },
  },
  {
    test: "should return adjusted dates for an incomplete period",
    start: new Date("2020-01-10T00:00:00.000Z"),
    end: new Date("2020-02-08T00:00:00.000Z"),
    zone: "UTC",
    interval: V1TimeGrain.TIME_GRAIN_WEEK,
    expected: {
      start: "2019-12-30T00:00:00.000Z",
      end: "2020-02-10T00:00:00.000Z",
    },
  },
  {
    test: "should return same dates for invalid grain",
    start: new Date("2020-01-12T00:00:00.000Z"),
    end: new Date("2025-02-08T12:00:33.000Z"),
    zone: "UTC",
    interval: "invalid_grain" as V1TimeGrain,
    expected: {
      start: "2020-01-12T00:00:00.000Z",
      end: "2025-02-08T12:00:33.000Z",
    },
  },
  {
    test: "should return same dates for undefined grain",
    start: new Date("2020-01-12T00:00:00.000Z"),
    end: new Date("2025-02-08T12:00:33.000Z"),
    zone: "UTC",
    interval: undefined,
    expected: {
      start: "2020-01-12T00:00:00.000Z",
      end: "2025-02-08T12:00:33.000Z",
    },
  },
];

describe("getAdjustedFetchTime", () => {
  it("should not adjust the start before 0001-01-01", () => {
    expect(
      getAdjustedFetchTime(
        new Date("0001-01-01T00:00:00.000Z"),
        new Date("0001-01-03T00:00:00.000Z"),
        "UTC",
        V1TimeGrain.TIME_GRAIN_DAY,
      ),
    ).toEqual({
      start: "0001-01-01T00:00:00.000Z",
      end: "0001-01-04T00:00:00.000Z",
    });
  });

  getAdjustedFetchTimeTestCases.forEach((testCase) => {
    it(testCase.test, () => {
      const defaultTimeGrain = getAdjustedFetchTime(
        testCase.start,
        testCase.end,
        testCase.zone,
        testCase.interval,
      );
      expect(defaultTimeGrain).toEqual(testCase.expected);
    });
  });
});

describe("getAdjustedInterval", () => {
  function adjust(
    start: string,
    end: string,
    zone: string,
    grain: V1TimeGrain | undefined,
  ) {
    const adjusted = getAdjustedInterval(
      Interval.fromDateTimes(
        DateTime.fromISO(start, { zone }),
        DateTime.fromISO(end, { zone }),
      ),
      grain,
      zone,
    );
    return {
      start: adjusted?.start?.toUTC().toISO(),
      end: adjusted?.end?.toUTC().toISO(),
    };
  }

  // Matches getAdjustedFetchTime wherever the grain is valid.
  getAdjustedFetchTimeTestCases
    .filter(
      ({ interval }) =>
        !!interval && Object.values(V1TimeGrain).includes(interval),
    )
    .forEach((testCase) => {
      it(testCase.test, () => {
        expect(
          adjust(
            testCase.start.toISOString(),
            testCase.end.toISOString(),
            testCase.zone,
            testCase.interval,
          ),
        ).toEqual(testCase.expected);
      });
    });

  it("should return undefined without a grain", () => {
    expect(
      getAdjustedInterval(
        Interval.fromDateTimes(
          DateTime.fromISO("2020-01-01T00:00:00.000Z"),
          DateTime.fromISO("2020-01-02T00:00:00.000Z"),
        ),
        undefined,
        "UTC",
      ),
    ).toBeUndefined();
  });

  it("should pad and floor by the whole bucket for multi-hour grains", () => {
    expect(
      adjust(
        "2020-01-04T07:30:00.000Z",
        "2020-01-04T13:00:00.000Z",
        "UTC",
        V1TimeGrain.TIME_GRAIN_6_HOUR,
      ),
    ).toEqual({
      start: "2020-01-04T00:00:00.000Z",
      end: "2020-01-04T18:00:00.000Z",
    });
  });

  it("should keep multi-hour buckets on the wall clock across DST", () => {
    // DST starts on 2024-03-10 in America/New_York.
    expect(
      adjust(
        "2024-03-10T00:00:00.000-05:00",
        "2024-03-10T12:00:00.000-04:00",
        "America/New_York",
        V1TimeGrain.TIME_GRAIN_6_HOUR,
      ),
    ).toEqual(
      getAdjustedFetchTime(
        new Date("2024-03-10T05:00:00.000Z"),
        new Date("2024-03-10T16:00:00.000Z"),
        "America/New_York",
        V1TimeGrain.TIME_GRAIN_6_HOUR,
      ),
    );
  });

  it("should not adjust the start before 0001-01-01", () => {
    expect(
      adjust(
        "0001-01-01T00:00:00.000Z",
        "0001-01-03T00:00:00.000Z",
        "UTC",
        V1TimeGrain.TIME_GRAIN_DAY,
      ),
    ).toEqual({
      start: "0001-01-01T00:00:00.000Z",
      end: "0001-01-04T00:00:00.000Z",
    });
  });
});
