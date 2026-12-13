import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type {
  V1NotificationTemplateSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";

/** The kind of notification a template is picked for. */
export type NotifiedKind = "report" | "alert";

export type TemplateOption = {
  /** Name of the template; empty for the project's default, or Rill's standard design when there's no default. */
  value: string;
  label: string;
  description?: string;
};

export type TemplateValidOptions = {
  options: TemplateOption[];
  /** Name of the template that rill.yaml sets as the default for the kind, or empty if there's none. */
  defaultTemplate: string;
  /** True when there's nothing to choose, such as a project with a single template that is also its default. */
  readOnly: boolean;
};

/**
 * Lists the templates a report or alert can use, the way the report and alert dialogs offer them.
 * Templates without a valid version or whose `applies_to` excludes the kind are left out.
 * The project's default comes first, as an empty value, so reports and alerts that pick it follow rill.yaml when the default changes.
 * Rill's standard design is offered, also as an empty value, only when there's no default.
 * The current value stays an option even if its template no longer applies, so editing doesn't drop it without notice.
 * In an embed, the standard design is described without naming Rill.
 */
export function makeTemplateValidOptions(
  templates: V1Resource[],
  kind: NotifiedKind,
  current = "",
  embedded = false,
): TemplateValidOptions {
  const applicable = templates
    .map((r) => ({
      name: r.meta?.name?.name ?? "",
      spec: r.notificationTemplate?.state?.validSpec,
    }))
    .filter(
      (t): t is { name: string; spec: V1NotificationTemplateSpec } =>
        !!t.name && !!t.spec && appliesTo(t.spec, kind),
    );
  const defaultTemplate =
    applicable.find((t) => isDefaultFor(t.spec, kind))?.name ?? "";

  const options: TemplateOption[] = applicable
    .map((t) => {
      const label = t.spec.displayName || t.name;
      return {
        value: t.name === defaultTemplate ? "" : t.name,
        label:
          t.name === defaultTemplate
            ? m.notification_template_option_project_default({ name: label })
            : label,
        description:
          [t.spec.description, t.spec.sender?.fromName]
            .filter(Boolean)
            .join(" · ") || undefined,
      };
    })
    .sort(
      (a, b) =>
        Number(b.value === "") - Number(a.value === "") ||
        a.label.localeCompare(b.label),
    );
  if (!defaultTemplate) {
    options.unshift({
      value: "",
      label: m.notification_template_option_standard(),
      description: embedded
        ? undefined
        : m.notification_template_option_standard_description(),
    });
  }
  if (
    current &&
    current !== defaultTemplate &&
    !options.some((o) => o.value === current)
  ) {
    options.push({
      value: current,
      label: current,
      description: m.notification_template_option_missing(),
    });
  }

  return { options, defaultTemplate, readOnly: options.length === 1 };
}

/**
 * Returns the template a report or alert saves for the template field's value: empty for the project's default.
 * A report's or alert's spec names the default when it inherits it from rill.yaml,
 * and saving that name would keep it on that template when rill.yaml changes its default.
 */
export function templateToSave(
  templates: V1Resource[],
  kind: NotifiedKind,
  value: string,
): string {
  const isDefault = templates.some((r) => {
    const spec = r.notificationTemplate?.spec;
    return r.meta?.name?.name === value && !!spec && isDefaultFor(spec, kind);
  });
  return isDefault ? "" : value;
}

/** Returns true if the project has a template the kind can use, which is when the dialogs show the template field. */
export function hasTemplatesFor(
  templates: V1Resource[],
  kind: NotifiedKind,
): boolean {
  return templates.some((r) => {
    const spec = r.notificationTemplate?.state?.validSpec;
    return !!spec && appliesTo(spec, kind);
  });
}

/** Returns true if a template can be used for the kind. */
export function appliesTo(
  spec: V1NotificationTemplateSpec,
  kind: NotifiedKind,
): boolean {
  return kind === "report" ? !!spec.appliesToReports : !!spec.appliesToAlerts;
}

/** Returns true if rill.yaml sets the template as the default for the kind. */
export function isDefaultFor(
  spec: V1NotificationTemplateSpec,
  kind: NotifiedKind,
): boolean {
  return kind === "report" ? !!spec.defaultForReports : !!spec.defaultForAlerts;
}
