import ApiIcon from "@rilldata/web-common/components/icons/APIIcon.svelte";
import AlertIcon from "@rilldata/web-common/components/icons/AlertIcon.svelte";
import CanvasIcon from "@rilldata/web-common/components/icons/CanvasIcon.svelte";
import Chart from "@rilldata/web-common/components/icons/Chart.svelte";
import ExploreIcon from "@rilldata/web-common/components/icons/ExploreIcon.svelte";
import ReportIcon from "@rilldata/web-common/components/icons/ReportIcon.svelte";
import TableIcon from "@rilldata/web-common/components/icons/TableIcon.svelte";
import ThemeIcon from "@rilldata/web-common/components/icons/ThemeIcon.svelte";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
import ConnectorIcon from "../../components/icons/ConnectorIcon.svelte";
import MetricsViewIcon from "../../components/icons/MetricsViewIcon.svelte";
import ModelIcon from "@rilldata/web-common/components/icons/ModelIcon.svelte";
import File from "@rilldata/web-common/components/icons/File.svelte";
import SettingsIcon from "@rilldata/web-common/components/icons/SettingsIcon.svelte";
import { isEnvFile } from "@rilldata/web-common/features/entity-management/actions/protected-files.ts";
import { extractFileExtension } from "@rilldata/web-common/features/entity-management/file-path-utils";
import { GraduationCap, Languages, Mail, Sheet } from "lucide-svelte";

export const resourceIconMapping = {
  [ResourceKind.Source]: TableIcon,
  [ResourceKind.Connector]: ConnectorIcon,
  [ResourceKind.Model]: ModelIcon,
  [ResourceKind.MetricsView]: MetricsViewIcon,
  [ResourceKind.Explore]: ExploreIcon,
  [ResourceKind.API]: ApiIcon,
  [ResourceKind.Component]: Chart,
  [ResourceKind.Canvas]: CanvasIcon,
  [ResourceKind.Theme]: ThemeIcon,
  [ResourceKind.Report]: ReportIcon,
  [ResourceKind.Alert]: AlertIcon,
  [ResourceKind.Skill]: GraduationCap,
  [ResourceKind.NotificationTemplate]: Mail,
  [ResourceKind.Translation]: Languages,
};

export const resourceLabelMapping = {
  [ResourceKind.Source]: "Source",
  [ResourceKind.Connector]: "Connector",
  [ResourceKind.Model]: "Model",
  [ResourceKind.MetricsView]: "Metrics View",
  [ResourceKind.Explore]: "Explore",
  [ResourceKind.API]: "API",
  [ResourceKind.Component]: "Component",
  [ResourceKind.Canvas]: "Canvas",
  [ResourceKind.Theme]: "Theme",
  [ResourceKind.Report]: "Report",
  [ResourceKind.Alert]: "Alert",
  [ResourceKind.Skill]: "AI Skill",
  [ResourceKind.NotificationTemplate]: "Notification Template",
  [ResourceKind.Translation]: "Translation",
};

export const resourceShorthandMapping = {
  [ResourceKind.Source]: "source",
  [ResourceKind.Connector]: "connector",
  [ResourceKind.Model]: "model",
  [ResourceKind.MetricsView]: "metrics",
  [ResourceKind.Explore]: "explore",
  [ResourceKind.API]: "API",
  [ResourceKind.Component]: "component",
  [ResourceKind.Canvas]: "canvas",
  [ResourceKind.Theme]: "theme",
  [ResourceKind.Report]: "report",
  [ResourceKind.Alert]: "alert",
  [ResourceKind.Skill]: "skill",
  [ResourceKind.NotificationTemplate]: "notification template",
  [ResourceKind.Translation]: "translation",
};

export function getIconComponent(
  kind: ResourceKind | undefined,
  filePath: string,
) {
  if (kind) {
    return resourceIconMapping[kind];
  }
  if (isEnvFile(filePath) || filePath === "/rill.yaml") {
    return SettingsIcon;
  }
  if (extractFileExtension(filePath) === ".parquet") {
    return Sheet;
  }
  if (isSkillFile(filePath)) {
    return GraduationCap;
  }
  return File;
}

// Skill files are SKILL.md files at `skills/<name>/SKILL.md` or `.agents/skills/<name>/SKILL.md`.
// The path check is a fallback for files that haven't been parsed into a Skill resource yet.
export function isSkillFile(filePath: string) {
  return /^\/(\.agents\/)?skills\/[^/]+\/SKILL\.md$/.test(filePath);
}
