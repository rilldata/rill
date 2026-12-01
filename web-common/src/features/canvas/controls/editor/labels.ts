import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type { ControlLevelRef } from "../control-edit";

/** The name of a level in the "Applies to" choice, e.g. "Container deep_dive". */
export function controlLevelLabel(level: ControlLevelRef): string {
  switch (level.kind) {
    case "item":
      return m.canvas_control_level_item();
    case "tab":
      return m.canvas_control_level_tab({ name: level.name });
    default:
      return m.canvas_control_level_container({ name: level.name });
  }
}
