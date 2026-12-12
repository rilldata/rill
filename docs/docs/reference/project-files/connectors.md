---
note: GENERATED. DO NOT EDIT.
title: Connector YAML
sidebar_position: 31
---

Connector YAML files define how Rill connects to external data sources and OLAP engines. Each connector specifies a driver type and its required connection parameters.

## Available Connector Types

### _OLAP Engines_
- [**ClickHouse**](#clickhouse) - ClickHouse analytical database
- [**Databricks**](#databricks) - Databricks SQL warehouse
- [**Druid**](#druid) - Apache Druid
- [**DuckDB**](#duckdb) - Embedded DuckDB engine (default)
- [**External DuckDB**](#external-duckdb) - External DuckDB database
- [**MotherDuck**](#motherduck) - MotherDuck cloud database
- [**Pinot**](#pinot) - Apache Pinot
- [**StarRocks**](#starrocks) - StarRocks analytical database

### _Data Warehouses_
- [**Athena**](#athena) - Amazon Athena
- [**BigQuery**](#bigquery) - Google BigQuery
- [**Databricks**](#databricks) - Databricks SQL warehouse
- [**Redshift**](#redshift) - Amazon Redshift
- [**Snowflake**](#snowflake) - Snowflake data warehouse

### _Databases_
- [**MySQL**](#mysql) - MySQL databases
- [**PostgreSQL**](#postgres) - PostgreSQL databases
- [**Supabase**](#supabase) - Supabase (managed PostgreSQL)

### _Object Storage_
- [**Azure**](#azure) - Azure Blob Storage
- [**GCS**](#gcs) - Google Cloud Storage
- [**S3**](#s3) - Amazon S3 storage

### Service Integrations
- [**Claude**](#claude) - Claude connector for chat with your own API key
- [**OpenAI**](#openai) - OpenAI connector for chat with your own API key
- [**Gemini**](#gemini) - Gemini connector for chat with your own API key
- [**Bedrock**](#bedrock) - Amazon Bedrock connector for chat with models in your own AWS account
- [**Slack**](#slack) - Slack data
- [**SMTP**](#smtp) - Send report and alert emails through your own SMTP server

### _Other_
- [**HTTPS**](#https) - Public files via HTTP/HTTPS

:::warning Security Recommendation
For all credential parameters (passwords, tokens, keys), use environment variables with the syntax `{{ .env.KEY_NAME }}`. This keeps sensitive data out of your YAML files and version control. See our [credentials documentation](/developers/build/connectors/credentials/) for complete setup instructions.
:::


## Properties

### `type`

_[string]_ - Refers to the resource type and must be `connector` _(required)_

## Common Properties

### `name`

_[string]_ - Name is usually inferred from the filename, but can be specified manually.

### `refs`

_[array of string]_ - List of resource references

### `tags`

_[array of string]_ - Tags for organizing and filtering the resource (e.g. on the project dashboards list).

### `metadata`

_[object]_ - User-defined key-value metadata attached to the resource. Rill does not read or write it; it is exposed as-is on the resource's meta over the API for external tooling. Values are strings, with numbers and booleans coerced. Not supported in rill.yaml defaults.

### `dev`

_[object]_ - Overrides any properties in development environment.

### `prod`

_[object]_ - Overrides any properties in production environment.

## Athena

### `driver`

_[string]_ - Refers to the driver type and must be driver `athena` _(required)_

### `aws_access_key_id`

_[string]_ - AWS Access Key ID used for authentication. Required when using static credentials directly or as base credentials for assuming a role.

### `aws_secret_access_key`

_[string]_ - AWS Secret Access Key paired with the Access Key ID. Required when using static credentials directly or as base credentials for assuming a role.

### `aws_access_token`

_[string]_ - AWS session token used with temporary credentials. Required only if the Access Key and Secret Key are part of a temporary session credentials.

### `role_arn`

_[string]_ - ARN of the IAM role to assume. When specified, the SDK uses the base credentials to call STS AssumeRole and obtain temporary credentials scoped to this role.

### `role_session_name`

_[string]_ - Session name to associate with the STS AssumeRole session. Used only if 'role_arn' is specified. Useful for identifying and auditing the session.

### `external_id`

_[string]_ - External ID required by some roles when assuming them, typically for cross-account access. Used only if 'role_arn' is specified and the role's trust policy requires it.

### `workgroup`

_[string]_ - Athena workgroup to use for query execution. Defaults to 'primary' if not specified.

### `output_location`

_[string]_ - S3 URI where Athena query results should be stored (e.g., s3://your-bucket/athena/results/). Optional if the selected workgroup has a default result configuration.

### `region`

_[string]_ - AWS region where Athena and the result S3 bucket are located (e.g., us-east-1). Defaults to 'us-east-1' if not specified.

### `allow_host_access`

_[boolean]_ - Allow the Athena client to access host environment configurations such as environment variables or local AWS credential files. Defaults to true, enabling use of credentials and settings from the host environment unless explicitly disabled.

```yaml
# Example: Athena connector configuration
type: connector # Must be `connector` (required)
driver: athena # Must be `athena` _(required)_
aws_access_key_id: "{{ .env.AWS_ACCESS_KEY_ID }}" # AWS Access Key ID for authentication
aws_secret_access_key: "{{ .env.AWS_SECRET_ACCESS_KEY }}" # AWS Secret Access Key for authentication
aws_access_token: "{{ .env.AWS_ACCESS_TOKEN }}" # AWS session token for temporary credentials
role_arn: "arn:aws:iam::123456789012:role/MyRole" # ARN of the IAM role to assume
role_session_name: "MySession" # Session name for STS AssumeRole
external_id: "MyExternalID" # External ID for cross-account access
workgroup: "primary" # Athena workgroup (defaults to 'primary')
output_location: "s3://my-bucket/athena-output/" # S3 URI for query results
region: "us-east-1" # AWS region (defaults to 'us-east-1')
allow_host_access: true # Allow host environment access _(default: true)_
```

## Azure

### `driver`

_[string]_ - Refers to the driver type and must be driver `azure` _(required)_

### `azure_storage_account`

_[string]_ - Azure storage account name _(required)_

### `azure_storage_key`

_[string]_ - Azure storage access key _(required)_

### `azure_storage_sas_token`

_[string]_ - Optional azure SAS token for authentication

### `azure_storage_connection_string`

_[string]_ - Optional azure connection string for storage account

### `path_prefixes`

_[string, array]_ - A list of container or virtual directory prefixes that this connector is allowed to access.
Useful when different containers or paths use different credentials, allowing the system
to route access through the appropriate connector based on the blob path.
Example: `azure://my-bucket/`, ` azure://my-bucket/path/` ,`azure://my-bucket/path/prefix`


### `allow_host_access`

_[boolean]_ - Allow access to host environment configuration

```yaml
# Example: Azure connector configuration
type: connector # Must be `connector` (required)
driver: azure # Must be `azure` _(required)_
azure_storage_account: "mystorageaccount" # Azure storage account name   _(required)_
azure_storage_key: "{{ .env.AZURE_STORAGE_KEY }}" # Azure storage access key   _(required)_
```

## BigQuery

### `driver`

_[string]_ - Refers to the driver type and must be driver `bigquery` _(required)_

### `google_application_credentials`

_[string]_ - Raw contents of the Google Cloud service account key (in JSON format) used for authentication.

### `project_id`

_[string]_ - Google Cloud project ID

### `allow_host_access`

_[boolean]_ - Enable the BigQuery client to use credentials from the host environment when no service account JSON is provided. This includes Application Default Credentials from environment variables, local credential files, or the Google Compute Engine metadata server. Defaults to true, allowing seamless authentication in GCP environments.

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

### `max_bytes_billed`

_[integer]_ - Maximum number of bytes billed for a query. Queries that exceed this limit will fail with an error. This can help prevent unexpectedly high costs from large queries. It is highly recommended to set this when running on `on-demand pricing` model. The default value is 0 i.e. no limits are enforced in Rill.

### `allow_standard_api`

_[boolean]_ - Allow querying BigQuery using the standard API instead of the Storage Read API. This is less efficient and may lead to higher latency, but can be used as a fallback if the Storage Read API is not available due to insufficient permissions or other issues.

```yaml
# Example: BigQuery connector configuration
type: connector # Must be `connector` (required)
driver: bigquery # Must be `bigquery` _(required)_
google_application_credentials: "{{ .env.GOOGLE_APPLICATION_CREDENTIALS }}" # Google Cloud service account JSON
project_id: "my-project-id" # Google Cloud project ID
allow_host_access: true # Allow host environment access _(default: true)_
```

## ClickHouse

### `driver`

_[string]_ - Refers to the driver type and must be driver `clickhouse` _(required)_

### `managed`

_[boolean]_ - `true` means Rill will provision the connector using the default provisioner. `false` disables automatic provisioning.

### `mode`

_[string]_ - `read` - Controls the operation mode for the ClickHouse connection. Defaults to 'read' for safe operation with external databases. Set to 'readwrite' to enable model creation and table mutations. Note: When 'managed: true', this is automatically set to 'readwrite'.

### `dsn`

_[string]_ - DSN(Data Source Name) for the ClickHouse connection

### `username`

_[string]_ - Username for authentication

### `password`

_[string]_ - Password for authentication

### `host`

_[string]_ - Host where the ClickHouse instance is running

### `port`

_[integer]_ - Port where the ClickHouse instance is accessible

### `database`

_[string]_ - Name of the ClickHouse database within the cluster

### `ssl`

_[boolean]_ - Indicates whether a secured SSL connection is required

### `cluster`

_[string]_ - Cluster name, required for running distributed queries

### `sync_replicas`

_[boolean]_ - Controls whether to run `SYSTEM SYNC REPLICA` before replacing partitions on a replicated table in a cluster, ensuring all inserted parts are visible across replicas before the partition swap. Defaults to true

### `write_dsn`

_[string]_ - Separate connection string for write operations

### `database_whitelist`

_[string]_ - Comma-separated list of databases to show

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

### `query_settings_override`

_[string]_ - override the default settings used in queries. Changing the default settings can lead to incorrect query results and is generally not recommended. If you need to add settings, use `query_settings`

### `query_settings`

_[string]_ - query settings to be set on dashboard queries. `query_settings_override` takes precedence over these settings and if set these are ignored. Each setting must be separated by a comma. Example `max_threads = 8, max_memory_usage = 10000000000`

### `embed_port`

_[integer]_ - Port to run ClickHouse locally (0 for random port)

### `can_scale_to_zero`

_[boolean]_ - Indicates if the database can scale to zero

### `max_open_conns`

_[integer]_ - Maximum number of open connections to the database

### `max_idle_conns`

_[integer]_ - Maximum number of idle connections in the pool

### `dial_timeout`

_[string]_ - Timeout for dialing the ClickHouse server

### `conn_max_lifetime`

_[string]_ - Maximum time a connection may be reused

### `read_timeout`

_[string]_ - Maximum time for a connection to read data

```yaml
# Example: ClickHouse connector configuration
type: connector # Must be `connector` (required)
driver: clickhouse # Must be `clickhouse` _(required)_
managed: false # Provision the connector using the default provisioner
mode: "readwrite" # Enable model creation and table mutations
username: "myusername" # Username for authentication
password: "{{ .env.CLICKHOUSE_PASSWORD }}" # Password for authentication
host: "localhost" # Hostname of the ClickHouse server
port: 9000 # Port number of the ClickHouse server
database: "mydatabase" # Name of the ClickHouse database
ssl: true # Enable SSL for secure connection
cluster: "mycluster" # Cluster name
```

## databricks

### `driver`

_[string]_ - Refers to the driver type and must be driver `databricks` _(required)_

### `host`

_[string]_ - Host where the Databricks instance is running

### `http_path`

_[string]_ - HTTP path sets up the endpoint to the warehouse

### `token`

_[string]_ - Token sets up the Personal Access Token

### `auth`

_[string]_ - Set to `obo` to run dashboard queries as the signed-in Rill Cloud user, and alerts and reports as the user who created them,
with Databricks tokens for those users from account-wide token federation.
`token` remains the credential for everything else, such as model builds.
See [Run queries as each viewer](/developers/build/connectors/olap/databricks#run-queries-as-each-viewer).


### `obo_private_key`

_[string]_ - PEM-encoded RSA (2048 bits or more) or P-256 private key whose public key is in the Databricks federation policy. Required with `auth: obo`.

### `obo_issuer`

_[string]_ - Issuer of the Databricks federation policy, an HTTPS URL. Required with `auth: obo`.

### `obo_audience`

_[string]_ - Audience of the Databricks federation policy. Required with `auth: obo`.

### `obo_scopes`

_[array of string]_ - Scopes of the users' Databricks tokens. Defaults to `[sql]`.

### `catalog`

_[string]_ - Default catalog name. Optional.

### `schema`

_[string]_ - Default schema name. Optional.

### `catalog_whitelist`

_[string]_ - Comma-separated list of catalogs to show

### `dsn`

_[string]_ - DSN (Data Source Name) for the Databricks connection.

This is intended for **advanced configuration** where you want to specify
properties that are not explicitly defined above.  
It can only be used when the other connection fields (host, http_path, token, catalog, schema) are **not used**.
Refer to https://github.com/databricks/databricks-sql-go for the full list of supported DSN parameters and their formats.


### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: Databricks connector configuration
type: connector # Must be `connector` (required)
driver: databricks # Must be `databricks` _(required)_
host: "my-databricks-instance.cloud.databricks.com" # Hostname of the Databricks instance
http_path: "/sql/1.0/endpoints/1234567890abcdef" # HTTP path for the Databricks SQL warehouse endpoint
token: "{{ .env.DATABRICKS_TOKEN }}" # Personal Access Token for authentication
catalog: "my_catalog" # Default catalog name (optional)
schema: "my_schema" # Default schema name (optional)
```

## Druid

### `driver`

_[string]_ - Refers to the driver type and must be driver `druid` _(required)_

### `dsn`

_[string]_ - Data Source Name (DSN) for connecting to Druid

### `username`

_[string]_ - Username for authenticating with Druid

### `password`

_[string]_ - Password for authenticating with Druid

### `host`

_[string]_ - Hostname of the Druid coordinator or broker

### `port`

_[integer]_ - Port number of the Druid service

### `ssl`

_[boolean]_ - Enable SSL for secure connection

### `log_queries`

_[boolean]_ - Log raw SQL queries sent to Druid

### `max_open_conns`

_[integer]_ - Maximum number of open database connections (0 = default, -1 = unlimited)

### `skip_version_check`

_[boolean]_ - Skip checking Druid version compatibility

```yaml
# Example: Druid connector configuration
type: connector # Must be `connector` (required)
driver: druid # Must be `druid` _(required)_
username: "myusername" # Username for authentication
password: "{{ .env.DRUID_PASSWORD }}" # Password for authentication
host: "localhost" # Hostname of the Druid coordinator or broker
port: 8082 # Port number of the Druid service
ssl: true # Enable SSL for secure connection
```

## DuckDB

### `driver`

_[string]_ - Must be "duckdb" _(required)_

### `mode`

_[string]_ - Set the mode for the DuckDB connection.

### `path`

_[string]_ - Path to external DuckDB database

### `attach`

_[string]_ - Full ATTACH statement to attach a DuckDB database

### `pool_size`

_[integer]_ - Number of concurrent connections and queries allowed

### `cpu`

_[integer]_ - Number of CPU cores available to the database

### `memory_limit_gb`

_[integer]_ - Amount of memory in GB available to the database

### `read_write_ratio`

_[number]_ - Ratio of resources allocated to read vs write operations

### `allow_host_access`

_[boolean]_ - Whether access to local environment and file system is allowed

### `init_sql`

_[string]_ - SQL executed during database initialization

### `conn_init_sql`

_[string]_ - SQL executed when a new connection is initialized

### `boot_queries`

_[string]_ - Deprecated - Use init_sql instead

### `log_queries`

_[boolean]_ - Whether to log raw SQL queries executed through OLAP

### `create_secrets_from_connectors`

_[string, array]_ - List of connector names for which temporary secrets should be created before executing the SQL.

### `database_name`

_[string]_ - Name of the attached DuckDB database (auto-detected if not set)

### `schema_name`

_[string]_ - Default schema used by the DuckDB database

```yaml
# Example: DuckDB connector configuration
type: connector # Must be `connector` (required)
driver: duckdb # Must be `duckdb` _(required)_
mode: "readwrite" # Set the mode for the DuckDB connection. 
allow_host_access: true # Whether access to the local environment and file system is allowed  
cpu: 4 # Number of CPU cores available to the database  
memory_limit_gb: 16 # Amount of memory in GB available to the database
pool_size: 5 # Number of concurrent connections and queries allowed
read_write_ratio: 0.7 # Ratio of resources allocated to read vs write operations
init_sql: "INSTALL httpfs; LOAD httpfs;" # SQL executed during database initialization
log_queries: true # Whether to log raw SQL queries executed through OLAP
```

## External DuckDB

### `driver`

_[string]_ - Refers to the driver type and must be driver `duckdb` _(required)_

### `path`

_[string]_ - Path to the DuckDB database

### `mode`

_[string]_ - Set the mode for the DuckDB connection.

```yaml
# Example: DuckDB as a source connector configuration
type: connector # Must be `connector` (required)
driver: duckdb # Must be `duckdb` _(required)_
path: "/path/to/my-duckdb-database.db" # Name of the DuckDB database  
mode: "read" # Set the mode for the DuckDB connection. 
```

## GCS

### `driver`

_[string]_ - Refers to the driver type and must be driver `gcs` _(required)_

### `google_application_credentials`

_[string]_ - Google Cloud credentials JSON string

### `key_id`

_[string]_ - Optional S3-compatible Key ID when used in compatibility mode

### `secret`

_[string]_ - Optional S3-compatible Secret when used in compatibility mode

### `path_prefixes`

_[string, array]_ - A list of bucket path prefixes that this connector is allowed to access. 
Useful when different buckets or bucket prefixes use different credentials, 
allowing the system to select the appropriate connector based on the bucket path.
Example: `gs://my-bucket/`, ` gs://my-bucket/path/` ,`gs://my-bucket/path/prefix`


### `allow_host_access`

_[boolean]_ - Allow access to host environment configuration

```yaml
# Example: GCS connector configuration
type: connector # Must be `connector` (required)
driver: gcs # Must be `gcs` _(required)_
google_application_credentials: "{{ .env.GOOGLE_APPLICATION_CREDENTIALS }}" # Google Cloud credentials JSON string
```

## HTTPS

### `driver`

_[string]_ - Refers to the driver type and must be driver `https` _(required)_

### `headers`

_[object]_ - HTTP headers to include in the request

### `path_prefixes`

_[string, array]_ - A list of HTTP/HTTPS URL prefixes that this connector is allowed to access.
Useful when different URL namespaces use different credentials, enabling the
system to choose the appropriate connector based on the URL path.
Example: `https://example.com/`, ` https://example.com/path/` ,`https://example.com/path/prefix`


### `max_file_size_bytes`

_[integer]_ - Maximum size in bytes of a file this connector downloads for a ClickHouse model, after decompression.
Defaults to 536870912 (512 MiB). The ClickHouse model reads the whole file into memory, so raise it only as far as the runtime's memory allows.


```yaml
# Example: HTTPS connector configuration
type: connector # Must be `connector` (required)
driver: https # Must be `https` _(required)_
headers:
    "Authorization": 'Bearer {{ .env.HTTPS_TOKEN }}' # HTTP headers to include in the request
```

## MotherDuck

### `driver`

_[string]_ - Refers to the driver type and must be driver `duckdb`. _(required)_

### `path`

_[string]_ - Path to your MD database _(required)_

### `schema_name`

_[string]_ - Define your schema if not main, uses main by default

### `token`

_[string]_ - MotherDuck token _(required)_

### `init_sql`

_[string]_ - SQL executed during database initialization.

### `mode`

_[string]_ - Set the mode for the MotherDuck connection. By default, it is set to 'read' which allows only read operations. Set to 'readwrite' to enable model creation and table mutations.

### `create_secrets_from_connectors`

_[string, array]_ - List of connector names for which temporary secrets should be created before executing the SQL.

```yaml
# Example: MotherDuck connector configuration
type: connector # Must be `connector` (required)
driver: duckdb # Must be `duckdb` _(required)_
token: "{{ .env.MOTHERDUCK_TOKEN }}" # Set the MotherDuck token from your .env file _(required)_
path: "md:my_database" # Path to your MD database
schema_name: "my_schema" # Define your schema if not main, uses main by default
```

## MySQL

### `driver`

_[string]_ - Refers to the driver type and must be driver `mysql` _(required)_

### `dsn`

_[string]_ - **Data Source Name (DSN)** for the MySQL connection, provided in [MySQL URI format](https://dev.mysql.com/doc/refman/8.4/en/connecting-using-uri-or-key-value-pairs.html#connecting-using-uri).
The DSN must follow the standard MySQL URI scheme:
```text
mysql://user:password@host:3306/my-db
```
Rules for special characters in password:
- The following characters are allowed [unescaped in the URI](https://datatracker.ietf.org/doc/html/rfc3986#section-2.3): `~` `.` `_` `-`
- All other special characters must be percent-encoded (`%XX` format).
```text
mysql://user:pa%40ss@localhost:3306/my-db   # password contains '@'
mysql://user:pa%3Ass@localhost:3306/my-db   # password contains ':'
```


### `host`

_[string]_ - Hostname of the MySQL server

### `port`

_[integer]_ - Port number for the MySQL server

### `database`

_[string]_ - Name of the MySQL database

### `user`

_[string]_ - Username for authentication

### `password`

_[string]_ - Password for authentication

### `ssl-mode`

_[string]_ - ssl mode options: `disabled`, `preferred`, or `required`.

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: MySQL connector configured using individual properties
type: connector
driver: mysql
host: localhost
port: 3306
database: mydb
user: user
password: "{{ .env.MYSQL_PASSWORD }}"
ssl-mode: preferred
```

```yaml
# Example: MySQL connector configured using dsn
type: connector
driver: mysql
dsn: "{{ .env.MYSQL_DSN }}" # Define DSN in .env file
```

## OpenAI

### `driver`

_[string]_ - The driver type, must be set to "openai"

### `api_key`

_[string]_ - API key for connecting to OpenAI _(required)_

### `model`

_[string]_ - The default OpenAI model (e.g., 'gpt-5.2')

### `effort`

_[string]_ - Default effort: how much the model reasons before answering. One of `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`, depending on what the model supports. A model that lists `efforts` defaults to this effort if it is in its list, and to its first listed effort otherwise, even without this property. A model without `efforts` uses this effort only if it is the default model. When no effort applies, none is sent and the provider's default applies, except that Gemini connectors think at `low`.

### `models`

_[array of oneOf]_ - Models people can choose from in AI chat. Each entry is a model ID, or an object with an `id`, an optional display `name` and the `efforts` people can choose for the model. Only models that list `efforts` get an effort picker. If set, `model` must be one of them; if `model` is not set, the first one is the default. If not set, only `model` is offered.

  - **option 1** - _[string]_ - The model ID.

  - **option 2** - _[object]_ - A model with a display name and effort levels.

    - **`id`** - _[string]_ - The model ID. _(required)_

    - **`name`** - _[string]_ - Name shown in AI chat. Defaults to the model ID.

    - **`efforts`** - _[array of string]_ - Effort levels people can choose for the model, in the order shown in AI chat. The default is the connector's `effort` if listed, else the first one.

### `max_output_tokens`

_[number]_ - Maximum number of tokens to generate in the completion (default: 8192)

### `reasoning_effort`

_[string]_ - Deprecated: use `effort` instead. Constrains effort on reasoning for reasoning models (e.g., 'low', 'medium', 'high'). Set an effort when using a model that reasons by default, since Rill otherwise sends a temperature of 0.1, which reasoning models reject.

### `base_url`

_[string]_ - The base URL for the OpenAI API (e.g., 'https://api.openai.com/v1')

### `api_type`

_[string]_ - The type of OpenAI API to use

### `api_version`

_[string]_ - The version of the OpenAI API to use (e.g., '2023-05-15'). Required when API Type is AZURE or AZURE_AD

```yaml
# Example: OpenAI connector configuration
type: connector # Must be `connector` (required)
driver: openai # Must be `openai` _(required)_
api_key: "{{ .env.OPENAI_API_KEY }}" # API key for connecting to OpenAI
model: "gpt-5.2" # The default OpenAI model
effort: "low" # The default effort (e.g., 'low', 'medium', 'high')
models: # Models people can choose from in AI chat
    - "gpt-5.2"
    - "gpt-5-mini"
max_output_tokens: 8192 # Maximum number of tokens to generate in the completion (default: 8192)
base_url: "https://api.openai.com/v1" # The base URL for the OpenAI API (e.g., 'https://api.openai.com/v1')
api_type: "openai" # The type of OpenAI API to use
api_version: "2023-05-15" # The version of the OpenAI API to use (e.g., '2023-05-15'). Required when API Type is AZURE or AZURE_AD
```

## Claude

### `driver`

_[string]_ - The driver type, must be set to "claude"

### `api_key`

_[string]_ - API key for connecting to Claude _(required)_

### `model`

_[string]_ - The default Claude model (e.g., 'claude-sonnet-5-5')

### `effort`

_[string]_ - Default effort: how much the model reasons before answering. One of `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`, depending on what the model supports. A model that lists `efforts` defaults to this effort if it is in its list, and to its first listed effort otherwise, even without this property. A model without `efforts` uses this effort only if it is the default model. When no effort applies, none is sent and the provider's default applies, except that Gemini connectors think at `low`.

### `models`

_[array of oneOf]_ - Models people can choose from in AI chat. Each entry is a model ID, or an object with an `id`, an optional display `name` and the `efforts` people can choose for the model. Only models that list `efforts` get an effort picker. If set, `model` must be one of them; if `model` is not set, the first one is the default. If not set, only `model` is offered.

  - **option 1** - _[string]_ - The model ID.

  - **option 2** - _[object]_ - A model with a display name and effort levels.

    - **`id`** - _[string]_ - The model ID. _(required)_

    - **`name`** - _[string]_ - Name shown in AI chat. Defaults to the model ID.

    - **`efforts`** - _[array of string]_ - Effort levels people can choose for the model, in the order shown in AI chat. The default is the connector's `effort` if listed, else the first one.

### `max_tokens`

_[number]_ - Maximum number of tokens in the response, including thinking (default 8192, or 16000 when an effort is set)

### `temperature`

_[number]_ - Sampling temperature to use (e.g., 0.0). Defaults to the model's default. Leave unset for models that don't support it, such as Claude Opus 4.7 and later.

### `base_url`

_[string]_ - The base URL for the Claude API

### `prompt_caching`

_[boolean]_ - Cache the tools, system prompt, and conversation between requests (default false). Cache reads cost a fraction of the input price, which typically lowers cost for AI chat, but cache writes cost more than the input price.

```yaml
# Example: Claude connector configuration
type: connector
driver: claude
api_key: "{{ .env.claude_api_key }}"
model: claude-opus-4-5
```

```yaml
# Example: Claude connector that lets people choose the model and effort in AI chat
type: connector
driver: claude
api_key: "{{ .env.claude_api_key }}"
model: claude-sonnet-5-5
effort: medium
models:
    - id: claude-opus-5-5
      name: Claude Opus 5.5
      efforts: [low, medium, high, max]
    - id: claude-sonnet-5-5
      name: Claude Sonnet 5.5
      efforts: [low, medium, high]
    - claude-haiku-4-5
```

## Gemini

### `driver`

_[string]_ - The driver type, must be set to "gemini"

### `api_key`

_[string]_ - API key for connecting to Gemini _(required)_

### `model`

_[string]_ - The default Gemini model (e.g., 'gemini-3-flash-preview')

### `effort`

_[string]_ - Default effort: how much the model reasons before answering. One of `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`, depending on what the model supports. A model that lists `efforts` defaults to this effort if it is in its list, and to its first listed effort otherwise, even without this property. A model without `efforts` uses this effort only if it is the default model. When no effort applies, none is sent and the provider's default applies, except that Gemini connectors think at `low`.

### `models`

_[array of oneOf]_ - Models people can choose from in AI chat. Each entry is a model ID, or an object with an `id`, an optional display `name` and the `efforts` people can choose for the model. Only models that list `efforts` get an effort picker. If set, `model` must be one of them; if `model` is not set, the first one is the default. If not set, only `model` is offered.

  - **option 1** - _[string]_ - The model ID.

  - **option 2** - _[object]_ - A model with a display name and effort levels.

    - **`id`** - _[string]_ - The model ID. _(required)_

    - **`name`** - _[string]_ - Name shown in AI chat. Defaults to the model ID.

    - **`efforts`** - _[array of string]_ - Effort levels people can choose for the model, in the order shown in AI chat. The default is the connector's `effort` if listed, else the first one.

### `include_thoughts`

_[boolean]_ - Whether to include thinking/reasoning in the response

### `thinking_level`

_[string]_ - Deprecated: use `effort` instead. Level of 'thinking' for the model's response (e.g., 'MINIMAL', 'LOW', 'MEDIUM', 'HIGH'). Default is 'LOW'.

### `max_output_tokens`

_[number]_ - Maximum number of tokens in the response (e.g., 8192)

### `temperature`

_[number]_ - Sampling temperature to use (0.0-2.0). Defaults to the model's default, which Google recommends keeping for Gemini 3 models.

### `top_p`

_[number]_ - Nucleus sampling parameter

### `top_k`

_[number]_ - Top-K sampling parameter

```yaml
# Example: Gemini connector configuration
type: connector
driver: gemini
api_key: "{{ .env.gemini_api_key }}"
model: gemini-2.5-pro-preview-05-06
```

## Bedrock

### `driver`

_[string]_ - The driver type, must be set to "bedrock" _(required)_

### `model`

_[string]_ - The default Bedrock model ID, inference profile ID, or ARN (e.g., 'us.anthropic.claude-sonnet-4-5-20250929-v1:0'). The model must support tool use and structured outputs in the Bedrock Converse API. Required unless `models` is set.

### `models`

_[array of oneOf]_ - Model IDs, inference profile IDs, or ARNs people can choose from in AI chat. Each entry is an ID, or an object with an `id` and an optional display `name`. Bedrock connectors don't support an effort setting yet. If set, `model` must be one of them; if `model` is not set, the first one is the default.

  - **option 1** - _[string]_ - The model ID.

  - **option 2** - _[object]_ - (no description)

    - **`id`** - _[string]_ - The model ID. _(required)_

    - **`name`** - _[string]_ - Name shown in AI chat.

### `region`

_[string]_ - Optional AWS region to call Bedrock in (e.g., us-east-1). Defaults to 'us-east-1' if not specified. When using a long-term API key, this must be the region the key was generated in.

### `api_key`

_[string]_ - Amazon Bedrock API key. Use either an API key or AWS access keys; they cannot be combined.

### `aws_access_key_id`

_[string]_ - AWS Access Key ID used for authentication. Required unless using an API key or running locally with host credentials.

### `aws_secret_access_key`

_[string]_ - AWS Secret Access Key paired with the Access Key ID.

### `aws_access_token`

_[string]_ - AWS session token used with temporary credentials. Required only if the Access Key and Secret Key are part of temporary session credentials.

### `aws_role_arn`

_[string]_ - ARN of the IAM role to assume. When specified, the base credentials are used to call STS AssumeRole and obtain temporary credentials scoped to this role.

### `aws_role_session_name`

_[string]_ - Session name to associate with the STS AssumeRole session. Used only if 'aws_role_arn' is specified.

### `aws_external_id`

_[string]_ - External ID required by some roles when assuming them, typically for cross-account access. Used only if 'aws_role_arn' is specified.

### `max_tokens`

_[number]_ - Maximum number of tokens in the response. Defaults to the model's maximum.

### `temperature`

_[number]_ - Sampling temperature to use (e.g., 0.1). Defaults to the model's default. Leave unset for models that don't support it, such as reasoning models.

```yaml
# Example: Bedrock connector configuration
type: connector
driver: bedrock
model: us.anthropic.claude-sonnet-4-5-20250929-v1:0
region: us-east-1
aws_access_key_id: "{{ .env.AWS_ACCESS_KEY_ID }}"
aws_secret_access_key: "{{ .env.AWS_SECRET_ACCESS_KEY }}"
```

```yaml
# Example: Bedrock connector configuration using an API key
type: connector
driver: bedrock
model: us.anthropic.claude-sonnet-4-5-20250929-v1:0
region: us-east-1
api_key: "{{ .env.BEDROCK_API_KEY }}"
```

## Pinot

### `driver`

_[string]_ - Refers to the driver type and must be driver `pinot` _(required)_

### `dsn`

_[string]_ - DSN(Data Source Name) for the Pinot connection

### `username`

_[string]_ - Username for authenticating with Pinot

### `password`

_[string]_ - Password for authenticating with Pinot

### `broker_host`

_[string]_ - Hostname of the Pinot broker

### `broker_port`

_[integer]_ - Port number for the Pinot broker

### `controller_host`

_[string]_ - Hostname of the Pinot controller

### `controller_port`

_[integer]_ - Port number for the Pinot controller

### `ssl`

_[boolean]_ - Enable SSL connection to Pinot

### `log_queries`

_[boolean]_ - Log raw SQL queries executed through Pinot

### `max_open_conns`

_[integer]_ - Maximum number of open connections to the Pinot database

### `timeout_ms`

_[integer]_ - Query timeout in milliseconds

```yaml
# Example: Pinot connector configuration
type: connector # Must be `connector` (required)
driver: pinot # Must be `pinot` _(required)_
username: "myusername" # Username for authentication
password: "{{ .env.PINOT_PASSWORD }}" # Password for authentication
broker_host: "localhost" # Hostname of the Pinot broker
broker_port: 9000 # Port number for the Pinot broker
controller_host: "localhost" # Hostname of the Pinot controller
controller_port: 9000 # Port number for the Pinot controller
ssl: true # Enable SSL connection to Pinot
log_queries: true # Log raw SQL queries executed through Pinot
max_open_conns: 100 # Maximum number of open connections to the Pinot database
timeout_ms: 30000 # Query timeout in milliseconds
```

## StarRocks

### `driver`

_[string]_ - Refers to the driver type and must be driver `starrocks` _(required)_

### `dsn`

_[string]_ - DSN (Data Source Name) for the StarRocks connection. Follows MySQL protocol format.

### `host`

_[string]_ - StarRocks FE (Frontend) server hostname

### `port`

_[integer]_ - MySQL protocol port of StarRocks FE

### `username`

_[string]_ - Username for authentication

### `password`

_[string]_ - Password for authentication

### `catalog`

_[string]_ - StarRocks catalog name (for external catalogs like Iceberg, Hive)

### `database`

_[string]_ - StarRocks database name

### `ssl`

_[boolean]_ - Enable SSL/TLS encryption

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: StarRocks connector configuration
type: connector # Must be `connector` (required)
driver: starrocks # Must be `starrocks` _(required)_
host: "starrocks-fe.example.com" # Hostname of the StarRocks FE server  
port: 9030 # MySQL protocol port of StarRocks FE  
username: "analyst" # Username for authentication  
password: "{{ .env.STARROCKS_PASSWORD }}" # Password for authentication  
catalog: "default_catalog" # StarRocks catalog name  
database: "my_database" # StarRocks database name  
ssl: false # Enable SSL/TLS encryption
```

## Postgres

### `driver`

_[string]_ - Refers to the driver type and must be driver `postgres` _(required)_

### `dsn`

_[string]_ - **Data Source Name (DSN)** for the PostgreSQL connection, provided in
[PostgreSQL connection string format](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-CONNSTRING).
PostgreSQL supports both **key=value format** and **URI format**.

key=value format example:
```text
user=user password=password host=host port=5432 dbname=mydb
```
Rules for key=value format for special characters:
- To write an empty value, or a value containing spaces, `=`, single quotes, or backslashes, surround it with single quotes.
- Single quotes and backslashes inside a value must be escaped with a backslash (`\'` and `\\`).

URI format example:
```text
postgres://user:password@host:5432/mydb
```

Rules for URI format:
- The following characters are allowed [unescaped in the URI](https://datatracker.ietf.org/doc/html/rfc3986#section-2.3): `~` `.` `_` `-`
- All other special characters must be percent-encoded (`%XX` format).

Examples (URI format with encoded characters):
```text
postgres://user:pa%40ss@localhost:5432/my-db   # '@' is encoded as %40
postgres://user:pa%3Ass@localhost:5432/my-db   # ':' is encoded as %3A
```


### `host`

_[string]_ - Hostname of the Postgres server

### `port`

_[string]_ - Port number for the Postgres server

### `dbname`

_[string]_ - Name of the Postgres database

### `user`

_[string]_ - Username for authentication

### `password`

_[string]_ - Password for authentication

### `sslmode`

_[string]_ - SSL mode options: `disable`, `allow`, `prefer`, `require`, `verify-ca`, or `verify-full`.
When certificate contents are supplied, defaults to `verify-full`; other modes are rejected.


### `sslrootcert_pem`

_[string]_ - CA certificate contents as raw PEM or standard base64-encoded PEM.
Used to verify the PostgreSQL server certificate; omit to use the system trust roots.
Requires individual connection parameters (not `dsn` or `database_url`) and `verify-full` TLS.


### `sslcert_pem`

_[string]_ - Client certificate contents as raw PEM or standard base64-encoded PEM.
Requires `sslkey_pem` and `verify-full` TLS. Cannot be combined with `dsn` or `database_url`.


### `sslkey_pem`

_[string]_ - Matching unencrypted client private key contents as raw PEM or standard base64-encoded PEM.
Requires `sslcert_pem` and `verify-full` TLS. Cannot be combined with `dsn` or `database_url`.
Store this value in a secret project variable.

See [PostgreSQL TLS certificates](/developers/build/connectors/data-source/postgres#tls-certificates-in-rill-cloud)
for upload and Cloud configuration instructions.


### `max_open_conns`

_[integer]_ - Maximum number of open connections to the database (defaults to 1)

### `conn_max_lifetime`

_[string]_ - Maximum time a connection may be reused, as a Go duration string (defaults to 1m)

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: Postgres connector configured using individual properties
type: connector
driver: postgres
host: localhost
port: 5432
dbname: mydatabase
user: myusername
password: "{{ .env.POSTGRES_PASSWORD }}"
sslmode: prefer
```

```yaml
# Example: Postgres connector configured using dsn
type: connector
driver: postgres
dsn: "{{ .env.POSTGRES_DSN }}" # Define DSN in .env file
```

## Supabase

### `driver`

_[string]_ - Refers to the driver type and must be driver `postgres` _(required)_

### `dsn`

_[string]_ - **Data Source Name (DSN)** for the Supabase connection, provided in
[PostgreSQL connection string format](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-CONNSTRING).
Supabase uses PostgreSQL under the hood, so all PostgreSQL connection formats are supported.

URI format example:
```text
postgresql://postgres.[ref]:[password]@aws-0-[region].pooler.supabase.com:5432/postgres
```


### `host`

_[string]_ - Hostname of the Supabase database (e.g. aws-0-us-east-1.pooler.supabase.com)

### `port`

_[string]_ - Port number for the Supabase database

### `dbname`

_[string]_ - Name of the Supabase database

### `user`

_[string]_ - Username for authentication (e.g. postgres.[your-project-ref])

### `password`

_[string]_ - Password for authentication

### `sslmode`

_[string]_ - ssl mode options: `disable`, `allow`, `prefer` or `require`.

### `max_open_conns`

_[integer]_ - Maximum number of open connections to the database (defaults to 1)

### `conn_max_lifetime`

_[string]_ - Maximum time a connection may be reused, as a Go duration string (defaults to 1m)

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: Supabase connector configured using individual properties
type: connector
driver: postgres
host: aws-0-us-east-1.pooler.supabase.com
port: 5432
dbname: postgres
user: "postgres.[your-project-ref]"
password: "{{ .env.SUPABASE_PASSWORD }}"
sslmode: require
```

```yaml
# Example: Supabase connector configured using dsn
type: connector
driver: postgres
dsn: "{{ .env.SUPABASE_DSN }}" # Define DSN in .env file
```

## Redshift

### `driver`

_[string]_ - Refers to the driver type and must be driver `redshift` _(required)_

### `aws_access_key_id`

_[string]_ - AWS Access Key ID used for authenticating with Redshift. _(required)_

### `aws_secret_access_key`

_[string]_ - AWS Secret Access Key used for authenticating with Redshift. _(required)_

### `aws_access_token`

_[string]_ - AWS Session Token for temporary credentials (optional).

### `region`

_[string]_ - AWS region where the Redshift cluster or workgroup is hosted (e.g., 'us-east-1').

### `database`

_[string]_ - Name of the Redshift database to query. _(required)_

### `workgroup`

_[string]_ - Workgroup name for Redshift Serverless, in case of provisioned Redshift clusters use 'cluster_identifier'.

### `cluster_identifier`

_[string]_ - Cluster identifier for provisioned Redshift clusters, in case of Redshift Serverless use 'workgroup' .

### `allow_host_access`

_[boolean]_ - Allow access to host environment configuration

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: Redshift connector configuration
type: connector # Must be `connector` (required)
driver: redshift # Must be `redshift` _(required)_
aws_access_key_id: "{{ .env.AWS_ACCESS_KEY_ID }}" # AWS Access Key ID used for authenticating with Redshift.
aws_secret_access_key: "{{ .env.AWS_SECRET_ACCESS_KEY }}" # AWS Secret Access Key used for authenticating with Redshift.
aws_access_token: "{{ .env.AWS_ACCESS_TOKEN }}" # AWS Session Token for temporary credentials (optional).
region: "us-east-1" # AWS region where the Redshift cluster or workgroup is hosted (e.g., 'us-east-1').
database: "mydatabase" # Name of the Redshift database to query.
workgroup: "my-workgroup" # Workgroup name for Redshift Serverless, in case of provisioned Redshift clusters use 'cluster_identifier'.
cluster_identifier: "my-cluster-identifier" # Cluster identifier for provisioned Redshift clusters, in case of Redshift Serverless use 'workgroup' .
```

## S3

### `driver`

_[string]_ - Refers to the driver type and must be driver `s3` _(required)_

### `aws_access_key_id`

_[string]_ - AWS Access Key ID used for authentication

### `aws_secret_access_key`

_[string]_ - AWS Secret Access Key used for authentication

### `aws_access_token`

_[string]_ - Optional AWS session token for temporary credentials

### `endpoint`

_[string]_ - Optional custom endpoint URL for S3-compatible storage

### `region`

_[string]_ - AWS region of the S3 bucket

### `aws_role_arn`

_[string]_ - ARN of the IAM role to assume for accessing S3 resources

### `aws_role_session_name`

_[string]_ - Session name to use when assuming the IAM role

### `aws_external_id`

_[string]_ - External ID for cross-account role assumption

### `path_prefixes`

_[string, array]_ - A list of bucket path prefixes that this connector is allowed to access.
Useful when different buckets or bucket prefixes use different credentials,
allowing the system to select the appropriate connector based on the bucket path.
Example: `s3://my-bucket/`, ` s3://my-bucket/path/` ,`s3://my-bucket/path/prefix`


### `allow_host_access`

_[boolean]_ - Allow access to host environment configuration

```yaml
# Example: S3 connector configuration
type: connector # Must be `connector` (required)
driver: s3 # Must be `s3` _(required)_
aws_access_key_id: "{{ .env.AWS_ACCESS_KEY_ID }}" # AWS Access Key ID used for authentication
aws_secret_access_key: "{{ .env.AWS_SECRET_ACCESS_KEY }}" # AWS Secret Access Key used for authentication
aws_access_token: "{{ .env.AWS_ACCESS_TOKEN }}" # Optional AWS session token for temporary credentials
endpoint: "https://my-s3-endpoint.com" # Optional custom endpoint URL for S3-compatible storage
region: "us-east-1" # AWS region of the S3 bucket
```

## MCP Server

Connects an external MCP (Model Context Protocol) server so its tools become available to Rill's AI agents.
Credentials are either project-scoped (`headers` with `{{ .env.* }}` templating) or per-user (`auth: oauth`, where each user authorizes the server in their browser from the chat).


### `driver`

_[string]_ - Refers to the driver type and must be driver `mcp` _(required)_

### `url`

_[string]_ - URL of the MCP server's streamable HTTP endpoint. Must use `https` in Rill Cloud _(required)_

### `display_name`

_[string]_ - Human-friendly name for the server, shown in the chat and to AI agents. Defaults to the connector name

### `ai_instructions`

_[string]_ - Guidance for AI agents on when and how to use the server's tools

### `auth`

_[string]_ - Set to `oauth` for servers that require each user to authorize access in their browser (OAuth 2.1 with PKCE).
Only available in Rill Cloud, where users connect from the chat and each user's token is stored encrypted. Rill Developer lists such servers but cannot connect them.
Cannot be combined with an `Authorization` header.


### `oauth_client_id`

_[string]_ - Pre-registered OAuth client ID, for authorization servers that do not support dynamic client registration

### `oauth_client_secret`

_[string]_ - Secret of the pre-registered OAuth client. Reference it from `.env` with `{{ .env.* }}` templating rather than committing it

### `oauth_scopes`

_[array of string]_ - Scopes to request during authorization. Defaults to all scopes the server advertises

### `oauth_authorization_params`

_[object]_ - Extra query parameters for the authorization request, for servers that need non-standard ones. For example, Google issues a refresh token only with `access_type: offline`, and only on the first consent unless `prompt: consent` is also set. Changing them requires users to connect again

### `headers`

_[object]_ - HTTP headers sent on every request to the server, such as a project-scoped `Authorization` header.
Values may use `{{ .env.* }}` for secrets and `{{ .user.* }}` to pass attributes of the requesting user (which makes the server usable only by identified users).


### `timeout`

_[string]_ - Timeout per tool call, as a duration (default `60s`)

### `connect_timeout`

_[string]_ - Timeout for connecting to the server and listing its tools, as a duration (default `10s`)

### `max_result_bytes`

_[integer]_ - Maximum size of a tool result passed to the AI, in bytes. Larger results are truncated (default `131072`)

### `security`

_[object]_ - Controls who may use the server and which of its tools. It uses the same syntax as [metrics view security policies](/developers/build/metrics-view/security),
with tool names in place of dimension and measure names, plus an `agents` field.
Omit the block to allow every user with AI access; a block without `access` denies everyone.


  - **`access`** - _[oneOf]_ - Expression indicating whether the user may use the server. Can reference user attributes with `{{ .user.* }}`

    - **option 1** - _[string]_ - SQL expression that evaluates to a boolean to determine access

    - **option 2** - _[boolean]_ - Direct boolean value to allow or deny access

  - **`agents`** - _[array of string]_ - AI agents that may use the server's tools. Defaults to all agents

  - **`include`** - _[array of object]_ - Tools each user may call. If any include rule is present, tools not matched by a passing rule are denied

    - **`if`** - _[string]_ - Templated boolean condition over user attributes _(required)_

    - **`names`** - _[oneOf]_ - Tool names the rule applies to, or `'*'` for all tools _(required)_

      - **option 1** - _[string]_ - (no description)

      - **option 2** - _[array of string]_ - (no description)

  - **`exclude`** - _[array of object]_ - Tools to deny. A matching exclude always wins over an include

    - **`if`** - _[string]_ - Templated boolean condition over user attributes _(required)_

    - **`names`** - _[oneOf]_ - Tool names the rule applies to, or `'*'` for all tools _(required)_

      - **option 1** - _[string]_ - (no description)

      - **option 2** - _[array of string]_ - (no description)

```yaml
# Example: MCP server with per-user OAuth
type: connector # Must be `connector` (required)
driver: mcp # Must be `mcp` _(required)_
url: "https://mcp.linear.app/mcp" # Streamable HTTP endpoint of the MCP server
display_name: "Linear" # Name shown in the chat and to AI agents
ai_instructions: "Use Linear to look up issues. Search before creating anything."
auth: oauth # Each user authorizes the server from the chat
security:
    access: "{{ as_sql_string .user.domain }} == 'example.com'" # Only users of this domain may use the server
    agents: [analyst] # Only the analyst agent may use it
    exclude:
        - if: "NOT {{ .user.admin }}"
          names: [create_issue, update_issue, delete_issue]
```

```yaml
# Example: internal MCP server with a project-scoped token
type: connector
driver: mcp
url: "https://mcp.internal.example.com/mcp"
display_name: "Company data"
headers:
    Authorization: "Bearer {{ .env.INTERNAL_MCP_TOKEN }}" # Secret from .env or Rill Cloud variables
    X-Rill-User: "{{ .user.email }}" # Pass the requesting user's identity to the server
```

## Slack

### `driver`

_[string]_ - Refers to the driver type and must be driver `slack` _(required)_

### `bot_token`

_[string]_ - Bot token used for authenticating Slack API requests _(required)_

```yaml
# Example: Slack connector configuration
type: connector # Must be `connector` (required)
driver: slack # Must be `slack` _(required)_
bot_token: "{{ .env.SLACK_BOT_TOKEN }}" # Bot token used for authenticating Slack API requests
```

## SMTP

### `driver`

_[string]_ - Refers to the driver type and must be driver `smtp` _(required)_

### `host`

_[string]_ - Host name of the SMTP server _(required)_

### `port`

_[integer]_ - Port of the SMTP server. Port 587 uses STARTTLS and port 465 uses TLS.

### `username`

_[string]_ - Username to log in to the SMTP server with

### `password`

_[string]_ - Password or API key to log in to the SMTP server with. Reference it from `.env`, for example `"{{ .env.acme_smtp_password }}"`.

### `tls_mode`

_[string]_ - How the connection is encrypted. Defaults to `tls` on port 465 and `starttls` otherwise; `none` is only allowed for local test servers such as Mailpit in Rill Developer.

### `from`

_[string]_ - Email address that emails are sent from _(required)_

### `from_name`

_[string]_ - Name that emails are sent from, such as your company's name _(required)_

```yaml
# Example: SMTP connector for SendGrid
type: connector # Must be `connector` (required)
driver: smtp # Must be `smtp` _(required)_
host: smtp.sendgrid.net # Host name of the SMTP server
port: 587 # Port 587 uses STARTTLS, 465 uses TLS
username: apikey # SendGrid always uses `apikey`
password: "{{ .env.acme_smtp_password }}" # API key or password from .env
from: reports@acme.com # Address that emails are sent from
from_name: Acme Analytics # Name that emails are sent from
```

## Snowflake

### `driver`

_[string]_ - Refers to the driver type and must be driver `snowflake` _(required)_

### `account`

_[string]_ - Snowflake account identifier. To find your Snowflake account identifier, look at your Snowflake account URL. The account identifier is everything before .snowflakecomputing.com

### `user`

_[string]_ - Username for the Snowflake connection.

### `password`

_[string]_ - Password for the Snowflake connection. _(deprecated, use privateKey instead)_

### `privateKey`

_[string]_ - Private key for JWT authentication.
:::tip
Private key must be generated as a **PKCS#8 (nocrypt) key**, since the Snowflake Go driver
only supports unencrypted private keys. After generating, it must be **base64 URL encoded**.

Example commands to generate and encode:

```bash
# Generate a 2048-bit unencrypted PKCS#8 private key
openssl genrsa 2048 | openssl pkcs8 -topk8 -inform PEM -out rsa_key.p8 -nocrypt

# Convert URL safe format for Snowflake
cat rsa_key.p8 | grep -v "\----" | tr -d '\n' | tr '+/' '-_'
```
See: https://docs.snowflake.com/en/guide/key-pair-auth
:::


### `authenticator`

_[string]_ - Optional authenticator type (e.g., SNOWFLAKE_JWT).

### `database`

_[string]_ - Name of the Snowflake database.

### `schema`

_[string]_ - Schema within the database to use.

### `warehouse`

_[string]_ - Compute warehouse to use for queries.

### `role`

_[string]_ - Snowflake role to use.

### `dsn`

_[string]_ - DSN (Data Source Name) for the Snowflake connection.

This is intended for **advanced configuration** where you want to specify
properties that are not explicitly defined above.  
It can only be used when the other connection fields (account, user, password,
database, schema, warehouse, role, authenticator, privateKey) are **not used**.

For details on private key generation and encoding, see the `privateKey` property.


### `parallel_fetch_limit`

_[integer]_ - Maximum number of concurrent fetches during query execution.

### `log_queries`

_[boolean]_ - Controls whether to log raw SQL queries

```yaml
# Example: Snowflake connector basic configuration
type: connector
driver: snowflake
account: my_account_identifier
user: my_user
privateKey: "{{ .env.SNOWFLAKE_PRIVATE_KEY }}" # define SNOWFLAKE_PRIVATE_KEY in .env file
database: my_db
schema: my_schema
warehouse: my_wh
role: my_role
parallel_fetch_limit: 2
```

```yaml
# Example: Snowflake connector advance configuration
type: connector
driver: snowflake
dsn: "{{ .env.SNOWFLAKE_DSN }}" # define SNOWFLAKE_DSN in .env file
parallel_fetch_limit: 2
```
