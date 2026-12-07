import { readable, type Readable } from "svelte/store";

/**
 * How long a page must have been visible and focused before its access-granting button can be pressed.
 * It is longer than the gap between the two clicks of a double-click.
 */
export const DELIBERATE_ACTION_DELAY_MS = 500;

const INTERACTION_EVENTS = ["pointermove", "pointerdown", "keydown"] as const;

/**
 * Returns a store that is true once the user can deliberately press a button that grants access,
 * such as approving an OAuth client or confirming a device code.
 * That is once the page has been visible and focused for delayMs,
 * and the user has then moved the pointer, pressed it or pressed a key on the page.
 * It turns false again whenever the page is hidden or loses focus.
 *
 * This stops "double-clickjacking": another site asks for a double-click and swaps this page in under the pointer between the two clicks,
 * for example by closing a popup on the first click, so that the second click would press the button before the user could see the page.
 */
export function createDeliberateActionGate(
  delayMs = DELIBERATE_ACTION_DELAY_MS,
): Readable<boolean> {
  return readable(false, (set) => {
    let focused = document.hasFocus();
    // The earliest time a user interaction enables the button; Infinity while the page is hidden or unfocused.
    let readyAt = Infinity;

    const restart = () => {
      set(false);
      readyAt =
        focused && document.visibilityState === "visible"
          ? Date.now() + delayMs
          : Infinity;
    };
    const onFocus = () => {
      focused = true;
      restart();
    };
    const onBlur = () => {
      focused = false;
      restart();
    };
    const onInteraction = () => {
      if (Date.now() >= readyAt) set(true);
    };

    restart();
    window.addEventListener("focus", onFocus);
    window.addEventListener("blur", onBlur);
    document.addEventListener("visibilitychange", restart);
    for (const type of INTERACTION_EVENTS) {
      window.addEventListener(type, onInteraction, true);
    }
    return () => {
      window.removeEventListener("focus", onFocus);
      window.removeEventListener("blur", onBlur);
      document.removeEventListener("visibilitychange", restart);
      for (const type of INTERACTION_EVENTS) {
        window.removeEventListener(type, onInteraction, true);
      }
    };
  });
}
