import {
  isResourceErrorAlert,
  RESOURCE_ERRORS_OPEN_PATH,
} from "@rilldata/web-admin/features/alerts/resource-errors/utils";
import { getOpenExploreName } from "@rilldata/web-admin/features/scheduled-reports/open/open-urls";
import { redirect } from "@sveltejs/kit";

export async function load({ parent, url, params }) {
  const { alert } = await parent();
  const alertSpec = alert?.alert?.spec ?? {};
  if (isResourceErrorAlert(alertSpec)) {
    throw redirect(
      307,
      `/${params.organization}/${params.project}${RESOURCE_ERRORS_OPEN_PATH}`,
    );
  }

  const token = url.searchParams.get("token");

  // AI alerts open the AI conversation behind the check that fired, as AI reports do.
  // The runtime adds the session ID to the open link, so the link opens the conversation whatever the alert's condition is now.
  // Links without one open the dashboard, or the alert's page if the alert has no query (see AlertOpen).
  // In creator mode the link also carries a magic token, which grants read access to the shared conversation and must be forwarded.
  const sessionId = url.searchParams.get("session_id");
  if (sessionId) {
    const path = `/${params.organization}/${params.project}/-/ai/${sessionId}`;
    const search = token ? new URLSearchParams({ token }).toString() : "";
    redirect(307, search ? `${path}?${search}` : path);
  }

  return {
    organization: params.organization,
    project: params.project,
    alertId: params.alert,
    alertSpec,
    executionTime: url.searchParams.get("execution_time"),
    token,
    exploreName: getOpenExploreName(alertSpec),
  };
}
