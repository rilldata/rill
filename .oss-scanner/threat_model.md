# Threat model for Rill

Rill is a business intelligence tool. Users write a Rill project (YAML and SQL files) that defines connectors, models,
metrics views, dashboards, alerts and reports. Rill then serves interactive dashboards and APIs over that data. The
same Go codebase ships in two forms:

- **Rill Developer**: the `rill` CLI, which runs a runtime and the web UI on `localhost` for a single local user.
- **Rill Cloud**: a hosted, multi-tenant service. The admin service (`admin/`) is the control plane. It handles users,
  organizations, projects, permissions, tokens, billing and integrations. Runtimes (`runtime/`) are the data plane. One
  runtime process serves many projects ("instances"), which can belong to different organizations.

Most of our security concern is Rill Cloud, where users, organizations and projects must stay isolated from one another.

## Where untrusted input enters

- **Admin API** (`admin/server/`, gRPC and REST via grpc-gateway, served at `api.rilldata.com`): any internet user can
  reach it. Credentials are user sessions (cookies), user access tokens, service tokens, magic tokens (public URLs),
  device-code and OAuth flows (`admin/server/auth/`), including the OAuth server we run for MCP clients.
- **Runtime API** (`runtime/server/`): callers present a JWT minted by the admin service (`admin/server/runtime_jwt.go`,
  verified in `runtime/server/auth/`). The JWT carries per-instance permissions, user attributes and extra security
  rules. Query parameters such as dimension and measure names, filters, `where` expressions, sorts, time ranges and
  search strings are attacker-controlled. They become SQL in `runtime/metricsview/`, `runtime/queries/` and
  `runtime/resolvers/`.
- **Embedded dashboards and iframes** (`admin/server/deployment.go` and the iframe endpoints): third-party sites
  embed dashboards with tokens that are scoped to specific resources and user attributes.
- **Project files** (`runtime/parser/`, `runtime/reconcilers/`): in Rill Cloud they come from a GitHub repo or an
  upload, written by an organization member with edit rights. Project authors are trusted with their own project's
  data. They are **not** trusted to escape their instance: reading the runtime host's files, environment or
  credentials, reaching other instances' data, or reaching internal networks (SSRF through connector URLs; see
  `runtime/pkg/safehttp/`). DuckDB runs with host access disabled in Cloud (`allow_host_access`), and that sandbox is a
  security boundary.
- **Webhooks and integrations**: GitHub webhooks and the GitHub App (`admin/github.go`), Slack, connector OAuth
  (`admin/server/connector_oauth.go`) and billing webhooks.
- **AI features and the MCP server** (`runtime/ai/`, `admin/server/mcp.go`, `admin/server/ai.go`): prompts and tool
  calls come from users, and data or file contents can carry prompt injection. A tool call must never get past the
  caller's permissions or security policies.
- **Web frontends** (`web-common/`, `web-admin/`, `web-local/`, `web-mcp-app/`, SvelteKit): they render
  project-authored content (markdown, canvas components, themes, formatting, explanations) and data values to other
  users. Stored XSS that runs in another viewer's session is in scope.
- **Rill Developer on localhost** (`cli/`, `runtime/server/` in local mode): the local user is trusted. A malicious
  website the user visits is not: CSRF, DNS rebinding and cross-origin requests to the local server are in scope.

## Components that matter most / least

Most important:

1. Authorization and tenant isolation in the admin service: org and project RBAC (`admin/permissions.go`,
   `admin/server/*` handlers), usergroups, roles, invites, token issuance and revocation (`admin/pkg/authtoken/`,
   `admin/auth_token.go`), magic tokens, and the runtime JWTs the admin service mints.
2. Runtime authorization: JWT validation (`runtime/server/auth/`), instance permission checks in every handler, and
   metrics-view security policies (`runtime/security.go`: row filters, field access, `access` rules). A user who reads
   rows or fields a policy hides from them is a data breach.
3. SQL construction from API input in `runtime/metricsview/`, `runtime/queries/`, `runtime/resolvers/` and the
   dialects in `runtime/drivers/` (DuckDB, ClickHouse, Druid, Pinot, Postgres, MySQL, Snowflake, BigQuery, ...),
   including escaping in `runtime/pkg/sqlstring/` and templating in `runtime/parser/` and the resolvers.
4. The DuckDB and file-system sandbox for project code in hosted mode (`runtime/drivers/duckdb/`,
   `runtime/drivers/file/`, `runtime/storage/`, `runtime/pkg/archive/`: path traversal and archive extraction).
5. Secrets handling: connector credentials, project variables and OAuth tokens must not reach users without
   permission to see them, or show up in logs, errors or API responses.

Less important but in scope: alerts and reports (email and Slack notifier output), exports (`runtime/pkg/exportutil/`),
the CLI's own login and token storage, and the frontends.

Out of scope: `docs/`, `scripts/`, `web-integration/` and other test-only code (`testruntime/`, `testadmin/`,
`*_test.go`), generated code in `proto/gen/`, the sample projects in `ch/`, `cli/cmd/devtool/` (developer-only
tooling), and vulnerabilities in third-party dependencies or databases (DuckDB, ClickHouse, ...) themselves, unless
Rill's use of them adds the bug.

## How to exercise it

- The `rill` binary is installed at `/usr/local/bin/rill`. `rill start <dir>` runs Rill Developer against a project
  directory, and `rill runtime start` runs a standalone runtime server. `rill init` creates a project from a template.
- Unit and integration tests: `go test -short ./runtime/...` and `go test -short ./admin/...`. Many admin and some
  runtime tests use testcontainers (Postgres, ClickHouse, Druid) and need Docker, which the scanner does not have.
  They fail or skip there. Tests built on `runtime/testruntime` and in-memory DuckDB work offline. They are the best
  starting point for reproducers (see `runtime/testruntime/testdata/` for sample projects).
- The DuckDB extensions are preinstalled, so DuckDB-backed tests work offline.
- Frontend unit tests: `npm run test -w web-common` (Vitest). Dependencies are installed.

## How you rate severity

- **Critical**: unauthenticated or cross-organization access in Rill Cloud, such as reading or changing another
  organization's projects, data, tokens or credentials. Also remote code execution on a runtime or admin host, and
  escaping the hosted DuckDB sandbox to read host files, the environment, or another instance's data.
- **High**: authenticated privilege escalation within an organization (for example viewer to admin), bypassing a
  metrics-view security policy (row filters, hidden fields, access rules), SQL injection through API parameters that
  reads data outside the caller's policy, SSRF to internal networks from Cloud, leaking connector credentials or
  secrets, stored XSS that runs in another user's Rill Cloud session, and auth token theft or forgery.
- **Medium**: issues that need significant user interaction or an unusual configuration. Includes CSRF or DNS
  rebinding against Rill Developer on localhost, open redirects in auth flows that do not leak a token, information
  disclosure of metadata such as resource names and schemas to users with some project access, and denial of service
  that one tenant can cause to a shared runtime or the admin service.
- **Low**: denial of service of Rill Developer by its own local user or project, verbose errors without secrets, and
  hardening issues without a demonstrated impact.
- SQL that a project author writes in their own project files and that runs against their own data is a feature, not
  injection. It becomes a finding only when it crosses one of the boundaries above.

## Anything to leave alone

- Rill Developer intentionally gives the local user and their project full access to the local machine (DuckDB host
  access and local files). Do not report that as a vulnerability unless a remote party can
  trigger it.
- Users with project admin or edit rights can change their own project's security policies, connectors and
  variables. That is intended.
- Missing rate limits, missing security headers and TLS configuration alone are out of scope unless they lead to a
  concrete exploit.
