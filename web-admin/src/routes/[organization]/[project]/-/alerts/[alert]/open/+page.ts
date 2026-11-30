import { getOpenExploreName } from "@rilldata/web-admin/features/scheduled-reports/open/open-urls";
import { getCloudRuntimeClient } from "@rilldata/web-admin/lib/runtime-client";
import { getExploreUrlForMetricsSQL } from "@rilldata/web-common/features/explore-mappers/open-metrics-sql";
import { redirect } from "@sveltejs/kit";

export async function load({ parent, url, params }) {
  const { alert, runtime } = await parent();
  const organization = params.organization;
  const project = params.project;
  const alertId = params.alert;
  const executionTime = url.searchParams.get("execution_time");
  const token = url.searchParams.get("token");
  const alertSpec = alert?.alert?.spec ?? {};
  const exploreName = getOpenExploreName(alertSpec);

  // An alert written in metrics SQL opens the explore its compiled query maps to.
  // When it can't be shown faithfully, the alert page is the honest fallback.
  if (alertSpec.resolver === "metrics_sql") {
    let exploreURL: string;
    try {
      exploreURL = await getExploreUrlForMetricsSQL({
        client: getCloudRuntimeClient(runtime),
        sql: alertSpec.resolverProperties?.sql as string,
        exploreName,
        executionTime,
        token,
        organization,
        project,
      });
    } catch (e) {
      console.error("Failed to open the alert's explore:", e);
      exploreURL = `/${organization}/${project}/-/alerts/${alertId}`;
    }
    redirect(307, exploreURL);
  }

  return {
    organization,
    project,
    alertId,
    alertSpec,
    executionTime,
    token,
    exploreName,
  };
}
