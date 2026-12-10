<script lang="ts" context="module">
  import LoadingSpinner from "@rilldata/web-common/components/icons/LoadingSpinner.svelte";
  import { onMount } from "svelte";
  import Toolbar from "./Toolbar.svelte";
  import ControlBar from "./controls/ControlBar.svelte";
  import { propertyFields } from "./controls/apply-fields";
  import { ControlKind, controlAppliesTo } from "./controls/controls";
  import { controlLevelsForItem } from "./controls/control-edit";
  import AddControlDialog from "./controls/editor/AddControlDialog.svelte";
  import CanvasComponentPngDialog from "./export/CanvasComponentPngDialog.svelte";
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";
  import { hideBorder } from "./layout-util";
  import type { BlockKind } from "./stores/block-edit";
  import { textScaleStyle } from "./text-size";
</script>

<script lang="ts">
  import { get } from "svelte/store";

  // When false (the PDF export render), skip lazy-loading entirely: render
  // immediately and never touch the shared `visible` latch. Data still fetches
  // via the component's `dataEnabled` store (visible || exportMode), so the live
  // dashboard's lazy-load state is left untouched during export.
  export let lazy = true;

  let observer: IntersectionObserver | undefined;

  let mounted = false;

  onMount(() => {
    mounted = true;
    if (!lazy) return;
    observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) {
          component.visible.set(true);
          observer?.unobserve(container);
        }
      },
      {
        root: container.closest(".dashboard-theme-boundary"),
        rootMargin: "120px",
        threshold: 0,
      },
    );
    observer.observe(container);
  });

  export let component: BaseCanvasComponent;

  let prevComponent: BaseCanvasComponent | undefined;
  $: if (mounted && observer && component !== prevComponent) {
    const wasVisible = prevComponent ? get(prevComponent.visible) : false;
    prevComponent = component;
    if (wasVisible) {
      component.visible.set(true);
    } else {
      observer.unobserve(container);
      observer.observe(container);
    }
  }
  export let selected = false;
  export let active = false;
  export let ghost = false;
  export let allowPointerEvents = true;
  export let editable = false;
  export let navigationEnabled: boolean = true;
  export let onMouseDown: (e: MouseEvent) => void = () => {};
  export let onDuplicate: () => void = () => {};
  export let onDelete: () => void = () => {};
  // Optional: wrap the component's row into a new block of the kind (top-level rows only).
  export let onWrapRow: ((kind: BlockKind) => void) | undefined = undefined;

  let open = false;
  let container: HTMLElement;

  // Mounted only while open: the dialog renders the component a second time,
  // which every card on the canvas must not pay for.
  let pngDialogOpen = false;
  let pngSize = { width: 0, height: 0 };

  function openPngDialog() {
    const { width, height } = container.getBoundingClientRect();
    pngSize = { width, height };
    pngDialogOpen = true;
  }

  $: ({ id: componentName, type: renderer, textScale } = component);

  $: allowBorder = !hideBorder.has(renderer);

  // The menu's "Add control" opens the dialog for a filter or time control on this widget, or
  // on its container or tab. Widgets referencing a component file and widgets without a
  // metrics view don't offer it, as in the inspector.
  $: canAddControl =
    editable && renderer !== "component_ref" && !!component.metricsViewName;
  let addingControl = false;

  // The item's own viewer controls show above it; those of its container or tab show there.
  // A field picker knows the fields the widget's YAML sets there, which it shows on its default.
  // One that offers a single field leaves viewers nothing to choose, so it stays hidden.
  $: ({ controls: controlsStore, specStore } = component);
  $: ownControls = $controlsStore
    .filter(
      ({ level, control: { kind, multiple, options = [] } }) =>
        level === "item" &&
        (kind !== ControlKind.Property || multiple || options.length > 1),
    )
    .map((c) =>
      c.control.kind === ControlKind.Property
        ? {
            ...c,
            shownValues: propertyFields($specStore, c.control.target ?? ""),
          }
        : c,
    );

  // While a viewer points at a control of a container or tab, the widgets it changes light up.
  $: ({
    controls: { hovered: hoveredControl },
    _metricsViews,
  } = component.parent);
  $: controlHighlight =
    $hoveredControl !== null &&
    $controlsStore.some(
      (c) =>
        c.urlKey === $hoveredControl &&
        controlAppliesTo(
          c.control,
          $_metricsViews[component.metricsViewName]?.state?.validSpec,
        ),
    );
</script>

<article
  bind:this={container}
  role="presentation"
  id={componentName}
  class:selected
  class:control-highlight={controlHighlight}
  class:active
  class:editable
  class:opacity-20={ghost}
  style:pointer-events={!allowPointerEvents ? "none" : "auto"}
  style:--text-scale={textScaleStyle($textScale)}
  class:outline={allowBorder || open}
  class:shadow-sm={allowBorder || open}
  class="group component-card size-full flex flex-col cursor-pointer z-10 p-0 relative outline-[1px] outline-border bg-surface-card overflow-hidden rounded-sm"
>
  <Toolbar
    {component}
    {onDelete}
    {onDuplicate}
    {onWrapRow}
    onAddControl={canAddControl ? () => (addingControl = true) : undefined}
    onDownloadPng={openPngDialog}
    {editable}
    bind:dropdownOpen={open}
    {navigationEnabled}
  />

  <div
    role="presentation"
    class="size-full grow flex flex-col"
    onmousedown={onMouseDown}
  >
    {#if component}
      {#if ownControls.length}
        <div class="px-4 pt-2">
          <ControlBar
            controls={ownControls}
            canvasEntity={component.parent}
            metricsViewName={component.metricsViewName}
            timeFilters={component.localTimeFilterManager}
          />
        </div>
      {/if}
      <svelte:component this={component.component} {component} {editable} />
    {:else}
      <div class="size-full grid place-content-center">
        <LoadingSpinner size="36px" />
      </div>
    {/if}
  </div>
</article>

{#if addingControl}
  <AddControlDialog
    canvas={component.parent}
    levels={controlLevelsForItem(
      get(component.parent.parsedContent),
      component.pathInYAML.slice(0, -1),
    )}
    metricsViewName={component.metricsViewName}
    onClose={() => (addingControl = false)}
  />
{/if}

{#if pngDialogOpen}
  <CanvasComponentPngDialog
    bind:open={pngDialogOpen}
    {component}
    width={pngSize.width}
    height={pngSize.height}
  />
{/if}

<style lang="postcss">
  .component-card.editable:hover {
    @apply shadow-md outline;
  }

  .component-card:has(:global(.component-error)) {
    @apply outline-destructive;
  }

  .control-highlight {
    @apply outline-primary-300 outline-[1.5px] bg-primary-50/30;

    outline-style: solid !important;
  }

  .selected {
    @apply shadow-md outline-primary-400 outline-[1.5px];

    outline-style: solid !important;
  }

  .active {
    @apply shadow-md outline-primary-400 outline-[1.5px];

    outline-style: solid !important;
  }
</style>
