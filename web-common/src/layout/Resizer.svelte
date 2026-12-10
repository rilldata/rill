<script lang="ts" context="module">
  type Event = MouseEvent & {
    currentTarget: EventTarget & HTMLButtonElement;
  };
</script>

<script lang="ts">
  import { clamp } from "@rilldata/web-common/lib/clamp";

  export let dimension: number;
  export let direction: "NS" | "EW" = "EW";
  export let side: "left" | "right" | "top" | "bottom" =
    direction === "EW" ? "left" : "top";
  export let max = 440;
  export let min = 200;
  export let basis = 200;
  export let resizing = false;
  export let absolute = true;
  export let onMouseDown: ((e: MouseEvent) => void) | null = null;
  export let onUpdate: ((dimension: number) => void) | null = null;
  // Called with the final dimension once the drag ends. `moved` is false when
  // the pointer never moved, so a plain click can be told apart from a resize.
  export let onMouseUp: ((dimension: number, moved: boolean) => void) | null =
    null;
  // Called after a double-click has reset the dimension to `basis`.
  export let onReset: (() => void) | null = null;
  export let disabled = false;
  export let justify: "center" | "start" | "end" = "center";
  export let hang = true;
  // Accessible name. When set, the handle is a keyboard-operable splitter:
  // it gets the separator role with its current, minimum and maximum size,
  // and the arrow keys, Home and End resize it (reported through `onUpdate`).
  export let label: string | undefined = undefined;

  // Pixels that one arrow key press moves the handle.
  const KEYBOARD_STEP = 16;
  // The arrow key that grows the resized element: the one pointing away from it.
  const GROW_KEYS = {
    left: "ArrowLeft",
    right: "ArrowRight",
    top: "ArrowUp",
    bottom: "ArrowDown",
  };
  const SHRINK_KEYS = {
    left: "ArrowRight",
    right: "ArrowLeft",
    top: "ArrowDown",
    bottom: "ArrowUp",
  };

  let start = 0;
  let startingDimension = dimension;
  let hover = false;
  let focused = false;
  let timeout: ReturnType<typeof setTimeout> | null = null;
  // Pending animation frame for the latest mouse move, so the drag end can
  // flush it and report the final dimension.
  let frame: number | null = null;
  let pendingDelta = 0;
  let moved = false;

  function handleMousedown(e: Event) {
    startingDimension = dimension;
    resizing = true;
    moved = false;

    if (direction === "EW") {
      start = e.clientX;
    } else {
      start = e.clientY;
    }

    if (onMouseDown) onMouseDown(e);
    window.addEventListener("mousemove", onMouseMove);
    window.addEventListener("mouseup", handleMouseUp);
  }

  // Reports the new dimension only when it changes, so pushing past a limit reports nothing.
  // The owner may keep a larger dimension than there is room to show: reporting the limit would replace it.
  function resizeTo(target: number) {
    const next = clamp(min, target, max);
    if (next === dimension) return;
    dimension = next;
    if (onUpdate) onUpdate(dimension);
  }

  function applyDelta(delta: number) {
    if (delta !== 0) moved = true;
    resizeTo(startingDimension + delta);
  }

  function onMouseMove(e: MouseEvent) {
    e.preventDefault();
    e.stopPropagation();
    let delta = 0;
    if (direction === "EW") {
      if (side === "left") {
        delta = start - e.clientX;
      } else {
        delta = e.clientX - start;
      }
    } else {
      if (side === "top") {
        delta = start - e.clientY;
      } else {
        delta = e.clientY - start;
      }
    }
    pendingDelta = delta;
    if (frame === null) {
      frame = requestAnimationFrame(() => {
        frame = null;
        applyDelta(pendingDelta);
      });
    }
  }

  function handleMouseUp() {
    // Flush the last move so the final dimension is applied before it is reported.
    if (frame !== null) {
      cancelAnimationFrame(frame);
      frame = null;
      applyDelta(pendingDelta);
    }
    resizing = false;
    hover = false;
    if (onMouseUp) onMouseUp(dimension, moved);
    window.removeEventListener("mousemove", onMouseMove);
    window.removeEventListener("mouseup", handleMouseUp);
  }

  function handleDoubleClick() {
    dimension = basis;
    if (onUpdate) onUpdate(dimension);
    if (onReset) onReset();
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!label) return;

    let target: number;
    if (e.key === GROW_KEYS[side]) {
      target = dimension + KEYBOARD_STEP;
    } else if (e.key === SHRINK_KEYS[side]) {
      target = dimension - KEYBOARD_STEP;
    } else if (e.key === "Home") {
      target = min;
    } else if (e.key === "End") {
      target = max;
    } else {
      return;
    }

    e.preventDefault();
    // The key is used up here: window listeners must not act on it too,
    // like the Explore time chart, which pans the time range on Left and Right.
    e.stopPropagation();
    resizeTo(target);
  }
</script>

<button
  type="button"
  {disabled}
  role={label ? "separator" : undefined}
  aria-label={label}
  aria-orientation={label
    ? direction === "EW"
      ? "vertical"
      : "horizontal"
    : undefined}
  aria-valuenow={label ? Math.round(dimension) : undefined}
  aria-valuemin={label ? min : undefined}
  aria-valuemax={label ? max : undefined}
  title={label}
  class:absolute
  class="{direction} {side} justify-{justify}"
  class:hang
  class:minned={dimension === min}
  class:maxed={dimension === max}
  onmousedown={(e) => {
    e.stopPropagation();
    e.preventDefault();
    handleMousedown(e);
  }}
  ondblclick={(e) => {
    e.stopPropagation();
    handleDoubleClick();
  }}
  onmouseenter={() => {
    if (timeout) clearTimeout(timeout);
    timeout = setTimeout(() => (hover = true), 150);
  }}
  onmouseleave={() => {
    if (timeout) clearTimeout(timeout);
    timeout = null;
    hover = false;
  }}
  onkeydown={handleKeydown}
  onfocus={() => (focused = true)}
  onblur={() => (focused = false)}
>
  {#if hover || resizing || (label && focused)}
    <slot />
  {/if}
</button>

<style lang="postcss">
  button {
    @apply z-50 flex-none;
    @apply pointer-events-auto;
    @apply flex items-center;
  }

  button:disabled {
    @apply cursor-default;
  }

  /* The handle's content is decoration and must not become the mouse target:
     it is removed when a press ends, and the browser drops the click and double-click of a removed target. */
  button > :global(*) {
    @apply pointer-events-none;
  }

  .NS {
    @apply w-full h-2 pr-8;
    @apply cursor-row-resize;
  }

  .EW {
    @apply w-2 h-full;
    @apply cursor-col-resize;
  }

  /* At a limit, the cursor points the one way the handle can still move.
     That depends on the side: a left or bottom handle grows its element the opposite way. */
  .NS.maxed {
    @apply cursor-s-resize;
  }

  .NS.minned {
    @apply cursor-n-resize;
  }

  .NS.bottom.maxed {
    @apply cursor-n-resize;
  }

  .NS.bottom.minned {
    @apply cursor-s-resize;
  }

  .EW.minned {
    @apply cursor-e-resize;
  }

  .EW.maxed {
    @apply cursor-w-resize;
  }

  .EW.left.minned {
    @apply cursor-w-resize;
  }

  .EW.left.maxed {
    @apply cursor-e-resize;
  }

  .left.hang {
    @apply -left-1;
  }

  .right.hang {
    @apply -right-1;
  }

  .top.hang {
    @apply -top-1;
  }

  .bottom.hang {
    @apply -bottom-1;
  }

  .left {
    @apply left-0;
  }

  .right {
    @apply right-0;
  }

  .top {
    @apply top-0;
  }

  .bottom {
    @apply bottom-0;
  }
</style>
