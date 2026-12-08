# apache/ossie-converters test documents

These Ossie documents are copied unchanged from [apache/ossie-converters](https://github.com/apache/ossie-converters)
at commit `242b7023bf2098132f2e65fe4b43bd82eafdb5aa` (2026-12-04), keeping their paths.
Only data files are copied; no converter code is vendored or run.

- `interop/fixtures/contracts/*/input.yaml`: the cross-converter contract inputs (dialect precedence, keys, source forms).
- `interop/fixtures/databricks/sales.ossie.yaml` and `databricks/tests/fixtures/*.ossie.yaml`: inputs of the Databricks converter.
- `microsoft/tests/fixtures/snowflake_semantic_view_0_1_1.yaml`: a synthetic 0.1.1 document in Snowflake's shape.
- `thoughtspot/tests/fixtures/minimal/expected.ossie.yaml`: output of the ThoughtSpot converter.
- `holistics/tests/fixtures/metric_refs/references.ossie.yaml`: metrics that reference other metrics.

They are licensed under the Apache License, Version 2.0. `NOTICE` is apache/ossie-converters' notice file at the same commit.
