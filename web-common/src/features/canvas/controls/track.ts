import { behaviourEvent } from "@rilldata/web-common/metrics/initMetrics";
import type { BehaviourEventAction } from "@rilldata/web-common/metrics/service/BehaviourEventTypes";

/**
 * Reports a use of a canvas's viewer controls: a viewer changing or resetting them, or an author
 * adding one. Only the control's kind and level are sent, never its fields or values.
 */
export function trackControlUse(
  action: BehaviourEventAction,
  canvasName: string,
  control?: { level: string; control: { kind?: string } },
) {
  behaviourEvent
    ?.fireCanvasControlEvent(
      action,
      canvasName,
      control?.control.kind,
      control?.level,
    )
    ?.catch(console.error);
}
