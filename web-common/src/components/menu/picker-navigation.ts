import { clamp } from "@rilldata/web-common/lib/clamp";
import { tick } from "svelte";

export type PickerTarget<Item> = Item & { element: HTMLElement };

export function createPickerNavigation<Item extends object>() {
  const targets = new Map<HTMLElement, PickerTarget<Item>>();

  function register(element: HTMLElement, item: Item) {
    const update = (item: Item) => {
      targets.set(element, { ...item, element });
    };
    update(item);
    return {
      update,
      destroy: () => {
        targets.delete(element);
      },
    };
  }

  return {
    register,
    targets: () => Array.from(targets.values()),
    target: (event: KeyboardEvent) =>
      event.target instanceof HTMLElement
        ? targets.get(event.target)
        : undefined,
  };
}

export function isPickerKey(event: KeyboardEvent) {
  return !(
    event.defaultPrevented ||
    event.ctrlKey ||
    event.metaKey ||
    event.altKey
  );
}

export function consumePickerKey(event: KeyboardEvent) {
  event.preventDefault();
  event.stopPropagation();
}

export function focusPickerTarget(element: HTMLElement | undefined) {
  element?.focus();
  element?.scrollIntoView({ block: "nearest" });
}

export function focusPickerIndex(
  targets: readonly { element: HTMLElement }[],
  index: number,
) {
  focusPickerTarget(targets[clamp(0, index, targets.length - 1)]?.element);
}

export async function activatePickerTarget(element: HTMLElement | undefined) {
  element?.click();
  await tick();
}
