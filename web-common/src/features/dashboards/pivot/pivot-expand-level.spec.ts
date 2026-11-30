import { describe, expect, it } from "vitest";
import { buildExpandKey } from "./pivot-expand-keys";
import { toExpandedOverrides } from "./pivot-expand-level";

describe("toExpandedOverrides", () => {
  const us = buildExpandKey(["country"], ["US"]);
  const usCa = buildExpandKey(["country", "state"], ["US", "CA"]);

  it("stores a toggle only where it differs from the expand level", () => {
    const pivot = { expandLevel: 1, expanded: {} };
    // Closing a row the level opened is stored as a hand toggle.
    const closed = toExpandedOverrides(pivot, { [us]: true }, {});
    expect(closed).toEqual({ [us]: false });

    // Reopening it hands it back to the level.
    expect(
      toExpandedOverrides({ ...pivot, expanded: closed }, {}, { [us]: true }),
    ).toEqual({});

    // Opening a row below the level is stored as a hand toggle.
    expect(
      toExpandedOverrides(pivot, { [us]: true }, { [us]: true, [usCa]: true }),
    ).toEqual({ [usCa]: true });
  });

  it("keeps the other open rows when closing one while every row is open", () => {
    const india = buildExpandKey(["country"], ["IN"]);
    expect(
      toExpandedOverrides(
        { expanded: true },
        { [us]: true, [india]: true },
        { [india]: true },
      ),
    ).toEqual({ [india]: true });
  });
});
