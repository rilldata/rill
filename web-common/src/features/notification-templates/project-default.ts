import { isMap, parseDocument } from "yaml";
import { runtimeServicePutFileAndWaitForReconciliation } from "@rilldata/web-common/features/entity-management/actions/actions.ts";
import { runtimeServiceGetFile } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { NotifiedKind } from "./template-options";

/**
 * Returns rill.yaml with the default template of reports or alerts set to `template`,
 * or without that default when `template` is empty.
 * It edits the YAML document, so comments and the other keys stay as they are.
 */
export function setProjectDefault(
  rillYAML: string,
  kind: NotifiedKind,
  template: string,
): string {
  const doc = parseDocument(rillYAML);
  if (doc.errors.length > 0) {
    throw new Error(`rill.yaml has errors: ${doc.errors[0].message}`);
  }

  const key = kind === "report" ? "reports" : "alerts";
  if (template) {
    // A key without a map, such as a bare `reports:`, can't hold the setting.
    for (const path of [[key], [key, "notify"]]) {
      const node = doc.getIn(path, true);
      if (node !== undefined && !isMap(node)) doc.deleteIn(path);
    }
    doc.setIn([key, "notify", "template"], template);
  } else {
    doc.deleteIn([key, "notify", "template"]);
    for (const path of [[key, "notify"], [key]]) {
      const node = doc.getIn(path, true);
      if (isMap(node) && node.items.length === 0) doc.deleteIn(path);
    }
  }
  return doc.toString({ lineWidth: 0, flowCollectionPadding: false });
}

/**
 * Sets or removes the project's default template for reports or alerts in rill.yaml.
 * It returns once the runtime has parsed the new rill.yaml,
 * so callers can stay busy while the change restarts the project's controller.
 */
export async function saveProjectDefault(
  client: RuntimeClient,
  kind: NotifiedKind,
  template: string,
) {
  const file = await runtimeServiceGetFile(client, { path: "rill.yaml" });
  await runtimeServicePutFileAndWaitForReconciliation(client, {
    path: "rill.yaml",
    blob: setProjectDefault(file.blob ?? "", kind, template),
  });
}
