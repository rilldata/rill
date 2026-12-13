---
title: Dynamic Queries with Templating
description: Use templating to make your custom APIs dynamic with arguments, user attributes, and conditional logic
sidebar_label: Templating
sidebar_position: 40
---

Rill's custom APIs support Go-style templating to make your SQL queries dynamic. You can accept parameters from API callers, reference user attributes from authentication tokens, and use conditional logic to build flexible endpoints.

Templating works with both [SQL APIs](/developers/build/custom-apis/sql) and [Metrics SQL APIs](/developers/build/custom-apis/metrics-sql).

## Template context reference

Every template has access to the following context:

| Variable | Type | Description |
|----------|------|-------------|
| `{{ .args.<name> }}` | `any` | Runtime arguments passed via query parameters or POST body |
| `{{ .user.email }}` | `string` | Authenticated user's email address |
| `{{ .user.domain }}` | `string` | Email domain of the authenticated user |
| `{{ .user.name }}` | `string` | Display name of the authenticated user |
| `{{ .user.admin }}` | `bool` | Whether the user has admin permissions on the project |
| `{{ .user.groups }}` | `[]string` | User groups the authenticated user belongs to |
| `{{ .user.<custom> }}` | `any` | Custom attributes from service tokens (e.g., `customer_id`, `region`) |
| `{{ .export }}` | `bool` | `true` when the API is being resolved for export (CSV, Excel, Parquet) |

:::note
When testing locally (`localhost:9009`), `.user` attributes are not available since no authentication is required. To test with user attributes, deploy to Rill Cloud and use a service token with [custom attributes](/developers/build/custom-apis/security#custom-attributes-on-service-tokens).
:::

## Dynamic arguments

Pass arguments to your API via query parameters (GET) or JSON body (POST). Reference them with `{{ .args.<name> }}`, and render them into the query with `as_sql_string`:

```yaml
type: api
sql: |
  SELECT publisher, domain, COUNT(*) as total
  FROM ad_bids
  WHERE domain = {{ as_sql_string .args.domain }}
  GROUP BY publisher, domain
```

`as_sql_string` renders the argument as a quoted SQL string, so the query above becomes `WHERE domain = 'google.com'` for the calls below.

**Calling the API:**
```bash
# Via query parameter
curl "http://localhost:9009/v1/instances/default/api/my-api?domain=google.com"

# Via POST body
curl -X POST http://localhost:9009/v1/instances/default/api/my-api \
  -H "Content-Type: application/json" \
  -d '{"domain": "google.com"}'
```

### Multiple arguments

```yaml
type: api
sql: |
  SELECT publisher, domain, COUNT(*) as total
  FROM ad_bids
  WHERE domain = {{ as_sql_string .args.domain }}
    AND publisher = {{ as_sql_string .args.publisher }}
  GROUP BY publisher, domain
```

```bash
curl "http://localhost:9009/v1/instances/default/api/my-api?domain=google.com&publisher=Facebook"
```

### Rendering values safely

A template produces the text of the query, and arguments are chosen by whoever calls your API. A value written into the query as is could end a string and continue with SQL of its own, and so read any table in your project.

Always render arguments and user attributes with one of these functions, which escape the value for the database that runs the query:

| Function | Example | Renders |
|----------|---------|---------|
| `as_sql_string` | `domain = {{ as_sql_string .args.domain }}` | A quoted string, such as `'google.com'`, or `NULL` if the value is missing |
| `as_sql_list` | `domain IN {{ as_sql_list .args.domains }}` | A list of values, such as `('google.com', 'msn.com')` |
| `as_sql_identifier` | `ORDER BY {{ as_sql_identifier .args.sort }}` | A quoted column or table name, such as `"bid_price"` |
| `int`, `float64` | `LIMIT {{ default 25 .args.limit \| int }}` | A number, or `0` if the value is not a number |

:::warning
Replacing the quotes in a value yourself does not make it safe: the escaping rules differ between databases. Use the functions above instead.

Don't put quotes around the functions either: they add their own, so `domain = '{{ as_sql_string .args.domain }}'` is not a valid query.

In an API, write each function in its own `{{ }}`, and don't pass its result to another function such as `printf`. To combine values, put the SQL between them: `ORDER BY {{ as_sql_identifier .args.table }}.{{ as_sql_identifier .args.column }}`.
:::

The `as_sql_*` functions are available where Rill knows the database that runs the SQL: the SQL of APIs, models and migrations, and security policies. Elsewhere they fail instead of guessing how to escape the value.

#### Arguments written directly into the query

As a safeguard, an API that writes an argument into its SQL without one of the functions above only accepts a number for it, as in `LIMIT {{ .args.limit }}`. Any other value fails the call, wherever the argument is in the query, including inside quotes as in `WHERE domain = '{{ .args.domain }}'`. Render such arguments with the functions above instead.

To let callers choose a keyword, such as a sort order or a time grain, compare the argument with each choice and write the keyword in the template:

```sql
ORDER BY bid_price {{ if eq (default "desc" .args.order) "asc" }}ASC{{ else }}DESC{{ end }}
```

An argument that one of the functions renders can't contain a line break, `/*` or `*/`, so that it can't end a comment around it.

User attributes written directly into the query are checked too, since some of them, such as the custom attributes of an embed, come from outside the project. Outside quotes, such an attribute must be a number or a boolean, and inside quotes, it can't contain a quote or a backslash; otherwise the call fails. Render user attributes with the functions above to accept any value.

## User attributes

Reference the authenticated user's attributes with `{{ .user.<attr> }}`. These come from the user's identity (for user tokens) or from custom attributes (for service tokens).

### Built-in attributes

```yaml
type: api
sql: |
  SELECT *
  FROM reports
  WHERE owner_email = {{ as_sql_string .user.email }}
  LIMIT 50
```

### Custom attributes from service tokens

[Service tokens with custom attributes](/developers/build/custom-apis/security#custom-attributes-on-service-tokens) are available in templates as `{{ .user.<attribute> }}`:

```yaml
type: api
sql: |
  SELECT order_id, product, total
  FROM orders
  WHERE customer_id = {{ as_sql_string .user.customer_id }}
    AND region = {{ as_sql_string .user.region }}
```

See [Security & Access Control](/developers/build/custom-apis/security) for creating tokens and a full multi-tenant walkthrough.

## Conditional logic

Use Go template `{{ if }}` / `{{ else }}` / `{{ end }}` blocks to conditionally include SQL:

### Admin-only columns

```yaml
type: api
sql: |
  SELECT
    publisher,
    COUNT(*) as total_records
    {{ if .user.admin }}
      , SUM(revenue) as total_revenue
      , AVG(bid_price) as avg_bid
    {{ end }}
  FROM ad_bids
  GROUP BY publisher
  ORDER BY total_records DESC
```

Admins see revenue and bid data; non-admins see only publisher and record count.

### Admin-only filters

```yaml
type: api
sql: |
  SELECT publisher, domain, COUNT(*) as total
  FROM ad_bids
  WHERE timestamp >= {{ as_sql_string .args.start_date }}
  {{ if (not .user.admin) }}
    AND domain = {{ as_sql_string .user.domain }}
  {{ end }}
  GROUP BY publisher, domain
```

Non-admins see only data for their domain; admins see everything.

## Optional parameters

Use the `hasKey` function to check whether an argument was provided, making parameters optional:

```yaml
type: api
sql: |
  SELECT publisher, COUNT(*) as total_records
  FROM ad_bids
  WHERE 1=1
  {{ if hasKey .args "publisher" }}
    AND publisher = {{ as_sql_string .args.publisher }}
  {{ end }}
  {{ if hasKey .args "domain" }}
    AND domain = {{ as_sql_string .args.domain }}
  {{ end }}
  GROUP BY publisher
  ORDER BY total_records DESC
```

**Without parameters** — returns all publishers:
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api"
```

**With one parameter** — filters by publisher:
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api?publisher=Google"
```

**With both** — filters by publisher and domain:
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api?publisher=Google&domain=news.google.com"
```

## Pagination pattern

Build paginated APIs using `LIMIT` and `OFFSET` with the `default` function for sensible defaults:

```yaml
type: api
sql: |
  SELECT publisher, domain, bid_price, timestamp
  FROM ad_bids
  ORDER BY timestamp DESC
  LIMIT {{ default 25 .args.limit | int }}
  OFFSET {{ default 0 .args.offset | int }}
```

**Page 1 (first 25 results):**
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api"
```

**Page 2:**
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api?offset=25"
```

**Custom page size:**
```bash
curl "http://localhost:9009/v1/instances/default/api/my-api?limit=10&offset=20"
```

## Sprig utility functions

Rill uses standard Go templating together with [Sprig](http://masterminds.github.io/sprig/), which provides many utility functions. Commonly used ones:

| Function | Example | Description |
|----------|---------|-------------|
| `default` | `{{ default 100 .args.limit }}` | Use a default value if the argument is empty |
| `hasKey` | `{{ if hasKey .args "name" }}` | Check if an argument was provided |
| `lower` | `{{ lower .args.status }}` | Convert to lowercase |
| `upper` | `{{ upper .args.code }}` | Convert to uppercase |
| `trim` | `{{ trim .args.name }}` | Trim whitespace |
| `ne` | `{{ if (ne .user.domain "") }}` | Not equal comparison |
| `eq` | `{{ if (eq .user.region "us") }}` | Equal comparison |

Sprig's functions for the operating system, the network and key generation are not available. Rill also limits how much work a template can do: a template that loops or builds values far beyond what a query needs fails with an error.

### Example: combining multiple patterns

Here's a real-world example combining optional params, defaults, user attributes, and conditionals:

```yaml
type: api
sql: |
  SELECT
    publisher,
    domain,
    COUNT(*) as impressions,
    AVG(bid_price) as avg_bid
    {{ if .user.admin }}
      , SUM(revenue) as total_revenue
    {{ end }}
  FROM ad_bids
  WHERE 1=1
  {{ if hasKey .args "publisher" }}
    AND publisher = {{ as_sql_string .args.publisher }}
  {{ end }}
  {{ if hasKey .args "start_date" }}
    AND timestamp >= {{ as_sql_string .args.start_date }}
  {{ end }}
  {{ if (not .user.admin) }}
    AND domain = {{ as_sql_string .user.domain }}
  {{ end }}
  GROUP BY publisher, domain
  ORDER BY impressions DESC
  LIMIT {{ default 50 .args.limit | int }}
  OFFSET {{ default 0 .args.offset | int }}
```

This single endpoint handles:
- Optional filtering by publisher and date range
- Admin users see revenue; non-admins don't
- Non-admin users are scoped to their domain
- Pagination with sensible defaults
