import { isAlias, isMap, isNode, isScalar, parseDocument } from "yaml";
import { runtimeServicePutFileAndWaitForReconciliation } from "@rilldata/web-common/features/entity-management/actions/actions.ts";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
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

  // An environment's `reports` or `alerts` replaces the whole block in that environment,
  // so an edit at the root wouldn't apply there.
  const overridePaths = [["dev"], ["prod"], ["env", "dev"], ["env", "prod"]];
  const overrides = doc.get("environment_overrides");
  if (isMap(overrides)) {
    for (const { key: env } of overrides.items) {
      overridePaths.push([
        "environment_overrides",
        String(isScalar(env) ? env.value : env),
      ]);
    }
  }
  const environments = overridePaths
    .filter((path) => doc.hasIn([...path, key]))
    .map((path) => path[path.length - 1]);
  if (environments.length > 0) {
    throw new Error(
      m.notification_template_default_overridden({
        block: key,
        environments: [...new Set(environments)].join(", "),
      }),
    );
  }

  // A node with an anchor or behind an alias is shared with other keys, which an edit would change or drop.
  const path: string[] = [];
  for (const segment of [key, "notify", "template"]) {
    path.push(segment);
    const node = doc.getIn(path, true);
    if (isAlias(node) || (isNode(node) && node.anchor)) {
      throw new Error(
        m.notification_template_default_shared({ path: path.join(".") }),
      );
    }
  }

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
  // The project's file can also be named rill.yml.
  let path = "rill.yaml";
  const file = await runtimeServiceGetFile(client, { path }).catch(
    (error: unknown) => {
      path = "rill.yml";
      return runtimeServiceGetFile(client, { path }).catch(() => {
        throw error;
      });
    },
  );
  await runtimeServicePutFileAndWaitForReconciliation(client, {
    path,
    blob: setProjectDefault(file.blob ?? "", kind, template),
  });
}
