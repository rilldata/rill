---
title: Databricks (OLAP Engine)
description: Power Rill dashboards using Databricks
sidebar_label: Databricks
sidebar_position: 02
---

[Databricks](https://docs.databricks.com) is a unified data and AI platform built on top of Apache Spark and the lakehouse architecture, with Unity Catalog for governance and Databricks SQL for analytics. Rill supports connecting to Databricks as a live connector, allowing you to build metrics views and dashboards directly on top of existing Databricks tables — no data movement required.

:::tip Databricks as a Live Connector vs. Data Source Connector
Rill supports Databricks in two distinct modes:

- **OLAP (Live Connector)** — Rill queries Databricks directly at dashboard load time. No data is ingested into Rill. Use this when your data is already modeled and optimized in Databricks and you want Rill as a visual layer on top. Set `olap_connector: databricks` in `rill.yaml`.

- **Data Source Connector** — Rill extracts data from Databricks and ingests it into its embedded engine (DuckDB). Use this when you want Rill to manage the data pipeline, apply transformations via SQL models, or combine Databricks data with other sources. See the [Databricks data source docs](/developers/build/connectors/data-source/databricks).

In general, use the live connector if your Databricks tables are already production-ready and large. Use data source ingestion if you need to transform, join, or enrich the data before building dashboards.
:::

## Connect to Databricks

After selecting "Add Data", select Databricks and fill in your connection parameters. This will automatically create the `databricks.yaml` file in your `connectors` directory and populate the `.env` file with your credentials.

For more information on supported parameters, see our [Databricks connector YAML reference docs](/reference/project-files/connectors#databricks).

```yaml
type: connector
driver: databricks

host: "dbc-xxxxxxxx-xxxx.cloud.databricks.com"
http_path: "/sql/1.0/warehouses/xxxxxxxxxxxxxxxx"
token: "{{ .env.DATABRICKS_TOKEN }}"
catalog: "main"                                # optional
schema: "default"                              # optional
```

:::tip Finding your connection parameters
In the Databricks workspace, navigate to **SQL Warehouses**, select the warehouse you want to use, and open the **Connection details** tab. The **Server hostname** is your `host`, the **HTTP path** is your `http_path`, and you can generate a personal access token under **User Settings → Developer → Access tokens**.
:::

### Connection String (DSN)

For advanced configuration, you can specify a single DSN instead of the individual fields above. The DSN cannot be combined with `host`, `http_path`, `token`, `catalog`, or `schema`.

```yaml
type: connector
driver: databricks

dsn: "{{ .env.DATABRICKS_DSN }}"
```

```bash
# .env
DATABRICKS_DSN=token:dapi...@dbc-xxxxxxxx-xxxx.cloud.databricks.com:443/sql/1.0/warehouses/xxxxxxxxxxxxxxxx?catalog=main&schema=default
```

See the [Databricks SQL Go driver](https://github.com/databricks/databricks-sql-go) documentation for the full list of supported DSN parameters.

## Build a Metrics View on Databricks

Once connected, set Databricks as the OLAP connector in your `rill.yaml`:

```yaml
olap_connector: databricks
```

Then create a metrics view that references a Databricks table:

```yaml
type: metrics_view

connector: databricks
database: main                # Unity Catalog (optional; defaults to the connector's catalog)
database_schema: my_schema    # Schema within the catalog
model: my_table

timeseries: created_at
dimensions:
  - column: region
  - column: category
measures:
  - name: total_revenue
    expression: SUM(revenue)
```

In Databricks terminology, `database` maps to the **catalog**, `database_schema` maps to the **schema**, and `model` maps to the **table**. Measure expressions must use [Databricks SQL](https://docs.databricks.com/aws/en/sql/language-manual/) syntax.

:::note
Rill supports metrics views directly on Databricks as a live connector. Incremental models and partitioned ingestion are not supported in live connector mode.
:::

To reduce SQL warehouse spend on dashboards with repeat traffic, see [Caching query results](/developers/build/metrics-view/underlying-model#caching-query-results) on live connectors.

To attribute SQL warehouse usage to Rill users, add [`query_attributes`](/developers/build/metrics-view/query-attributes#databricks-query-tags) to your metrics view. Rill sends them as Databricks query tags, recorded in `system.query.history`.

:::note
Query tags are a Databricks Public Preview feature. On a workspace that does not support them, every query of a metrics view with `query_attributes` fails with `Configuration query_tags is not available`. Remove `query_attributes` to resolve the error.
:::

## Run Queries as Each Viewer

By default, Rill runs every query with the connector's `token`, so all viewers see the data that token can read, narrowed only by your metrics view's [security policies](/developers/build/metrics-view/security). With `auth: obo` (on behalf of), Rill Cloud runs each viewer's dashboard queries with a Databricks token for that viewer, so Unity Catalog privileges, row filters, and column masks apply to them as they do in Databricks.

Viewers don't sign in to Databricks. Rill gets their tokens through Databricks [account-wide token federation](https://docs.databricks.com/aws/en/dev-tools/auth/oauth-federation): it signs a short-lived JWT naming the viewer's Rill email address with a private key you generate, and [exchanges it](https://docs.databricks.com/aws/en/dev-tools/auth/oauth-federation-exchange) for a token of the Databricks user with that username. Because Rill doesn't need the viewer to be present, the same works for alerts and reports, which run as the user who created them.

Setting this up takes a Databricks account admin (steps 1 and 2) and a Rill project developer (step 3).

### Before You Start

- Each viewer must be a user in your Databricks account whose username is the email address they use in Rill.
- Each viewer needs the same access they'd need to run the query in Databricks SQL: access to the workspace, `CAN USE` on the SQL warehouse, and Unity Catalog privileges on the tables your metrics views query.
- The connector's `token` still needs access to those tables: Rill uses it to build models, validate metrics views, and list tables.

### Step 1: Generate a Signing Key

```bash
openssl ecparam -name prime256v1 -genkey -noout -out rill-obo.pem
```

Then print its public key as a JSON Web Key Set (JWKS) for the federation policy, for example with the Python [jwcrypto](https://jwcrypto.readthedocs.io) package (`pip install jwcrypto`):

```python
import json
from jwcrypto import jwk

key = jwk.JWK.from_pem(open("rill-obo.pem", "rb").read())
print(json.dumps({"keys": [{**key.export_public(as_dict=True), "kid": key.thumbprint(), "use": "sig"}]}))
```

Rill identifies the key by its [RFC 7638](https://www.rfc-editor.org/rfc/rfc7638) thumbprint, which is the `kid` above. RSA keys of 2048 bits or more also work.

### Step 2: Create a Federation Policy

As a Databricks account admin, sign in to the [account console](https://accounts.cloud.databricks.com), click **Security**, open the **Identity provider setup** tab, and under **Federation policies** click **Create policy**:

- **Issuer URL**: an HTTPS URL that identifies Rill as the issuer, such as `https://rill.example.com`. It doesn't need to serve anything, since the policy holds the public key.
- **Audiences**: a value of your choice, such as `rill`, or leave it empty to use your Databricks account ID.
- **Subject claim**: leave the default, `sub`.
- **Token signature validation**: the JWKS JSON from step 1.

You can also create the policy with the [Account Federation Policy API](https://docs.databricks.com/aws/en/dev-tools/auth/oauth-federation-policy) or the Databricks CLI. Share the issuer URL and audience with whoever configures the Rill project, and the private key through your secrets manager.

### Step 3: Configure the Connector

```yaml
type: connector
driver: databricks

host: "dbc-xxxxxxxx-xxxx.cloud.databricks.com"
http_path: "/sql/1.0/warehouses/xxxxxxxxxxxxxxxx"
token: "{{ .env.DATABRICKS_TOKEN }}"

auth: obo
obo_private_key: "{{ .env.DATABRICKS_OBO_PRIVATE_KEY }}"
obo_issuer: "https://rill.example.com"  # The policy's issuer URL
obo_audience: "rill"                    # One of the policy's audiences, or your account ID
```

Store the contents of `rill-obo.pem` in `.env` as `DATABRICKS_OBO_PRIVATE_KEY`; line breaks can be written as `\n`. Viewers' tokens have the `sql` scope; set `obo_scopes` to request others.

:::warning Protect the private key
Anyone with the private key can get a token for any user in your Databricks account, so store it like an account admin credential. Rill only uses it for the signed-in viewer or the creator of an alert or report, but Databricks can't tell who signed a token. Databricks recommends registering only identity providers your organization controls for account-wide federation; here, that is the key you generate and keep.
:::

### Manage the Federation Policy

- **Auditing**: queries run with a viewer's token appear in the SQL warehouse's query history under that viewer's name.
- **Rotating the key**: generate a new key, add its public key to the policy's JWKS next to the old one (a policy holds up to five keys), update `obo_private_key` in Rill, then remove the old public key.
- **Revoking access**: delete the policy or remove its public key. Rill can no longer get tokens, and the tokens it already has expire within an hour.
- **Troubleshooting**: if queries fail with `TOKEN_INVALID`, check that `obo_issuer` and `obo_audience` match the policy exactly, that the policy holds the key's public key, and that the viewer's Rill email is a username in your Databricks account.

### Which Identity Runs Each Query

- **Signed-in users in Rill Cloud** run their queries as themselves, for example in dashboards and downloads.
- **Alerts and reports created in Rill Cloud** run as the user who created them, and send their results to the recipients that user picked. Reports that run as the **Recipient** run as each recipient when they open or download them.
- **Queries without a known user fail** instead of falling back to `token`: public URLs, embedded dashboards, service tokens, **View as**, alerts and reports defined in project files or created from an embed, alerts and reports whose creator can no longer access the project, and the links in alert notifications and in reports that run as the **Creator**, which open with a shared link instead of the viewer's own access. For such reports, attach the export to the email instead, which runs as the creator.
- **Everything else runs with `token`**: building models, validating metrics views, listing tables, and finding the latest timestamp that schedules alerts and reports.
- **In Rill Developer**, queries run with `token`, or as the user you pick with **View as**.

Rill doesn't cache query results for a connector with `auth: obo`, since they can differ between viewers. Lakehouse//RT warehouses are not supported with `auth: obo`.
