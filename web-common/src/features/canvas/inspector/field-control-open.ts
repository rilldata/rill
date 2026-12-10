// The field control to open as soon as it shows: the one an author just turned on, so the
// fields to offer can be added right away.
let pending: string | undefined;

export function openFieldControlOnMount(componentId: string, target: string) {
  pending = `${componentId}:${target}`;
}

/** Whether the field control of a widget's property opens as it shows; true once per request. */
export function takeFieldControlOpen(
  componentId: string,
  target: string,
): boolean {
  if (pending !== `${componentId}:${target}`) return false;
  pending = undefined;
  return true;
}
