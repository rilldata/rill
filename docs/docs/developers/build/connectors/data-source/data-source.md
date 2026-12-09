---
title: Data Sources
sidebar_label: Data Sources
sidebar_position: 0
toc_max_heading_level: 3
className: connect-connect
---


By default, Rill will use a managed embedded analytics engine (**DuckDB** or **ClickHouse**) to support data ingestion.  Whether you're working with cloud data warehouses, databases, file storage, or streaming data sources, Rill provides seamless connectivity and data ingestion capabilities. Once you have connected to your data source you can create [downstream models](/developers/build/models), [metrics views](/developers/build/metrics-view) and [visualize your data](/developers/build/dashboards).

:::tip using clickhouse?

Don't forget to [create a managed ClickHouse server](/developers/build/connectors/olap/clickhouse#rill-managed-clickhouse) before getting started!


```yaml
type: connector

driver: clickhouse
managed: true
```

:::
 



import ConnectorIcon from '@site/src/components/ConnectorIcon';


In order to connect and browse through your data, you'll need to create a connector file. Browse through the options below for our supported connectors. Each connector is designed to handle the specific authentication and configuration requirements of your data source.

:::warning OLAP Engine Limitations
Rill supports connecting your data to both [DuckDB](/developers/build/connectors/olap/duckdb) and [ClickHouse](/developers/build/connectors/olap/clickhouse). However, there are still some features in development for managed ClickHouse. For more information see our [managed ClickHouse docs](/developers/build/connectors/olap/clickhouse#rill-managed-clickhouse). If you've still got questions, [contact our team](/contact) for more information and scheduled feature releases!
:::


## Data Warehouses

### Athena
### BigQuery
### Databricks
### Redshift
### Snowflake

<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Athena.svg" alt="Athena" />}
    header="Athena"
    content="Connect to Amazon Athena for serverless querying of data stored in S3 using standard SQL."
    link="/developers/build/connectors/data-source/athena"
    linkLabel="Learn more"
    referenceLink="athena"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-BigQuery.svg" alt="BigQuery" />}
    header="BigQuery"
    content="Connect to Google BigQuery for analytics and data warehousing with service account authentication."
    link="/developers/build/connectors/data-source/bigquery"
    linkLabel="Learn more"
    referenceLink="bigquery"
  />

  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Databricks.svg" alt="Databricks" />}
    header="Databricks"
    content="Connect to Databricks SQL warehouses with personal access token authentication."
    link="/developers/build/connectors/data-source/databricks"
    linkLabel="Learn more"
    referenceLink="databricks"
  />

  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Redshift.svg" alt="Redshift" />}
    header="Redshift"
    content="Connect to Amazon Redshift data warehouse with AWS credentials and support for both provisioned and serverless clusters."
    link="/developers/build/connectors/data-source/redshift"
    linkLabel="Learn more"
    referenceLink="redshift"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Snowflake.svg" alt="Snowflake" />}
    header="Snowflake"
    content="Connect to Snowflake data warehouse with support for individual credentials and JWT authentication."
    link="/developers/build/connectors/data-source/snowflake"
    linkLabel="Learn more"
    referenceLink="snowflake"
  />

</div>

## Databases
### Floo
### MySQL
### PostgreSQL
### SQLite
### Supabase

<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Floo.svg" alt="Floo" />}
    header="Floo"
    content="Connect to Floo's managed Postgres databases, provisioned for apps built and run by agents on Floo."
    link="/developers/build/connectors/data-source/floo"
    linkLabel="Learn more"
    referenceLink="floo"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-MySQL.svg" alt="MySQL" />}
    header="MySQL"
    content="Connect to MySQL databases with support for various authentication methods and SSL connections."
    link="/developers/build/connectors/data-source/mysql"
    linkLabel="Learn more"
    referenceLink="mysql"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Postgres.svg" alt="PostgreSQL" />}
    header="PostgreSQL"
    content="Connect to PostgreSQL databases with support for SSL connections and various authentication methods."
    link="/developers/build/connectors/data-source/postgres"
    linkLabel="Learn more"
    referenceLink="postgres"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-SQLite.svg" alt="SQLite" />}
    header="SQLite"
    content="Connect to SQLite databases for lightweight, file-based data storage and querying."
    link="/developers/build/connectors/data-source/sqlite"
    linkLabel="Learn more"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Supabase.svg" alt="Supabase" className="duckdb-icon"/>}
    header="Supabase"
    content="Connect to Supabase's managed PostgreSQL databases with SSL support and standard connection methods."
    link="/developers/build/connectors/data-source/supabase"
    linkLabel="Learn more"
    referenceLink="supabase"
  />
</div>


## Object Storage
### Amazon S3
### Google Cloud Storage
### Microsoft Azure Blob Storage



<div className="connector-icon-grid">

  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-S3.svg" alt="Amazon S3" />}
    header="Amazon S3"
    content="Connect to Amazon S3 buckets to read data files including CSV, JSON, Parquet, and compressed formats."
    link="/developers/build/connectors/data-source/s3"
    linkLabel="Learn more"
    referenceLink="s3"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-GCS.svg" alt="Google Cloud Storage" />}
    header="Google Cloud Storage"
    content="Google Cloud Storage for scalable object storage and data lakes."
    link="/developers/build/connectors/data-source/gcs"
    linkLabel="Learn more"
    referenceLink="gcs"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Azure.svg" alt="Microsoft Azure" />}
    header="Azure"
    content="Connect to Microsoft Azure Blob Storage to read data files with support for various formats."
    link="/developers/build/connectors/data-source/azure"
    linkLabel="Learn more"
    referenceLink="azure"
  />
</div>

## Table Formats
### Delta Lake
### Apache Iceberg
### Amazon S3 Tables

<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Delta.svg" alt="Delta Lake" />}
    header="Delta Lake"
    content="Read Delta tables directly from object storage through compatible query engines."
    link="/developers/build/connectors/data-source/delta"
    linkLabel="Learn more"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Iceberg.svg" alt="Apache Iceberg" />}
    header="Apache Iceberg"
    content="Read Iceberg tables directly from object storage through compatible query engines."
    link="/developers/build/connectors/data-source/iceberg"
    linkLabel="Learn more"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-S3.svg" alt="Amazon S3 Tables" />}
    header="Amazon S3 Tables"
    content="Read Iceberg tables from Amazon S3 table buckets through the built-in Iceberg catalog."
    link="/developers/build/connectors/data-source/s3-tables"
    linkLabel="Learn more"
  />
</div>

## Other Data Connectors
### External DuckDB
### Google Sheets
### HTTPS
### Local File
### Salesforce



<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-DuckDB.svg" alt="DuckDB" className="duckdb-icon"/>}
    header="DuckDB"
    content="Attach your local DuckDB database to Rill's embedded database."
    link="/developers/build/connectors/data-source/duckdb"
    linkLabel="Learn more"
    referenceLink="external-duckdb"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Sheets.svg" alt="Google Sheets" className="sheets-icon" />}
    header="Google Sheets"
    content="Connect to Google Sheets to read data from spreadsheets."
    link="/developers/build/connectors/data-source/googlesheets"
    linkLabel="Learn more"
  />
  <ConnectorIcon
    icon={<p className="https-icon">https:// </p>}
    header="HTTPS"
    content="Download data from HTTP/HTTPS URLs with support for various authentication methods."
    link="/developers/build/connectors/data-source/https"
    linkLabel="Learn more"
    referenceLink="https"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Local.svg" alt="Local File" />}
    header="Local File"
    content="Read data from local files including CSV, JSON, Parquet, and compressed formats."
    link="/developers/build/connectors/data-source/local-file"
    linkLabel="Learn more"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Salesforce.svg" alt="Salesforce" />}
    header="Salesforce"
    content="Connect to Salesforce to extract data from objects and queries using the Salesforce API."
    link="/developers/build/connectors/data-source/salesforce"
    linkLabel="Learn more"
  />

</div>



## Externally Hosted Services
If you have a firewall in front of your externally hosted service, you will need to whitelist the IP addresses below. This will allow you to connect to/from your service once your project is deployed to Rill Cloud. 
```
35.196.245.100
34.74.117.37
35.196.153.31
34.75.22.143
34.148.167.51
35.237.60.193
```

<!-- ## Exploring the Connectors

Add content here about how to explore the connector UI -->

## Managed OLAP Engine Caveats

When deciding on which managed OLAP engine to use with Rill, you'll need to decide based on the following factors:

- **Size of data**: Consider the volume and growth rate of your datasets
- **Familiarity with respective OLAP engine features**: Assess your team's expertise with each engine's capabilities
- **Integration complexity**: Consider how well each engine integrates with your existing data infrastructure

In the case of **sub 100GB of data**, we recommend keeping the default engine, DuckDB, in order to minimize the integration complexity. The reason for this is that [DuckDB has built-in functions](https://duckdb.org/docs/stable/data/data_sources) to support the connectors listed on this page. 

On the other hand, if you need to analyze **100s of GB of data**, we would recommend using Managed ClickHouse. This will add some complexity ([staging tables](/developers/build/models/staging-models)), but will in turn provide better dashboard performance. 

If data leans either way, a good deciding factor for which OLAP engine to use is your **familiarity with their SQL syntax**. Whether you're [creating models](/developers/build/models/models-101#intermediate-processing) or using [arithmetic functions](/developers/build/metrics-view) in the metrics view, you'll need to utilize the engine's built-in functions.


:::note Supported Connectors

If there's a connector that you're interested in or you're looking for the list of currently supported ClickHouse connectors, [contact us](/contact)! 
:::

