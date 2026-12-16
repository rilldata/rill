import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import { turnOffTimeComparison } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import type { DashboardMutables } from "./types";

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
    turnOffTimeComparison(dashboard, timeFilterManager);
    const isCurrentDimension =
      dashboard.selectedComparisonDimension === dimensionName;

    if (!isCurrentDimension) {
      dashboard.selectedComparisonDimension = dimensionName;
    } else {
      dashboard.selectedComparisonDimension = undefined;
    }
  },
});
