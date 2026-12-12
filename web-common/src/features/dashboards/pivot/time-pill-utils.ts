import type {
  PivotChipData,
  PivotTimeColumnOrder,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import {
  getLargestGrain,
  getNextSmallerGrain,
  isAvailableTimeGrain,
} from "@rilldata/web-common/lib/time/grains";
import type { AvailableTimeGrain } from "@rilldata/web-common/lib/time/types";
import type { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import { PivotChipType } from "./types";

/**
 * Get the next smaller grain from the closest time pill to the left
 */
export function getNextGrainFromPosition(
  dropPosition: number,
  timeChips: PivotChipData[],
  availableGrains: AvailableTimeGrain[],
): AvailableTimeGrain | undefined {
  // Find time chips to the left of the drop position
  const timeChipsToLeft = timeChips.slice(0, dropPosition).reverse();

  if (timeChipsToLeft.length === 0) {
    return getLargestGrain(availableGrains);
  }

  // Get the closest time chip's grain
  const closestGrain = timeChipsToLeft[0].id as V1TimeGrain;

  // Find the next smaller grain
  if (isAvailableTimeGrain(closestGrain)) {
    return getNextSmallerGrain(closestGrain, availableGrains);
  }

  return getLargestGrain(availableGrains);
}

/**
 * Create a time chip with a specific grain
 */
export function createTimeChipWithGrain(grain: V1TimeGrain): PivotChipData {
  const grainConfig = TIME_GRAIN[grain];
  return {
    id: grain,
    title: grainConfig?.label || grain,
    type: PivotChipType.Time,
  };
}

/**
 * A time chip in the given order. The default order is left off the chip,
 * so chips read back from a url, which omits it, compare equal.
 */
export function withTimeOrder(
  chip: PivotChipData,
  order: PivotTimeColumnOrder | undefined,
): PivotChipData {
  const next = { ...chip };
  delete next.timeOrder;
  if (order === "desc") next.timeOrder = order;
  return next;
}

export function isNewTimeChip(pivotChip: PivotChipData) {
  if (pivotChip.type !== PivotChipType.Time) return false;
  const allGrains = Object.keys(TIME_GRAIN);
  return !allGrains.includes(pivotChip.id);
}

/**
 * Resolves the sidebar's time chip into a chip for a specific grain when it
 * is dropped into a zone. Returns undefined when no grain is available:
 * the placeholder chip must never reach the pivot state, since its id is not
 * a grain and the query it produces fails.
 */
export function handleTimeChipDrop(
  dropPosition: number,
  existingTimeChips: PivotChipData[],
  availableGrains: AvailableTimeGrain[],
): PivotChipData | undefined {
  let selectedGrain: V1TimeGrain | undefined;

  if (existingTimeChips.length === 0) {
    // No time chips in the drop zone, use the largest available grain
    selectedGrain = getLargestGrain(availableGrains);
  } else {
    // Get the appropriate grain based on position relative to existing time chips
    selectedGrain = getNextGrainFromPosition(
      dropPosition,
      existingTimeChips,
      availableGrains,
    );
  }

  if (!selectedGrain) return undefined;
  return createTimeChipWithGrain(selectedGrain);
}

/**
 * Resolves the sidebar's time chip into a chip for the largest available
 * grain when it is clicked. Returns undefined when no grain is available.
 */
export function handleTimeChipClick(
  availableGrains: AvailableTimeGrain[],
): PivotChipData | undefined {
  const selectedGrain = getLargestGrain(availableGrains);
  if (!selectedGrain) return undefined;
  return createTimeChipWithGrain(selectedGrain);
}

/**
 * Update a time chip with a new grain
 */
export function updateTimeChipGrain(
  items: PivotChipData[],
  targetChip: PivotChipData,
  newGrain: V1TimeGrain,
): PivotChipData[] {
  return items.map((chip) =>
    chip.id === targetChip.id
      ? withTimeOrder(createTimeChipWithGrain(newGrain), chip.timeOrder)
      : chip,
  );
}
