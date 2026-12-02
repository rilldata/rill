import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type {
  V1NotificationTemplateSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";

/** The kind of notification a template is picked for. */
export type NotifiedKind = "report" | "alert";

export type TemplateOption = {
  /** Name of the template; empty for Rill's standard design. */
  value: string;
  label: string;
  description?: string;
};

export type TemplateChoice = {
  options: TemplateOption[];
  /** Name of the template that rill.yaml sets as the default for the kind, or empty if there's none. */
  defaultTemplate: string;
  /** True when there's nothing to choose, such as a project with a single template that is also its default. */
  readOnly: boolean;
};

/**
 * Lists the templates a report or alert can use, the way the report and alert dialogs offer them.
 * Templates without a valid version or whose `applies_to` excludes the kind are left out.
 * The project's default comes first, and Rill's standard design is offered only when there's no default.
 * The current value stays an option even if its template no longer applies, so editing doesn't drop it without notice.
 * An empty current value means the project default when there is one, so it isn't an option then.
 * In an embed, the standard design is described without naming Rill.
 */
export function templateChoice(
  templates: V1Resource[],
  kind: NotifiedKind,
  current = "",
  embedded = false,
): TemplateChoice {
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
        value: t.name,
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
        Number(b.value === defaultTemplate) -
          Number(a.value === defaultTemplate) || a.label.localeCompare(b.label),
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
  if (current && !options.some((o) => o.value === current)) {
    options.push({
      value: current,
      label: current,
      description: m.notification_template_option_missing(),
    });
  }

  return { options, defaultTemplate, readOnly: options.length === 1 };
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
