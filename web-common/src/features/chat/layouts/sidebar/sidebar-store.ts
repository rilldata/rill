import { clamp } from "@rilldata/web-common/lib/clamp";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
import { localStorageStore } from "../../../../lib/store-utils/local-storage";
import { sessionStorageStore } from "../../../../lib/store-utils/session-storage";
import { get, writable, type Writable } from "svelte/store";
import { waitUntil } from "@rilldata/web-common/lib/waitUtils.ts";

// =============================================================================
// SIDEBAR CONSTANTS
// =============================================================================

export const SIDEBAR_DEFAULTS = {
  CHAT_OPEN: false,
  SIDEBAR_WIDTH: 500,
  MIN_SIDEBAR_WIDTH: 240,
  // The share of the available width that the chat can take up.
  MAX_SIDEBAR_WIDTH_RATIO: 0.75,
  // The width that the page beside the chat keeps, however wide the chat gets.
  // A Canvas needs this much: its rows are at least 420px wide, it pads them by 8px on each side,
  // and a vertical scrollbar can take 16px more. It clips whatever doesn't fit.
  MIN_PAGE_WIDTH: 452,
} as const;

/**
 * The widest the chat can be, given the width it shares with the page beside it:
 * three quarters of that width, as long as the page keeps `MIN_PAGE_WIDTH`.
 * Where there isn't room for both minimums, the chat keeps its own,
 * and it never gets wider than the whole width.
 */
export function getMaxSidebarWidth(availableWidth: number): number {
  const max = Math.min(
    Math.floor(availableWidth * SIDEBAR_DEFAULTS.MAX_SIDEBAR_WIDTH_RATIO),
    availableWidth - SIDEBAR_DEFAULTS.MIN_PAGE_WIDTH,
  );
  return Math.min(
    availableWidth,
    Math.max(SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH, max),
  );
}

/** Limits a width to what the chat allows, given the width it shares with the page beside it. */
export function clampSidebarWidth(
  width: number,
  availableWidth: number,
): number {
  return clamp(
    SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH,
    width,
    getMaxSidebarWidth(availableWidth),
  );
}

// =============================================================================
// SIDEBAR STORES
// =============================================================================

// Per-surface open state. Keeping the developer and dashboard panels on
// independent keys means publishing from a Rill Developer tab does not flip
// the chat-open flag in the freshly opened production tab — Chromium clones
// sessionStorage when window.open inherits the opener context.
export const developerChatOpen = sessionStorageStore<boolean>(
  "chat-open-developer",
  SIDEBAR_DEFAULTS.CHAT_OPEN,
);

export const dashboardChatOpen = sessionStorageStore<boolean>(
  "chat-open-dashboard",
  SIDEBAR_DEFAULTS.CHAT_OPEN,
);

export const chatMounted = writable(false);

// The width the user chose. Less room can limit what is shown: see `clampSidebarWidth`.
export const sidebarWidth = localStorageStore<number>(
  "sidebar-width",
  SIDEBAR_DEFAULTS.SIDEBAR_WIDTH,
);

// =============================================================================
// SIDEBAR ACTIONS
// =============================================================================

export type ChatActions = {
  toggleChat(): void;
  openChat(): void;
  closeChat(): void;
  startChat(prompt: string): void;
  updateSidebarWidth(width: number): void;
};

function createChatActions(open: Writable<boolean>): ChatActions {
  return {
    toggleChat() {
      open.update((isOpen) => !isOpen);
    },
    openChat() {
      open.set(true);
    },
    closeChat() {
      open.set(false);
    },
    startChat(prompt: string) {
      open.set(true);
      void waitUntil(() => get(chatMounted)).then(() =>
        eventBus.emit("start-chat", prompt),
      );
    },
    // The resizer has already limited the width to the room the chat has.
    updateSidebarWidth(width: number) {
      sidebarWidth.set(width);
    },
  };
}

export const developerChatActions = createChatActions(developerChatOpen);
export const dashboardChatActions = createChatActions(dashboardChatOpen);
