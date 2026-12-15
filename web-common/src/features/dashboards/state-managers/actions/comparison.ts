import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import type { DashboardMutables } from "./types";

// The time comparison is written to the url from the time filter manager, so it is turned off through it.
export const createComparisonActions = (
  timeFilterManager: TimeFilterManager,
) => ({
  /**
   * Sets the comparison dimension for the dashboard.
   */
  toggleComparisonDimension: (
    { dashboard }: DashboardMutables,
    dimensionName: string,
  ) => {
    // Temporary until we make these not mutually exclusive
    timeFilterManager.setShowComparison(false);
    const isCurrentDimension =
      dashboard.selectedComparisonDimension === dimensionName;

    if (!isCurrentDimension) {
      dashboard.selectedComparisonDimension = dimensionName;
    } else {
      dashboard.selectedComparisonDimension = undefined;
    }
  },
});
