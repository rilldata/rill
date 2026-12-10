<script lang="ts">
  import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants";
  import DimensionFilter from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilter.svelte";
  import { DimensionFilterManager } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterManager.svelte.ts";
  import type { DimensionSearchContext } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/queries.svelte.ts";
  import type { FilterEvents } from "@rilldata/web-common/features/dashboards/filters/filter-events";
  import {
    createAndExpression,
    createInExpression,
  } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
  import { EventEmitter } from "@rilldata/web-common/lib/event-emitter";
  import type { V1Expression } from "@rilldata/web-common/runtime-client";
  import { untrack } from "svelte";
  import { withDimensionType } from "./apply-filters";
  import type { AppliedControl, ControlFilter } from "./controls";

  // A filter control, shown as the filter bar's chip: the same value search, exclude and match
  // modes. The chip stages its edits on a filter manager; the control's URL value stays the
  // source of truth, so the manager is rebuilt from it on every change, as the filter bar's are.
  let {
    control,
    label,
    metricsViewNames,
    otherFilters,
    dimensionType,
    timeStart,
    timeEnd,
    onChange,
  }: {
    control: AppliedControl;
    label: string;
    // The metrics views to read the dimension's values from.
    metricsViewNames: string[];
    // The filter bar's filters on the other dimensions of a metrics view, which narrow the values.
    otherFilters: (metricsViewName: string) => V1Expression | undefined;
    // The type code of the dimension in a metrics view, which the control's `options` take.
    dimensionType: (metricsViewName: string) => string | undefined;
    timeStart?: string;
    timeEnd?: string;
    // Undefined when the viewer cleared the filter.
    onChange: (filter: ControlFilter | undefined) => void;
  } = $props();

  let dimension = $derived(control.control.target ?? "");
  let multiple = $derived(!!control.control.multiple);
  let options = $derived(control.control.options ?? []);

  const events = new EventEmitter<FilterEvents>();
  // Rebuilt only when what the control is set to changes: the canvas hands out a new control
  // object whenever its spec is fetched again, and a new manager would drop what the viewer
  // has staged in the open chip.
  let filterKey = $derived(JSON.stringify(control.filter ?? null));
  let manager = $derived.by(() => {
    void filterKey;
    const filter = untrack(() => control.filter);
    return new DimensionFilterManager(
      dimension,
      label,
      filter?.expr,
      filter?.inList,
      false,
      events,
      // A control that holds one value behaves like a single-select filter.
      { isSingleSelectFilter: () => !multiple },
    );
  });
  events.on("filter-changed", () => {
    const { expr, mode } = manager;
    onChange(
      expr ? { expr, inList: mode === DimensionFilterMode.InList } : undefined,
    );
  });

  // The values on offer: the dimension's values within the filter bar's other filters, and
  // within the control's `options` if it has any.
  let search: DimensionSearchContext = $derived({
    metricsViewsProvider: {
      dimensionSpecs: {
        [dimension]: Object.fromEntries(
          metricsViewNames.map((name) => [name, {}]),
        ),
      },
    },
    getOtherDimensionsFilter: (_, metricsViewName) => {
      const filters = [
        otherFilters(metricsViewName),
        options.length
          ? withDimensionType(
              createInExpression(dimension, options),
              dimensionType(metricsViewName),
            )
          : undefined,
      ].filter((f): f is V1Expression => !!f);
      return filters.length ? createAndExpression(filters) : undefined;
    },
  });

  // A control is neither pinned nor required, and isn't configured from its chip. The chip's
  // remove button clears the filter, so it only shows while there is one.
  const chipConfig = {
    editable: false,
    isPinnedFilter: () => false,
    isRequiredFilter: () => false,
    togglePinnedFilter: () => {},
    toggleRequiredFilter: () => {},
  };
</script>

<DimensionFilter
  manager={search}
  dimensionManager={manager}
  yamlConfigProvider={chipConfig}
  openOnMount={false}
  removable={!!control.filter}
  {timeStart}
  {timeEnd}
  timeControlsReady
/>
