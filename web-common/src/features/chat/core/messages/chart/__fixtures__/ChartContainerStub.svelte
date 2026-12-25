<script lang="ts">
  let { chartType = "" }: { chartType?: string } = $props();
</script>

<div data-testid="mock-chart-container" data-chart-type={chartType}>
  Mock ChartContainer
</div>
