<script lang="ts">
  import type { VirtualizedTableColumns } from "@rilldata/web-common/components/virtualized-table/types";
  import type { TimeRangeString } from "@rilldata/web-common/lib/time/types";
  import {
    createQueryServiceMetricsViewRows,
    type V1Expression,
    type V1MetricsViewRowsResponseDataItem,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { isErrorCode } from "@rilldata/web-common/lib/errors";
  import { writable } from "svelte/store";
  import { useExploreState } from "web-common/src/features/dashboards/stores/dashboard-stores";
  import { PreviewTable } from "../../../components/preview-table";
  import ReconcilingSpinner from "../../entity-management/ReconcilingSpinner.svelte";

  interface Props {
    metricsViewName?: string;
    exploreName: string;
    height: number;
    filters: V1Expression | undefined;
    timeRange: TimeRangeString;
    timeControlsReady: boolean;
  }

  let {
    metricsViewName = "",
    exploreName,
    height,
    filters,
    timeRange,
    timeControlsReady,
  }: Props = $props();

  const client = useRuntimeClient();

  const SAMPLE_SIZE = 10000;
  const FALLBACK_SAMPLE_SIZE = 1000;

  const exploreState = $derived(useExploreState(exploreName));

  let limit = writable(SAMPLE_SIZE);

  const timeDimension = $derived($exploreState?.selectedTimeDimension);

  const tableQuery = $derived(
    createQueryServiceMetricsViewRows(
      client,
      {
        metricsViewName,
        limit: $limit,
        where: filters,
        timeStart: timeRange.start,
        timeEnd: timeRange.end,
        timeDimension,
      },
      {
        query: {
          enabled: timeControlsReady,
        },
      },
    ),
  );

  // If too much date is requested, limit the query to 1000 rows
  $effect(() => {
    if (isErrorCode($tableQuery?.error, 8) && $limit > FALLBACK_SAMPLE_SIZE) {
      // SK: Have to set the limit on the next tick or the tableQuery does not update. Not sure why, seems like a svelte-query issue.
      setTimeout(() => {
        limit.set(FALLBACK_SAMPLE_SIZE);
      });
    }
  });

  // Kept from the last success, so the table does not flash while the next page loads.
  let rows = $state.raw<V1MetricsViewRowsResponseDataItem[]>();
  let tableColumns = $state.raw<VirtualizedTableColumns[]>([]);
  $effect(() => {
    if ($tableQuery.isSuccess) {
      rows = $tableQuery.data.data;
      tableColumns = $tableQuery.data.meta as VirtualizedTableColumns[];
    }
  });
</script>

<div class="overflow-hidden border-t" style:height="{height}px">
  {#if rows}
    <PreviewTable
      {rows}
      columnNames={tableColumns}
      rowHeight={32}
      name={exploreName}
    />
  {:else}
    <ReconcilingSpinner />
  {/if}
</div>
