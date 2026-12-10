# dbt 1.12 output

`osi_document.json` is the Ossie document that dbt writes to `target/osi_document.json` on `dbt parse`.
It was produced from the synthetic project in `project/` with dbt-core 1.12.8 and dbt-duckdb 1.11.1:

```bash
python3 -m venv venv
./venv/bin/pip install "dbt-core==1.12.*" dbt-duckdb
cd project
DBT_SEND_ANONYMOUS_USAGE_STATS=false ../venv/bin/dbt parse --profiles-dir .
```

It shows what dbt's export does: a 0.1.1 `semantic_model` wrapper, `ANSI_SQL` labels on warehouse SQL,
entity-qualified names (`order_id__region`) in filtered metrics, ratios without `NULLIF`,
and constant measures (`SUM(1)`) that name no dataset.
