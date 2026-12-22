---
title: "Project Configuration"
description: "Complete guide to configuring your Rill project with rill.yaml and other project files"
sidebar_label: "Project Configuration"
sidebar_position: 50
---

# Project Configuration

This guide covers all aspects of configuring your Rill project, from basic settings to advanced security and testing configurations.
## OLAP Connector

When you add an OLAP connector to your project, Rill automatically updates the `olap_connector` field in `rill.yaml` with the new connector name (e.g., `clickhouse`, `druid`). 

If you create multiple connectors of the same type, Rill will number them sequentially. For example, if you create three ClickHouse connectors, they will be named:
- `clickhouse` (first connector)
- `clickhouse_2` (second connector)  
- `clickhouse_3` (third connector)

The most recently created connector becomes the default and is referenced in `rill.yaml`.

```yaml
olap_connector: clickhouse
```

The default OLAP connector is used as the default `output` for all of your models unless otherwise specified.



## Email Connector

Report and alert emails come from Rill's address by default. To send them from your own domain, add an [SMTP connector](/developers/build/connectors/services/smtp) and name it in `email_connector`:

```yaml
email_connector: acme_smtp
```

## Model Defaults

Configure default behaviors for all models in your project. These settings control refresh schedules and materialization behavior that apply across all models unless overridden in individual model files.

### Model Refresh Schedule

Set up your project's model refresh schedule. You can override this in the model's YAML file if needed.

```yaml
models:
    refresh:
        cron: '0 * * * *'
```

For more information on configuring model refreshes, see the [models documentation](/developers/build/models) and [model refresh reference](/reference/project-files/models#refresh).

### Model Materialization

By default, models in Rill are created as views rather than materialized tables. While views enable a dynamic keystroke-by-keystroke modeling experience, materializing models as tables can significantly improve performance for complex queries and large datasets.

You can set a default materialization behavior for all models in your project:

```yaml
models:
  materialize: true
```

This is particularly useful in production environments where performance is prioritized over the interactive modeling experience. Individual models can still override this setting using `-- @materialize: false` in their SQL file, or `materialize: false` in the YAML file.

:::tip When to materialize
- **Recommended:** Final models that power dashboards should be materialized for better performance
- **Consider:** Complex intermediate models with large datasets
- **Avoid:** Models with cross joins or when you need real-time keystroke-by-keystroke updates

For more details, see our [model performance guide](/developers/build/models/performance#materialization).
:::

## Metrics Views Defaults

Configure default settings for all metrics views in your project. These settings control time-related behavior and security policies that apply across all metrics views unless overridden in individual metrics view files. For comprehensive information on metrics views, see the [metrics view documentation](/developers/build/metrics-view).


### Metrics Views Time Modifiers

Set default time modifiers for all metrics views, such as `first_day_of_week` or `smallest_time_grain` as shown below. For more parameters, see the [metrics view reference page](/reference/project-files/metrics-views).

```yaml
metrics_views:
    first_day_of_week: 1
    smallest_time_grain: month
```

### Metrics Views Security Policy

By default, Rill is open to access (to your organization users), unless otherwise defined. To add project-level access to the Rill project, you can add a default metrics view security policy in the `rill.yaml` file. Like in a metrics view file, you can define the security as shown below. For more information, read our [data access documentation](/developers/build/metrics-view/security#examples).

```yaml
metrics_views:
  security:
    access: '{{ has "partners" .user.groups }}'
    row_filter: "domain = {{ as_sql_string .user.domain }}"
```

:::tip Security Policy Rules

Rill YAML settings < (Metrics View YAML AND Dashboard YAML)

For detailed guide on security policies, review our [data access policies](/developers/build/metrics-view/security) doc.
:::


## Dashboard Defaults

Rill supports two types of dashboards: **Explores** (metrics-focused dashboards) and **Canvases** (custom visualization dashboards). You can set default configurations for each type. Learn more about creating and customizing dashboards in our [dashboard documentation](/developers/build/dashboards).

### Dashboard Security Policy

Similar to metrics views, you can set [security for a dashboard](/developers/build/dashboards/customization#define-dashboard-access). (Note that only `access` can be set at the dashboard level.)

```yaml
explores:
  security:
    access: "{{ as_sql_string .user.domain }} == 'example.com'"
canvases:
  security:
    access:  '{{ has "dev" .user.groups }}'
```

### Explore Defaults

You are also able to set the `defaults` parameter in the explore dashboard to define your default time range, as well as the available `time_zones` and `time_ranges` in an Explore dashboard.

:::note Time Range Format
Time ranges use [ISO 8601 duration format](https://en.wikipedia.org/wiki/ISO_8601#Durations). Common examples:
- `PT24H` = 24 hours
- `P7D` = 7 days  
- `P3M` = 3 months
- `P24M` = 24 months
:::

```yaml
explores:
    defaults:
        time_range: P3M
    time_zones:
        - UTC
    time_ranges:
        - PT24H
        - P7D
        - P14D
        - P3M
```

### Canvas Defaults

Similarly, you can configure defaults for canvas dashboards:

```yaml
canvases:
    defaults:
        time_range: P7D
    time_zones:
        - UTC
    time_ranges:
        - PT24H
        - P7D
        - P14D
        - P3M
```

:::tip Understanding Dashboard Default Behavior

When setting dashboard defaults, keep in mind that Rill Cloud saves each user's last state on dashboards. This means users will see the view they last used rather than the defaults configured above.

**Settings precedence (lowest to highest):**  
Rill YAML settings < Dashboard YAML < Bookmarks in Rill Cloud < User Last State

Defaults are most useful for new users accessing a dashboard for the first time or when viewing in Rill Developer.
:::

## Report and Alert Defaults

Set the [notification template](/developers/build/notification-templates) that designs the emails of reports and alerts. Reports and alerts that don't pick their own template with `notify.template` use it, including the ones created in Rill Cloud:

```yaml
reports:
  notify:
    template: acme
alerts:
  notify:
    template: acme_internal
```

## Environment Configuration

### Differentiating Dev and Prod Environments

Rill comes with default `dev` and `prod` properties defined, corresponding to Rill Developer and Rill Cloud, unless otherwise specified in the `rill start --environment (dev/prod)` command for Rill Developer. You can use these keys to set environment-specific YAML overrides or SQL logic.

For example, the following `rill.yaml` file explicitly sets the default materialization setting for models to `false` in development and `true` in production:

```yaml
dev:
  models:
    materialize: false

prod:
  models:
    materialize: true
```

:::note Specifying a custom environment

When using Rill Developer, instead of defaulting to `dev`, you can run your project in production mode using the following command:

```bash
rill start --environment prod
```

:::

## Variable Management

Variables in Rill enable dynamic templating throughout your project files. They can be used in SQL queries, YAML configurations, and security policies to make your project more flexible and maintainable.

### Setting Variables

Variables are defined in your `rill.yaml` file using the `env` key. This allows you to set variables that will be available in your Rill Cloud deployments while maintaining the ability to use different values locally during development.

```yaml
env:
  numeric_var: 10
  string_var: "string_value"
  api_endpoint: "https://api.example.com"
```

Once defined, these variables can be referenced in your project files using template syntax: `{{ .env.variable_name }}`

**Example usage in a model:**
```sql
SELECT *
FROM users
WHERE status = '{{ .env.string_var }}'
  AND score > {{ .env.numeric_var }}
```

## AI Configuration

You can provide context and instructions for AI tools (like [AI Chat](/guide/ai/ai-chat) and [MCP](/guide/ai/mcp)) using the `ai_instructions` field. This helps the AI agent deliver more relevant and actionable insights tailored to your specific needs.

For detailed instructions and examples on how to configure AI instructions at both the project and metrics view levels, please refer to our [AI Configuration guide](/developers/build/ai-configuration).

## Embed Configuration

If you [embed dashboards](/developers/embed/iframe) in your application, set `embeds.open_url` to the URL of a page in your application that opens links from emails sent by reports and alerts created in an embed:

```yaml
embeds:
  open_url: https://app.example.com/analytics/open
```

Rill appends a `rill_open` query parameter to this URL. For details on handling it, see [Open links in report and alert emails](/developers/embed/iframe#open-links-in-report-and-alert-emails).

## Testing Security

Rill Developer lets you preview dashboards as synthetic **mock users** so you can verify [security policies](/developers/build/metrics-view/security) locally before deploying. Define them under `mock_users` in `rill.yaml`:

```yaml
mock_users:
  - email: royendo@rilldata.com
    admin: true
    region: us-west
  - email: your_email@domain.com
    groups:
      - tutorial-admin
    region: us-east
  - email: your_email2@another_domain.com
    region: europe
```

Every mock user needs an `email`; any other keys (`admin`, `groups`, `region`, or custom attributes passed from an [embedded dashboard](/developers/embed/iframe)) become available as `.user.<attribute>` inside your security templates.

Once a policy is defined, open a dashboard and pick a mock user from the **View as** button in the top-right corner. Full workflow, screenshots, and worked examples for row filters, group access, admin gating, and embedded custom attributes are in the [View as User guide](/developers/build/metrics-view/view-as-user).

![Custom Attribute Mock User](/img/tutorials/admin/custom-attribute-mock-user.png)

See our embedded examples for [row filters by user](https://rill-embedding-example.netlify.app/security/filter-by-user) and [custom attributes](https://rill-embedding-example.netlify.app/security/filter-by-custom-attributes) live.

## Feature Flags

:::warning Experimental Features
Feature flags enable experimental functionality that may be unstable or change before general availability. Use with caution in production environments.
:::

If you are interested in testing our upcoming features and experimental functionality, you can enable feature flags in your `rill.yaml` file. These flags allow you to access beta features and provide early feedback on new capabilities before they become generally available.

To enable feature flags, add the `features` section to your `rill.yaml`:

```yaml
features:
  - cloudDataViewer
```


**Available feature flags:**
- `cloudDataViewer`: Enables the cloud data viewer interface for exploring data directly in the browser (default: `false`)
- `dimensionSearch`: Enables advanced dimension search functionality (default: `false`)
- `twoTieredNavigation`: Enables two-tiered navigation interface (default: `false`)
- `rillTime`: Enables Rill-specific time functionality (default: `false`)
- `publicUrl`: Lets project admins and editors create [public URLs](/guide/dashboards/public-urls) for the project's dashboards; set it to `false` to [turn them off](/guide/dashboards/public-urls#turning-off-public-urls) (default: `true`). It replaces `hidePublicUrl`, which still turns public URLs off when set to `true`.
- `exportHeader`: Enables export header functionality (default: `false`)
- `alerts`: Enables alerting features (default: `true`)
- `reports`: Enables reporting functionality (default: `true`)
- `chat`: Enables chat functionality (default: `true`)
- `dashboardChat`: Enables chat features within dashboards (default: `false`)
- `cloud_editing`: Enables [editing the project in Rill Cloud](/developers/deploy/cloud-editing) (default: `false`; included as `true` in new projects)
- `canvas_controls`: Shows viewer controls on canvas dashboards and the options that add them in the canvas visual editor; with the flag off, `controls` written in YAML keep their default values (default: `false`)
- `custom_components`: Enables authoring [custom viz](/developers/build/dashboards/canvas-widgets/custom-viz) components in Rill Developer (default: `false`)

**How to enable**: Add the `features` section to your `rill.yaml`

**Reporting issues**: If you encounter issues with feature flags, please [contact support](/contact) with details about the flag and behavior.

For a complete list of available feature flags and their current status, see our [feature flags reference](https://github.com/rilldata/rill/blob/main/web-common/src/features/feature-flags.ts#L36) in the codebase.

## Complete Example

Here is an example YAML that uses many of our features.

```yaml
compiler: rillv1

display_name: Rill Project Dev

# The project's default OLAP connector.
# Learn more: https://docs.rilldata.com/reference/olap-engines
olap_connector: duckdb

# Project variables for templating
env:
  numeric_var: 10
  string_var: "string_value"

# Project Defaults
models:
    refresh:
        cron: '0 * * * *'
        run_in_dev: true
metrics_views:
    first_day_of_week: 1
    smallest_time_grain: month
explores:
    defaults:
        time_range: P24M
    time_zones:
        - UTC
        - America/Los_Angeles
        - America/New_York
        - Europe/London
        - Europe/Paris
        - Asia/Tokyo
        - Australia/Sydney
    time_ranges:
        - PT24H
        - P6M
        - P12M
canvases:
  defaults:
      time_range: P24M
  time_zones:
      - UTC
      - America/Los_Angeles
      - America/New_York
      - Europe/London
      - Europe/Paris
      - Asia/Tokyo
  time_ranges:
      - PT24H
      - P7D
      - P14D
      - P30D
      - P3M
      - P6M
      - P12M

# These are example mock users to test your security policies.
# Learn more: https://docs.rilldata.com/developers/build/metrics-view/security
mock_users:
  - email: john@yourcompany.com
  - email: jane@partnercompany.com
  - email: your_email@domain.com
    groups:
      - tutorial-admin
  - email: embed@rilldata.com
    name: embed
    custom_variable_1: Value_1 #this is passed at embed creation
    custom_variable_2: Value_2 #this is passed at embed creation

features:
  - cloudDataViewer
```
